package main

import (
	"net/http"
	"os"
	"strings"
	"sync"

	appconfig "github.com/admin-frame/admin-frame/cmd/internal/appconfig"
	"github.com/admin-frame/admin-frame/cmd/internal/auditruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/configboot"
	configcenterruntime "github.com/admin-frame/admin-frame/cmd/internal/configcenterruntime"
	featureflagruntime "github.com/admin-frame/admin-frame/cmd/internal/featureflagruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/filestoreruntime"
	identityruntime "github.com/admin-frame/admin-frame/cmd/internal/identityruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/notificationruntime"
	robotgatewayruntime "github.com/admin-frame/admin-frame/cmd/internal/robotgatewayruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/robottunnelclient"
	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	tenantruntime "github.com/admin-frame/admin-frame/cmd/internal/tenantruntime"
	auditadmin "github.com/admin-frame/admin-frame/internal/audit/transport/admin"
	configcenteradmin "github.com/admin-frame/admin-frame/internal/configcenter/transport/admin"
	featureflagadmin "github.com/admin-frame/admin-frame/internal/featureflag/transport/admin"
	filestoreadmin "github.com/admin-frame/admin-frame/internal/filestore/transport/admin"
	iamadmin "github.com/admin-frame/admin-frame/internal/iam/transport/admin"
	identityadmin "github.com/admin-frame/admin-frame/internal/identity/transport/admin"
	identityscim "github.com/admin-frame/admin-frame/internal/identity/transport/scim"
	notificationadmin "github.com/admin-frame/admin-frame/internal/notification/transport/admin"
	notificationrest "github.com/admin-frame/admin-frame/internal/notification/transport/rest"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformaudit "github.com/admin-frame/admin-frame/internal/platform/audit"
	robotgatewayobs "github.com/admin-frame/admin-frame/internal/robotgateway/observability"
	robotgatewayadmin "github.com/admin-frame/admin-frame/internal/robotgateway/transport/admin"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/tenant/app"
	tenantadmin "github.com/admin-frame/admin-frame/internal/tenant/transport/admin"
)

