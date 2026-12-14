// Command robot-tunnel 宿主机器人 mTLS 设备隧道。
//
// 隧道从 biz-api 拆出的原因见 docs/archive/robotgateway/robot-tunnel-process-split-plan.md：
// biz-api 曾把隧道监听挂在平台后台任务回调上，监听失败只记日志不退出，
// 进程整体仍 ready，故障表现为设备批量掉线且无告警；同时 biz-api 同时
// 持有令牌签发私钥与设备客户端 CA，违背需求基线 §7 的密钥边界。
//
// 本进程不签发令牌、不挂载任何业务 HTTP 路由、不读取 robotgateway.signing.*，
// 只负责接受设备 mTLS 连接并把帧转交给协议处理层。
package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	appconfig "github.com/admin-frame/admin-frame/cmd/internal/appconfig"
	"github.com/admin-frame/admin-frame/cmd/internal/configboot"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	platformobservability "github.com/admin-frame/admin-frame/internal/platform/observability"
	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	rgobs "github.com/admin-frame/admin-frame/internal/robotgateway/observability"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/install"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/internalapi"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/tunnel"
	"github.com/admin-frame/admin-frame/pkg/db"
	pkgmetrics "github.com/admin-frame/admin-frame/pkg/metrics"
)

// 进程标识与探针地址属部署身份，不进配置中心（见 configboot.ProcessIdentity）。
const (
	// serviceName 是配置中心 service 身份与本进程日志 service 字段的来源。
	serviceName = "robot-tunnel"
	// processChannel 选 internal：process 不承载 A/B/C 端业务入口，
	// 也不是 worker 那类异步消费者。Validate 的白名单含 internal，
	// 且 auth.jwt.audience 的 prod 默认值已包含 internal。
	processChannel = "internal"
	// probeAddr 只暴露 /healthz、/readyz、/metrics；设备流量走隧道监听地址。
	probeAddr = ":8091"
)

// 由 -ldflags -X 注入（RELS-03）；本地默认 dev。
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

func main() {
	flag.Parse()
	if err := run(); err != nil {
		log.Printf("%s: %v", serviceName, err)
		os.Exit(1)
	}
}

// run 装载配置后进入 runWithApp；拆分是为了让生命周期可在单测中取消退出。
func run() error {
	ctx := context.Background()
	boot, err := configboot.Load(ctx)
	if err != nil {
		return fmt.Errorf("config boot: %w", err)
	}

	appCfg, err := appconfig.LoadFromValues(func() (map[string]json.RawMessage, error) {
		return buildValues(boot)
	})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	// 隧道监听是本进程存在的唯一理由：配置未开必须启动失败。
	// 若这里放行，进程会「启动成功但什么都不做」，部署侧看到 Pod Ready
	// 会误判隧道已恢复，而设备侧仍在重连——正是本次拆分要消除的静默失败。
	if err := requireTunnelEnabled(appCfg); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return runWithApp(ctx, stop, boot, appCfg)
}

