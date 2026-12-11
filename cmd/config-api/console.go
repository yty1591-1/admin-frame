package main

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/cmd/internal/auditruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/configboot"
	configcenterruntime "github.com/admin-frame/admin-frame/cmd/internal/configcenterruntime"
	iamruntime "github.com/admin-frame/admin-frame/cmd/internal/iamruntime"
	identityruntime "github.com/admin-frame/admin-frame/cmd/internal/identityruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	tenantruntime "github.com/admin-frame/admin-frame/cmd/internal/tenantruntime"
	auditconfig "github.com/admin-frame/admin-frame/internal/audit/config"
	auditadmin "github.com/admin-frame/admin-frame/internal/audit/transport/admin"
	configcenteradmin "github.com/admin-frame/admin-frame/internal/configcenter/transport/admin"
	"github.com/admin-frame/admin-frame/internal/iam"
	iamconfig "github.com/admin-frame/admin-frame/internal/iam/config"
	iamadmin "github.com/admin-frame/admin-frame/internal/iam/transport/admin"
	identityapp "github.com/admin-frame/admin-frame/internal/identity/app"
	identityconfig "github.com/admin-frame/admin-frame/internal/identity/config"
	identitydomain "github.com/admin-frame/admin-frame/internal/identity/domain"
	identityadmin "github.com/admin-frame/admin-frame/internal/identity/transport/admin"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformauthn "github.com/admin-frame/admin-frame/internal/platform/authn"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/internal/platform/httpserver"
	"github.com/admin-frame/admin-frame/internal/security"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
	"github.com/admin-frame/admin-frame/pkg/rbac"
)

// 控制台面默认监听；可用 CONFIG_API_CONSOLE_ADDR 覆盖。
const defaultConsoleAddr = ":8086"

// consoleFace 是 config-api 第二监听面（浏览器控制台），与内部 mTLS 面隔离。
type consoleFace struct {
	addr      string
	tlsConfig *tls.Config
	handler   http.Handler
	cfg       *platformconfig.Config
}

// startConsoleFace 绑定控制台端口并挂到后台 Serve；绑定失败 fail-closed。
//
// 路由：identity / iam / configcenter 管理面，以及强制 action_prefix=config. 的审计查询。
// boot 来自本地库自举（清单第 12 项）；安装未 ready 时仍挂配置管理路由，登录面可降级。
func startConsoleFace(deps *platform.Deps, configRT *configcenterruntime.Runtime,
	build httpserver.BuildInfo, boot *configcenterruntime.ConsoleBootstrap) error {
	if deps == nil || deps.Config == nil {
		return fmt.Errorf("config console requires platform deps")
	}
	if configRT == nil || configRT.Handler == nil {
		return fmt.Errorf("config console requires configcenter management handler")
	}

	addr := strings.TrimSpace(os.Getenv("CONFIG_API_CONSOLE_ADDR"))
	if addr == "" {
		addr = defaultConsoleAddr
	}
	consoleTLS, err := secretruntime.LoadConsoleServerTLSFromEnvFor(deps.Config.Env)
	if err != nil {
		return fmt.Errorf("console tls: %w", err)
	}

	face, err := buildConsoleFace(deps, configRT, build, addr, consoleTLS, boot)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", face.addr)
	if err != nil {
		return fmt.Errorf("console listen %s: %w", face.addr, err)
	}
	deps.Logger.Info("config console listener bound",
		"addr", ln.Addr().String(), "install_ready", boot != nil && boot.Ready)
	deps.Background(func(ctx context.Context) error {
		return httpserver.ServeListener(ctx, face.cfg, ln, face.handler, deps.Logger, face.tlsConfig)
	})
	return nil
}