// registerRoutes 装配 A 端依赖并注册本端路由。
//
// rt 由 NewAuthorizer 阶段构造并复用：IAM 管理端与鉴权中间件必须看到同一份
// 角色 / 绑定数据，否则本地内存模式下会出现「刚授权的角色不生效」。
// identityRT 用于注册身份域（登录 / 刷新 / 登出 / 会话管理）路由。
func registerRoutes(deps *platform.Deps, mux *http.ServeMux, rt *iamRuntime,
	identityRT *identityruntime.Runtime, appCfg *appconfig.Config) error {
	if rt != nil && rt.Handler != nil {
		iamadmin.Register(mux, rt.Handler, deps.AuthMW, deps.RequirePermission)
	}
	if identityRT != nil && identityRT.Handler != nil {
		identityadmin.Register(mux, identityRT.Handler, deps.AuthMW, deps.RequirePermission)
	}
	// SCIM 2.0 协议端点：独立 Bearer 鉴权，不挂 JWT 中间件（§21.1.2）。
	if identityRT != nil && identityRT.ScimHandler != nil {
		identityscim.Register(mux, identityRT.ScimHandler)
	}
	auditRT, err := auditruntime.New(deps, appCfg.Audit)
	if err != nil {
		return err
	}
	if auditRT != nil && auditRT.Handler != nil {
		auditadmin.Register(mux, auditRT.Handler, deps.AuthMW, deps.RequirePermission)
	}
	tenantRT, err := tenantruntime.New(deps, tenantSessionRevoker(identityRT), appCfg.Tenant, appCfg.Filestore)
	if err != nil {
		return err
	}
	if tenantRT != nil && tenantRT.Handler != nil {
		tenantadmin.Register(mux, tenantRT.Handler, deps.AuthMW, deps.RequirePermission)
	}
	// ENT-10：通知管理端（查询 / 代发 / DLQ 补偿 / 模板管理）+ 邀请邮件接入。
	// A 端只需要轻量出口（编排消费在 worker）；async 未启用（单进程最小形态）
	// 时整体跳过，租户邀请保持「只落库不发送」阶段语义。
	services, err := notificationruntime.NewAdminServices(deps)
	if err != nil {
		return err
	}
	// ENT-11：featureflag 装配——管理路由 + 邀请邮件灰度开关
	// （tenant.invitation_email）。装配失败不阻断通知链路
	// （保持 ENT-10 语义），但记入装配错误以便排查。
	flagRT, ferr := featureflagruntime.New(deps, featureflagruntime.Options{Service: "admin-api"})
	if ferr != nil {
		deps.Logger.Warn("featureflag runtime unavailable, flag management disabled", "error", ferr)
	}
	if flagRT != nil {
		if flagRT.Handler != nil {
			featureflagadmin.Register(mux, flagRT.Handler, deps.AuthMW, deps.RequirePermission)
		}
		if tenantRT != nil && flagRT.Evaluator != nil {
			tenantRT.SetFeatureEvaluator(featureflagruntime.NewTenantEvaluator(flagRT.Evaluator))
		}
	}
	// M1-3：配置中心管理面（配置键 / 版本 / 发布 / 审批 / 回滚）。
	// 装配失败不阻断其它管理链路（与 featureflag 口径一致），记录错误便于排查；
	// 启动期 baseline 播种失败会由 New 返回错误，同样只降级本域路由。
	configRT, cerr := configcenterruntime.New(deps, configcenterruntime.Options{Service: "admin-api"})
	if cerr != nil {
		deps.Logger.Warn("configcenter runtime unavailable, config management disabled", "error", cerr)
	}
	if configRT != nil && configRT.Handler != nil {
		if configRT.Metrics != nil {
			configcenteradmin.Register(mux, configRT.Handler, deps.AuthMW, deps.RequirePermission,
				configRT.Metrics)
		} else {
			configcenteradmin.Register(mux, configRT.Handler, deps.AuthMW, deps.RequirePermission)
		}
	}
	// ADR-0017：安装向导经 admin-api 代理到 config-api（mTLS），无 JWT。
	registerInstallProxy(deps, mux)
	// M1-7：管理面进程内动态刷新（5s ±20%）；未配置快照公钥时为空操作。
	if configRT != nil {
		configRT.StartRefresh(deps, 0)
	}
	// ADR-0015：把热更视图接到运行时参数（限流 / 幂等 TTL / 异步 relay）。
	if configRT != nil {
		configRT.ApplyRuntimeParams(deps)
	}
	if services != nil {
		if tenantRT != nil {
			tenantRT.SetInvitationNotifier(notificationruntime.NewInvitationNotifier(services.Dispatcher, ""))
		}
		notificationHandler, herr := notificationrest.NewHandler(notificationrest.HandlerConfig{
			Queries:   services.Queries,
			Templates: services.Templates,
			Replay:    services.Replay,
			Send:      services.Send,
			Channel:   "admin",
		})
		if herr != nil {
			return herr
		}
		notificationadmin.Register(mux, notificationHandler, deps.AuthMW, deps.RequirePermission)
	}
	// 机器人网关管理面：设备注册表与验签公钥治理。
	// 装配失败只降级本域路由，不阻断其它 A 端链路（与 featureflag / configcenter 口径一致）；
	// 但失败原因必须进日志，否则会退化成「接口莫名 404」。
	if err := registerRobotGateway(deps, mux); err != nil {
		deps.Logger.Warn("robotgateway admin runtime unavailable, robot management disabled", "error", err)
	}
	// 文件中心（docs/design/filestore/filestore.md）：未启用时 Handler 为 nil，路由不注册（404）。
	if err := registerFilestore(deps, mux, appCfg); err != nil {
		deps.Logger.Warn("filestore admin runtime unavailable, file management disabled", "error", err)
	}
	return nil
}

// registerFilestore 装配 A 端文件中心路由。
func registerFilestore(deps *platform.Deps, mux *http.ServeMux, appCfg *appconfig.Config) error {
	if appCfg == nil {
		return nil
	}
	rt, err := filestoreruntime.New(deps, appCfg.Filestore, filestoreruntime.Options{
		Channel: "admin", Service: "admin-api", BuildHandler: true,
	})
	if err != nil {
		return err
	}
	if rt == nil || rt.Handler == nil {
		return nil
	}
	filestoreadmin.Register(mux, rt.Handler, deps.AuthMW, deps.RequirePermission)
	return nil
}

