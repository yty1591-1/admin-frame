// Command robot-tunnel 宿主机器人 mTLS 设备隧道。
//
// 隧道从 biz-api 拆出的原因见 docs/robot-tunnel-process-split-plan.md：
// biz-api 把隧道监听挂在 deps.Background 上，监听失败只记日志不退出，
// 进程整体仍 ready，故障表现为设备批量掉线且无告警；同时 biz-api 同时
// 持有令牌签发私钥与设备客户端 CA，违背需求基线 §7 的密钥边界。
//
// 本进程不签发令牌、不挂载任何业务 HTTP 路由、不读取 robotgateway.signing.*，
// 只负责接受设备 mTLS 连接并把帧转交给协议处理层。
package main

import (
	"context"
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

// run 装配进程依赖并阻塞在隧道 accept 循环，直到收到退出信号。
//
// 与 cmd/worker 同构：不走 platform.Run（那套会强制挂载业务 HTTP 入口、
// 鉴权中间件、限流与幂等），改为自建轻量探针监听。区别在于本进程的
// 就绪判据是隧道 listener 是否已建立（RT-02 接入），而不只是 DB 可达。
func run() error {
	ctx := context.Background()
	boot, err := configboot.Load(ctx)
	if err != nil {
		return fmt.Errorf("config boot: %w", err)
	}

	appCfg, err := appconfig.LoadFromValues(func() (map[string]string, error) {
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
	cfg := &appCfg.Config

	logger, logLevel := platformobservability.NewLoggerWithLevel(cfg)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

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

	// deps 是后续 RT-02 装配隧道运行时的注入点（tunnel runtime 需要 cfg /
	// logger / database / IDs）。此处先行构造，避免 RT-02 再改一遍装配顺序。
	deps := &platform.Deps{Config: cfg, Logger: logger, LogLevel: logLevel,
		Database: database, Metrics: met, IDs: ids}
	deps.Logger.Info("id generator ready", "node_id", nodeID)

	stopHTTP := startProbeHTTP(cfg, database, met, deps.Logger, boot)
	defer stopHTTP()

	deps.Logger.Info("robot-tunnel started",
		"channel", cfg.Channel,
		"tunnel_listen_addr", appCfg.RobotGateway.Tunnel.ListenAddr,
		"db_driver", cfg.DB.Driver,
		"version", version,
		"commit", commit,
		"build_time", buildTime,
	)
	// RT-02 在此装配隧道 accept 循环；本期仅骨架，保持进程在探针运行期间存活。
	<-ctx.Done()
	logger.Info("robot-tunnel shutting down")
	return nil
}

// buildValues 组装本进程的配置取值：快照 → 进程身份证 → 进程强制项 →
// prod-like 端别补齐 → 部署侧注入 → 必填校验。
//
// 抽成独立函数是为了让「进程身份与强制项是否按预期生效」可以脱离
// config-api 与真实数据库做单测（RT-01 验收项）。
func buildValues(boot *configboot.Result) (map[string]string, error) {
	values := configboot.WithProcessIdentity(boot.Values, configboot.ProcessIdentity{
		Service: serviceName, Channel: processChannel, Env: boot.Env, Addr: probeAddr,
	})
	applyProcessOverrides(values)
	configboot.ApplyProdLikeProcessDefaults(values, boot.Env, processChannel)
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
func applyProcessOverrides(values map[string]string) {
	// 隧道进程不识别任何端别身份，也没有 transport 挂载 IAM。
	values["iam.mode"] = "off"
	// 端别隔离：与 channel 一致，防止共享快照残留 A/B 端取值。
	values["auth.expected_channel"] = processChannel
}

// requireTunnelEnabled 断言隧道开关已开；未开返回带修复指引的启动错误。
func requireTunnelEnabled(cfg *appconfig.Config) error {
	if cfg.RobotGateway.TunnelEnabled() {
		return nil
	}
	return fmt.Errorf("%s: robotgateway.tunnel.enabled must be true; "+
		"this process only hosts the device mTLS tunnel", serviceName)
}

// startProbeHTTP 启动探针与指标端点，返回幂等的优雅关闭函数。
//
// 只暴露 /metrics、/healthz 与 /readyz；不挂载任何业务路由。
func startProbeHTTP(
	cfg *platformconfig.Config,
	database *db.DB,
	met *pkgmetrics.Metrics,
	logger *slog.Logger,
	boot *configboot.Result,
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
			st, err := configboot.FetchInstallStatus(readyCtx, boot.ConfigAPIURL, boot.HTTPClient)
			if err != nil || !configboot.IsInstallReady(st.Status) {
				http.Error(w, "config center install not ready", http.StatusServiceUnavailable)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})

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