func buildConsoleFace(deps *platform.Deps, configRT *configcenterruntime.Runtime,
	build httpserver.BuildInfo, addr string, consoleTLS *tls.Config,
	boot *configcenterruntime.ConsoleBootstrap) (*consoleFace, error) {
	consoleCfg := *deps.Config
	consoleCfg.Channel = "admin"
	consoleCfg.Addr = addr
	consoleCfg.Auth.ExpectedChannel = "admin"
	consoleCfg.Auth.Mode = platformconfig.AuthModeJWT
	if strings.TrimSpace(consoleCfg.Auth.JWT.Alg) == "" {
		consoleCfg.Auth.JWT.Alg = "HS256"
	}
	if strings.TrimSpace(consoleCfg.Auth.JWT.Issuer) == "" {
		consoleCfg.Auth.JWT.Issuer = "admin-frame"
	}
	// 配置台令牌独立 aud，与管理台 admin 令牌互不认（设计 §9.2 / §7#13）。
	consoleCfg.Auth.JWT.Audience = []string{iam.AudienceConfigConsole}
	if strings.TrimSpace(consoleCfg.Auth.JWT.Secret) == "" {
		secret, serr := resolveConsoleJWTSecret(deps.Config.Env, boot)
		if serr != nil {
			return nil, serr
		}
		consoleCfg.Auth.JWT.Secret = secret
	}
	if consoleCfg.HTTP.Timeout < 30*time.Second {
		consoleCfg.HTTP.Timeout = 30 * time.Second
	}

	consoleDeps := *deps
	consoleDeps.Config = &consoleCfg

	authMW, err := platformauthn.NewAuthMiddleware(consoleCfg.Auth, auth.ChannelAdmin, consoleCfg.Env)
	if err != nil {
		return nil, fmt.Errorf("console auth: %w", err)
	}

	iamRT, iamErr := newConsoleIAM(&consoleDeps)
	if iamErr != nil {
		deps.Logger.Warn("config console iam unavailable; permission checks fail-closed", "error", iamErr)
	}
	var requirePermission auth.PermissionMiddleware
	if iamRT != nil && iamRT.Authorizer != nil {
		requirePermission = iamRT.Authorizer.Require
	} else {
		requirePermission = security.NewAuthorizer(nil).Require
	}

	mux := http.NewServeMux()
	if iamRT != nil && iamRT.Handler != nil {
		iamadmin.Register(mux, iamRT.Handler, authMW, requirePermission)
	}

	identityRT, identityErr := newConsoleIdentity(&consoleDeps, boot, iamRT)
	if identityErr != nil {
		deps.Logger.Warn("config console identity unavailable; login routes not registered",
			"error", identityErr)
	} else if identityRT != nil && identityRT.Handler != nil {
		identityadmin.Register(mux, identityRT.Handler, authMW, requirePermission)
	}

	if configRT.Metrics != nil {
		configcenteradmin.Register(mux, configRT.Handler, authMW, requirePermission, configRT.Metrics)
	} else {
		configcenteradmin.Register(mux, configRT.Handler, authMW, requirePermission)
	}

	var auditCfg auditconfig.AuditConfig
	auditCfg.ApplyDefaults()
	auditRT, auditErr := auditruntime.New(&consoleDeps, auditCfg)
	if auditErr != nil {
		deps.Logger.Warn("config console audit unavailable", "error", auditErr)
	} else if auditRT != nil && auditRT.Handler != nil {
		auditAuth := func(next http.Handler) http.Handler {
			return authMW(forceConfigAuditPrefix(next))
		}
		auditadmin.Register(mux, auditRT.Handler, auditAuth, requirePermission)
	}

	root := http.NewServeMux()
	httpserver.MountHealth(root, deps.Health)
	httpserver.MountVersion(root, build)
	if deps.Metrics != nil {
		httpserver.MountMetrics(root, deps.Metrics.Handler())
	}
	root.Handle("/", mux)

	pipeline, err := httpserver.NewPipeline(httpserver.PipelineConfig{
		Timeout:         consoleCfg.HTTP.Timeout,
		BodyLimitBytes:  consoleCfg.HTTP.BodyLimitBytes,
		Channel:         consoleCfg.Channel,
		RateLimit:       consoleCfg.RateLimit,
		RateLimitSource: deps.RateLimitParams,
		Idempotency:     consoleCfg.Idempotency,
		IdempotencyTTL:  deps.IdempotencyTTL,
		CORS:            consoleCfg.CORS,
	}, httpserver.PipelineDeps{
		Logger:   deps.Logger,
		Metrics:  deps.Metrics,
		Tracer:   deps.Tracer,
		Redis:    deps.Redis,
		ClientIP: deps.ClientIP,
	})
	if err != nil {
		return nil, fmt.Errorf("console pipeline: %w", err)
	}
	return &consoleFace{
		addr:      addr,
		tlsConfig: consoleTLS,
		handler:   pipeline(root),
		cfg:       &consoleCfg,
	}, nil
}