// registerRobotGateway 装配机器人网关 A 端管理路由（设备 + 公钥）。
//
// 管理面不加载签名私钥：私钥只属于 biz-api 的签发链路（需求文档 §7）。
func registerRobotGateway(deps *platform.Deps, mux *http.ServeMux) error {
	gatewayRT, err := robotgatewayruntime.NewAdmin(deps, robotgatewayruntime.Options{})
	if err != nil {
		return err
	}
	client := robotTunnelClient(deps)
	var tunnelDispatcher robotgatewayadmin.TunnelKeyDispatcher
	var tunnelMonitor robotgatewayadmin.TunnelSessionReader
	var tunnelTelemetry robotgatewayadmin.TunnelTelemetryReader
	var tunnelActions robotgatewayadmin.TunnelActionDispatcher
	if client != nil {
		tunnelDispatcher = client
		monitor := robotTunnelMonitor{client: client}
		tunnelMonitor = monitor
		tunnelTelemetry = monitor
		tunnelActions = monitor
	}
	handler, err := robotgatewayadmin.NewHandler(robotgatewayadmin.HandlerOptions{
		Devices: gatewayRT.DeviceAdmin,
		Keys:    gatewayRT.KeyAdmin,
		Audit:   robotGatewayEmitter(deps),
		IDs:     deps.IDs,
		Service: deps.Config.Service,
		// 隧道内部接口按需启用（ADR-0021）：未配置 ROBOT_TUNNEL_INTERNAL_URL 时
		// 吊销只落库，响应标记 tunnel_dispatch=unconfigured。
		Tunnel:    tunnelDispatcher,
		Monitor:   tunnelMonitor,
		Telemetry: tunnelTelemetry,
		Actions:   tunnelActions,
		// 版本台账只读（GA-10）：数据由隧道进程在设备登录时写穿。
		Versions: gatewayRT.DeviceVersions,
		Install:  gatewayRT.Install,
	})
	if err != nil {
		return err
	}
	robotgatewayadmin.Register(mux, handler, deps.AuthMW, deps.RequirePermission)
	return nil
}

// robotTunnelClient 构造隧道内部 API 客户端；未配置地址时返回 nil。
func robotTunnelClient(deps *platform.Deps) *robottunnelclient.Client {
	client := robottunnelclient.NewFromEnv(deps.Config.Service)
	if !client.Enabled() {
		deps.Logger.Warn("robot tunnel internal endpoint is not configured; robot monitoring and tunnel dispatch are unavailable",
			"env_var", robottunnelclient.URLEnv)
		return nil
	}
	if err := client.Validate(); err != nil {
		// 保留客户端使下发显式失败；不能把配置错误当成未启用或静默单跳。
		deps.Logger.Error("robot tunnel dispatcher unavailable: invalid client configuration", "error", err)
	}
	return client.WithMetrics(affinityClientMetrics(deps))
}

var (
	affinityMetricsOnce sync.Once
	affinityMetrics     *robotgatewayobs.AffinityClientMetrics
)

// affinityClientMetrics 注册调用方侧的亲和指标（pod 不可达只在调用方可见）。
//
// 用 Once：注册表重复注册同一个 collector 会返回错误，而 Register 可能被多次调用。
func affinityClientMetrics(deps *platform.Deps) *robotgatewayobs.AffinityClientMetrics {
	affinityMetricsOnce.Do(func() {
		registered, err := robotgatewayobs.RegisterAffinityClient(deps.Metrics)
		if err != nil {
			deps.Logger.Warn("robot tunnel affinity client metrics disabled", "error", err)
			return
		}
		affinityMetrics = registered
	})
	return affinityMetrics
}

// robotGatewayEmitter 选择机器人网关的审计出口。
//
// 与 notification / featureflag 一致：有 outbox 走 outbox（与业务事务同源），
// 否则退到审计表 + 结构化日志双出口。设备与密钥变更属于必审动作（AUD-01）。
func robotGatewayEmitter(deps *platform.Deps) audit.Emitter {
	slogEmitter := platformaudit.SlogEmitter{Log: deps.Logger}
	if deps.Async != nil && deps.Async.Store() != nil {
		return platformaudit.OutboxEmitter{Topic: "robotgateway.audit", Events: deps.Async.Store()}
	}
	if deps.Database != nil {
		return platformaudit.MultiEmitter{
			platformaudit.SQLEmitter{DB: deps.Database.SQL()},
			slogEmitter,
		}
	}
	return slogEmitter
}

// registerInstallProxy 挂载 /admin/v1/install/* → config-api（mTLS 客户端）。
func registerInstallProxy(deps *platform.Deps, mux *http.ServeMux) {
	base := strings.TrimSpace(os.Getenv("CONFIG_API_URL"))
	if base == "" {
		deps.Logger.Warn("install proxy skipped: CONFIG_API_URL empty")
		return
	}
	env := ""
	if deps != nil && deps.Config != nil {
		env = deps.Config.Env
	}
	client, err := secretruntime.LoadClientHTTPFromEnvFor(env)
	if err != nil {
		deps.Logger.Warn("install proxy skipped: mTLS client unavailable", "error", err)
		return
	}
	configboot.NewInstallProxy(base, client).Register(mux)
	deps.Logger.Info("install proxy enabled", "upstream", base)
}

// tenantSessionRevoker 提取 identity 的租户会话撤销器；身份域未启用时返回 nil。
//
// nil 时租户停用只改状态不撤令牌——仅允许出现在 identity.enabled=false 的
// 部署里；正常 A 端装配两者同时启用，撤销链路必须闭合（D-02=①）。
func tenantSessionRevoker(identityRT *identityruntime.Runtime) app.SessionRevoker {
	if identityRT == nil {
		return nil
	}
	return identityRT.TenantRevoker
}