// runWithApp 装配依赖并阻塞在隧道 accept 循环，直到 ctx 取消。
//
// 与 cmd/worker 同构：不走 platform.Run（那套会强制挂载业务 HTTP 入口、
// 鉴权中间件、限流与幂等），改为自建轻量探针监听。区别在于本进程的
// 就绪判据是隧道 listener 是否已建立（RT-02 接入），而不只是 DB 可达。
func runWithApp(
	ctx context.Context,
	stop context.CancelFunc,
	boot *configboot.Result,
	appCfg *appconfig.Config,
) error {
	if appCfg == nil {
		return fmt.Errorf("%s: app config required", serviceName)
	}
	cfg := &appCfg.Config

	logger, logLevel := platformobservability.NewLoggerWithLevel(cfg)

	// 隧道进程不做令牌签发，故不初始化签名私钥，也不 import security / IAM。
	// db.driver=memory 时 OpenDatabase 返回 nil（本地 / 单测形态），
	// 关闭与 ping 都必须先判空，否则 dev 启动即 panic。
	database, err := platform.OpenDatabase(ctx, cfg.DB, nil)
	if err != nil {
		return err
	}
	if database != nil {
		defer func() {
			if closeErr := database.Close(); closeErr != nil {
				logger.Warn("db close", "err", closeErr)
			}
		}()
	}

	met, err := pkgmetrics.New(pkgmetrics.Options{
		Service: cfg.Service,
		Channel: cfg.Channel,
		Env:     cfg.Env,
	})
	if err != nil {
		return fmt.Errorf("metrics: %w", err)
	}
	ids, nodeID, err := platform.NewIDGenerator(cfg.ID)
	if err != nil {
		return fmt.Errorf("id generator: %w", err)
	}

	deps := &platform.Deps{Config: cfg, Logger: logger, LogLevel: logLevel,
		Database: database, Metrics: met, IDs: ids}
	deps.Logger.Info("id generator ready", "node_id", nodeID)

	// 隧道装配与绑定必须同步失败：地址占用 / CA 空池 / 缺服务端证书
	// 都不能进到「进程已 Ready」状态。
	handle, err := assembleTunnel(deps, appCfg.RobotGateway)
	if err != nil {
		return err
	}
	defer func() { _ = handle.Listener.Close() }()

	tunnelMet, err := rgobs.RegisterTunnel(met, handle.Sessions)
	if err != nil {
		return fmt.Errorf("tunnel metrics: %w", err)
	}
	tunnelMet.SetListening(true)
	tunnelMet.RefreshSessions()
	// 协议层计数（hello / manifest / ping / 入站 op）在 Server 构造后才注册，
	// 因此用 Setter 注入，而不是让 transport 反向依赖 observability。
	handle.Server.SetMetrics(tunnelMet)
	go refreshTunnelSessionMetrics(ctx, tunnelMet, handle.Server)

	stopHTTP := startProbeHTTP(cfg, database, met, deps.Logger, boot, handle.Ready, handle.Server, handle.Install, tunnelMet)
	defer stopHTTP()

	serveErrCh := make(chan error, 1)
	go func() {
		deps.Logger.Info("robotgateway tunnel listening", "addr", handle.Addr)
		serveErr := serveTunnel(ctx, handle)
		tunnelMet.SetListening(false)
		tunnelMet.RefreshSessions()
		if serveErr != nil {
			deps.Logger.Error("robotgateway tunnel stopped", "addr", handle.Addr, "error", serveErr)
		}
		serveErrCh <- serveErr
		// accept 异常退出时主动取消进程 ctx，让探针立即 not-ready 并由
		// 部署侧重启；信号退出时 stop 已由 defer 调用，这里再调一次幂等。
		if stop != nil {
			stop()
		}
	}()

	deps.Logger.Info("robot-tunnel started",
		"channel", cfg.Channel,
		"tunnel_listen_addr", handle.Addr,
		"db_driver", cfg.DB.Driver,
		"version", version,
		"commit", commit,
		"build_time", buildTime,
	)
	<-ctx.Done()
	logger.Info("robot-tunnel shutting down")
	select {
	case serveErr := <-serveErrCh:
		if serveErr != nil {
			return serveErr
		}
	default:
	}
	return nil
}

// buildValues 组装本进程的配置取值：快照 → 进程身份证 → 进程强制项 →
// prod-like 端别补齐 → 部署侧注入 → 必填校验。
//
// 抽成独立函数是为了让「进程身份与强制项是否按预期生效」可以脱离
// config-api 与真实数据库做单测（RT-01 验收项）。
func buildValues(boot *configboot.Result) (map[string]json.RawMessage, error) {
	values := configboot.WithProcessIdentity(boot.Values, configboot.ProcessIdentity{
		Service: serviceName, Channel: processChannel, Env: boot.Env, Addr: probeAddr,
	})
	applyProcessOverrides(values)
	configboot.ApplyChannelProcessDefaults(values, boot.Env, processChannel)
	configboot.ApplyDeployOverlays(values)
	if err := configboot.RequireComplete(serviceName, values); err != nil {
		return nil, err
	}
	return values, nil
}

// applyProcessOverrides 写入本进程存在前提的强制项。
//
// 这些项不能 SetIfEmpty：快照是跨端共享的安全默认值（prod 播种
// iam.mode=enforce / expected_channel=admin），隧道进程必须显式覆盖，
// 否则会在 Validate 阶段以「端别不匹配」失败，或以 enforce 无 transport
// 的形式静默失效。
func applyProcessOverrides(values map[string]json.RawMessage) {
	// 隧道进程不识别任何端别身份，也没有 transport 挂载 IAM。
	values["iam.mode"] = configboot.JSONString("off")
	// 端别隔离：与 channel 一致，防止共享快照残留 A/B 端取值。
	values["auth.expected_channel"] = configboot.JSONString(processChannel)
	// 隧道没有 HTTP 业务入口（只有探针与走服务身份的内部 API），既不签发
	// 也不校验 JWT。但共用配置模型在 auth.mode=jwt 时要求 auth.jwt.secret 非空，
	// 而该密钥按设计只能来自密钥子域、不进配置快照——隧道不消费它，也就没有
	// 合理的获取路径。
	//
	// 这里注入一次性随机值来满足非空约束，而不是固定占位串：随机值没有第二份
	// 副本，不可能被当成真实签名密钥使用；若哪天隧道真的需要签发令牌，必须先
	// 换成从密钥子域读取真值，届时这段随机注入必须删除。
	values["auth.jwt.secret"] = configboot.JSONString(ephemeralJWTSecret())
}