func resolveConsoleJWTSecret(env string, boot *configcenterruntime.ConsoleBootstrap) (string, error) {
	// 优先本地 Peek 的业务 JWT（与 admin-api 同源）；部署侧覆盖仅作演练逃生口。
	if boot != nil && strings.TrimSpace(boot.JWTSecret) != "" {
		return strings.TrimSpace(boot.JWTSecret), nil
	}
	if secret := strings.TrimSpace(os.Getenv("CONFIG_API_CONSOLE_JWT_SECRET")); secret != "" {
		return secret, nil
	}
	if platformconfig.IsProdLikeEnv(env) {
		return "", fmt.Errorf("console jwt secret unavailable when env=%s (install not ready or local bootstrap missing)",
			strings.TrimSpace(env))
	}
	return configboot.InstallPendingJWTSecret, nil
}

func newConsoleIAM(deps *platform.Deps) (*iamruntime.Runtime, error) {
	iamCfg := iamconfig.IAMConfig{}
	iamCfg.ApplyDefaults()
	iamCfg.Normalize()
	if iamCfg.Mode == iamconfig.IAMModeOff {
		iamCfg.Mode = iamconfig.IAMModeEnforce
	}
	if deps.Redis == nil || !deps.Config.Redis.Enabled() {
		iamCfg.Cache.Driver = iamconfig.IAMCacheDriverMemory
		if platformconfig.IsProdLikeEnv(deps.Config.Env) {
			return nil, fmt.Errorf("console iam requires redis in env=%s", deps.Config.Env)
		}
	}
	if err := iamCfg.Validate(deps.Config.Env, deps.Config.Channel, deps.Config.DB.Driver,
		deps.Config.Redis.Enabled(), deps.Config.Async.Enabled); err != nil {
		return nil, err
	}
	return iamruntime.New(deps, iamCfg, iamruntime.Options{StaticChecker: consoleStaticChecker()})
}

func consoleStaticChecker() *rbac.Checker {
	checker := rbac.New(rbac.WithSuperRoles("admin"))
	checker.GrantRole("ops",
		rbac.Permission(iam.PermPermissionRead),
		rbac.Permission(iam.PermRoleRead),
		rbac.Permission(iam.PermBindingRead),
		rbac.Permission(iam.PermChangeRead),
		rbac.Permission(iam.PermAuditRead),
		rbac.Permission(iam.PermConfigRead),
		rbac.Permission(iam.PermConfigConsoleAccess),
	)
	return checker
}

func newConsoleIdentity(deps *platform.Deps, boot *configcenterruntime.ConsoleBootstrap,
	iamRT *iamruntime.Runtime) (*identityruntime.Runtime, error) {
	identityCfg := identityconfig.IdentityConfig{}
	identityCfg.ApplyDefaults()
	identityCfg.Enabled = true
	applyConsoleIdentitySecrets(deps.Config.Env, &identityCfg, boot)
	if platformconfig.IsProdLikeEnv(deps.Config.Env) && (boot == nil || !boot.Ready) {
		return nil, fmt.Errorf("console identity requires install ready and local secret bootstrap when env=%s",
			deps.Config.Env)
	}

	if err := identityCfg.Validate(deps.Config.Env, deps.Config.Channel,
		deps.Config.Auth.EffectiveMode(deps.Config.Env), deps.Config.DB.Driver,
		deps.Config.Redis.Enabled(), deps.Config.Async.Enabled); err != nil {
		return nil, err
	}
	bind, err := tenantruntime.MembershipBinding(deps)
	if err != nil {
		return nil, err
	}
	var loader security.SnapshotLoader
	if iamRT != nil {
		loader = iamRT.Loader
	}
	return identityruntime.New(deps, identityCfg, bind,
		identityruntime.WithAccessAudience([]string{iam.AudienceConfigConsole}),
		identityruntime.WithLoginGate(consoleLoginGate(loader)),
	)
}

// consoleLoginGate 在签发 config-console 令牌前校验 config:console:access。
//
// 无权限返回 40300；快照依赖不可用失败关闭（503），不降级放行。
func consoleLoginGate(loader security.SnapshotLoader) identityapp.LoginGate {
	return func(ctx context.Context, account *identitydomain.Account) error {
		if account == nil || strings.TrimSpace(account.ID) == "" {
			return apperr.Forbidden("config console access denied")
		}
		if loader == nil {
			return apperr.Unavailable("config console authorization unavailable")
		}
		snapshot, err := loader.LoadSnapshot(ctx, auth.Principal{
			SubjectID: account.ID,
			Channel:   auth.ChannelAdmin,
		})
		if err != nil {
			return err
		}
		if !snapshot.HasPermission(iam.PermConfigConsoleAccess.String()) {
			return apperr.Forbidden("config console access denied")
		}
		return nil
	}
}

// applyConsoleIdentitySecrets 注入与 admin-api 同源的身份密钥；未 ready 时仅 local 回退固定开发密钥。
func applyConsoleIdentitySecrets(env string, cfg *identityconfig.IdentityConfig,
	boot *configcenterruntime.ConsoleBootstrap) {
	if cfg == nil || !cfg.Enabled {
		return
	}
	if boot != nil && boot.Ready {
		if cfg.HashKey == "" && boot.IdentityHashKey != "" {
			cfg.HashKey = boot.IdentityHashKey
			if cfg.HashKeyID == "" {
				cfg.HashKeyID = "v1"
			}
		}
		secretruntime.ApplyIdentitySubjectKey(cfg, boot.IdentitySubjectKey)
		if boot.IdentityMFASecretKey != "" && cfg.MFA.SecretKey == "" {
			cfg.MFA.SecretKey = boot.IdentityMFASecretKey
		}
		if platformconfig.IsProdLikeEnv(env) {
			cfg.MFA.AdminRequired = true
		}
		return
	}
	if !platformconfig.IsLocalDevEnv(env) {
		return
	}
	const (
		localHashKey    = "c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00c0ffee00"
		localSubjectKey = "faceb00cfaceb00cfaceb00cfaceb00cfaceb00cfaceb00cfaceb00cfaceb00c"
		localKeyID      = "v1"
	)
	if cfg.HashKey == "" {
		cfg.HashKey = localHashKey
		if cfg.HashKeyID == "" {
			cfg.HashKeyID = localKeyID
		}
	}
	if len(cfg.Subject.Keys) == 0 {
		cfg.Subject.ActiveKeyID = localKeyID
		cfg.Subject.Keys = []identityconfig.IdentityMFAKeyConfig{{
			ID:  localKeyID,
			Key: localSubjectKey,
		}}
	}
}

// forceConfigAuditPrefix 强制配置台审计查询落在 config.* 动作树下。
func forceConfigAuditPrefix(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		prefix := strings.TrimSpace(q.Get("action_prefix"))
		switch {
		case prefix == "":
			q.Set("action_prefix", "config.")
		case prefix == "config." || strings.HasPrefix(prefix, "config."):
		default:
			traceID := apiresp.TraceIDFromContext(r.Context())
			apiresp.FromError(w, apperr.Forbidden("action_prefix must start with config."), traceID)
			return
		}
		cloned := r.Clone(r.Context())
		cloned.URL.RawQuery = q.Encode()
		next.ServeHTTP(w, cloned)
	})
}