// ephemeralJWTSecret 生成一次性 JWT 占位密钥（32 字节 base64url）。
func ephemeralJWTSecret() string {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		// 随机源失败时返回空串，让配置校验以「密钥过短」显式失败，
		// 而不是悄悄退化成一个固定值。
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(buf)
}

// requireTunnelEnabled 断言隧道开关已开；未开返回带修复指引的启动错误。
func requireTunnelEnabled(cfg *appconfig.Config) error {
	if cfg.RobotGateway.TunnelEnabled() {
		return nil
	}
	return fmt.Errorf("%s: robotgateway.tunnel.enabled must be true; "+
		"this process only hosts the device mTLS tunnel", serviceName)
}

// refreshTunnelSessionMetrics 周期刷新在线会话数，直到 ctx 取消。
func refreshTunnelSessionMetrics(ctx context.Context, tunnelMet *rgobs.TunnelMetrics, server *tunnel.Server) {
	if tunnelMet == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tunnelMet.RefreshSessions()
			if server != nil {
				tunnelMet.RefreshLedger(server.Ledger().List())
			}
		}
	}
}

// startProbeHTTP 启动探针与指标端点，返回幂等的优雅关闭函数。
//
// 暴露 /metrics、/healthz、/readyz 与（控制面开启时）内部 API。
// tunnel 非 nil 时 /readyz 额外要求隧道 listener 仍在运行（检查名
// robotgateway_tunnel，与计划 RT-02 对齐）；ctl 非 nil 时挂载
// /internal/v1/robots/... 内部接口，供管理面下发密钥吊销（ADR-0021）。
func startProbeHTTP(
	cfg *platformconfig.Config,
	database *db.DB,
	met *pkgmetrics.Metrics,
	logger *slog.Logger,
	boot *configboot.Result,
	ready *tunnelReady,
	ctl *tunnel.Server,
	installSvc *app.InstallService,
	tunnelMet *rgobs.TunnelMetrics,
) func() {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", met.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		readyCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if database != nil {
			if err := database.Ping(readyCtx); err != nil {
				http.Error(w, "database not ready", http.StatusServiceUnavailable)
				return
			}
		}
		if boot != nil && boot.ConfigAPIURL != "" {
			if err := configboot.PingConfigAPIReady(readyCtx, boot.ConfigAPIURL, boot.HTTPClient); err != nil {
				http.Error(w, "config-api not ready", http.StatusServiceUnavailable)
				return
			}
		}
		if ready != nil && !ready.Ready() {
			http.Error(w, "robotgateway_tunnel not ready", http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	if ctl != nil {
		internalRouter, err := internalapi.NewRouter(internalapi.Options{
			Tunnel:    ctl,
			Env:       cfg.Env,
			Allowlist: os.Getenv(internalapi.AllowlistEnv),
			Logger:    logger,
			Metrics:   tunnelMet,
		})
		if err != nil {
			// 内部接口装配失败不阻断设备入口：设备隧道必须继续工作，
			// 只是管理面下发能力不可用，错误日志已足够定位。
			logger.Error("robot tunnel internal api disabled", "error", err)
		} else {
			mux.Handle("/internal/v1/", internalRouter)
		}
	}
	if installSvc != nil {
		installHandler, err := install.NewHandler(installSvc)
		if err != nil {
			logger.Error("robot tunnel install api disabled", "error", err)
		} else {
			install.Register(mux, installHandler)
		}
	}

	addr := strings.TrimSpace(cfg.Addr)
	if addr == "" {
		addr = probeAddr
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
	}
	go func() {
		if serveErr := server.ListenAndServe(); serveErr != nil &&
			!errors.Is(serveErr, http.ErrServerClosed) {
			logger.Error("robot-tunnel probe http stopped", "error", serveErr)
		}
	}()
	logger.Info("robot-tunnel probe http started", "addr", addr)
	return func() {
		timeout := cfg.ShutdownTimeout
		if timeout <= 0 {
			timeout = 5 * time.Second
		}
		shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Warn("robot-tunnel probe http shutdown", "error", err)
		}
	}
}
