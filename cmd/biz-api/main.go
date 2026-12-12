package main

import (
	"encoding/json"
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	appconfig "github.com/admin-frame/admin-frame/cmd/internal/appconfig"
	"github.com/admin-frame/admin-frame/cmd/internal/configboot"
	configcenterruntime "github.com/admin-frame/admin-frame/cmd/internal/configcenterruntime"
	iamruntime "github.com/admin-frame/admin-frame/cmd/internal/iamruntime"
	identityruntime "github.com/admin-frame/admin-frame/cmd/internal/identityruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/runtimebind"
	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	tenantruntime "github.com/admin-frame/admin-frame/cmd/internal/tenantruntime"
	iamconfig "github.com/admin-frame/admin-frame/internal/iam/config"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/internal/platform/httpserver"
	"github.com/admin-frame/admin-frame/internal/security"
	"github.com/admin-frame/admin-frame/internal/shared/deployenv"
	"github.com/admin-frame/admin-frame/pkg/configclient"
	"github.com/admin-frame/admin-frame/pkg/rbac"

	// 注册全部云存储驱动；不需要多云时可按需改为单一驱动包。
	_ "github.com/admin-frame/admin-frame/pkg/storage/all"
)

// 由 -ldflags -X 注入（RELS-03）；本地默认 dev。
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

func main() {
	if err := run(); err != nil {
		log.Printf("biz-api: %v", err)
		os.Exit(1)
	}
}

// run 只做装配声明；平台生命周期由 platform.Run 统一负责。
//
// IAM 与身份域运行时各自在装配期构造一次：身份域的撤销检查器必须在 AuthMW
// 构造前返回（NewSessionValidator），路由注册复用同一实例。
func run() error {
	ctx := context.Background()
	boot, err := configboot.Load(ctx)
	if err != nil {
		return fmt.Errorf("config boot: %w", err)
	}
	// 先 Resolve 再 Validate：JWT / identity 明文只来自 secretclient。
	jwtSecret, err := secretruntime.ResolveJWTSecretFromEnv(ctx, boot.Env)
	if err != nil {
		return fmt.Errorf("jwt secret: %w", err)
	}
	// 对象存储凭据：走密钥子域（config_secret）；缺失时由装配阶段决定是否致命。
	storageAK, storageSK, _ := secretruntime.ResolveStorageS3CredentialsFromEnv(ctx, boot.Env)
	redisPassword, _ := secretruntime.ResolveRedisPasswordFromEnv(ctx, boot.Env)
	asyncBrokerURL, _ := secretruntime.ResolveAsyncBrokerURLFromEnv(ctx, boot.Env)
	hashKey, mfaSecret, err := secretruntime.ResolveIdentitySecretsFromEnv(ctx, boot.Env)
	if err != nil {
		if platformconfig.IsLocalDevEnv(boot.Env) {
			hashKey, mfaSecret = "", ""
		} else {
			return fmt.Errorf("identity secrets: %w", err)
		}
	}
	samlPrivateKey, _ := secretruntime.ResolveIdentitySAMLPrivateKeyFromEnv(ctx, boot.Env)
	var robotGatewayPrivateKey string
	secretClient, secretErr := secretruntime.NewFromEnv()
	if secretErr == nil {
		robotGatewayPrivateKey, secretErr = secretruntime.ResolveRobotGatewaySigningKey(ctx, boot.Env, secretClient)
	}
	if secretErr != nil {
		// 生产 / 预发必须启动失败：缺签名私钥意味着机器人通道整体不可用，
		// 静默跳过只会把问题推迟成「接口 404」。本地允许降级，
		// 由 registerRobotGatewayToken 登记 /readyz 检查项。
		if deployenv.IsProdLike(boot.Env) {
			return fmt.Errorf("robotgateway signing key: %w", secretErr)
		}
		robotGatewayPrivateKey = ""
	}
	subjectKey, _ := secretruntime.ResolveIdentitySubjectKeyFromEnv(ctx, boot.Env)
	appCfg, err := appconfig.LoadFromValues(func() (map[string]json.RawMessage, error) {
		// Env 必须在此注入，供 Normalize/Validate 使用（CC-R-01）。
		values := configboot.WithProcessIdentity(boot.Values, configboot.ProcessIdentity{
			Service: "biz-api", Channel: "biz", Env: boot.Env, Addr: ":8082",
		})
		// B 端须启用登录路由；与 admin 同属进程能力，不走共享快照默认。
		values["identity.enabled"] = configboot.JSONBool(true)
		// identity 强依赖 jwt；非生产快照可能仍是 demo，须覆盖而不能 SetIfEmpty。
		values["auth.mode"] = configboot.JSONString("jwt")
		configboot.SetStringIfEmpty(values, "auth.jwt.alg", "HS256")
		configboot.SetStringIfEmpty(values, "auth.jwt.issuer", "admin-frame")
		configboot.SetIfEmpty(values, "auth.jwt.audience", json.RawMessage(`["biz"]`))
		configboot.ApplyChannelProcessDefaults(values, boot.Env, "biz")
		configboot.ApplyDeployOverlays(values)
		values[secretruntime.JWTSecretValueKey] = configboot.JSONString(jwtSecret)
		if storageAK != "" {
			values[secretruntime.StorageS3AccessKeyValueKey] = configboot.JSONString(storageAK)
		}
		if storageSK != "" {
			values[secretruntime.StorageS3SecretKeyValueKey] = configboot.JSONString(storageSK)
		}
		if redisPassword != "" {
			values[secretruntime.RedisPasswordValueKey] = configboot.JSONString(redisPassword)
		}
		if asyncBrokerURL != "" {
			values[secretruntime.AsyncBrokerURLValueKey] = configboot.JSONString(asyncBrokerURL)
		}
		if hashKey != "" {
			values[secretruntime.IdentityHashKeyValueKey] = configboot.JSONString(hashKey)
		}
		if mfaSecret != "" {
			values[secretruntime.IdentityMFASecretValueKey] = configboot.JSONString(mfaSecret)
		}
		// SAML 仅 channel=c；enabled=false 时注入私钥会触发 Validate 失败。
		if samlPrivateKey != "" && strings.EqualFold(configclient.ValueAsString(values["identity.saml.enabled"]), "true") {
			values[secretruntime.IdentitySAMLPrivateKeyValueKey] = configboot.JSONString(samlPrivateKey)
		}
		// 缺必填键时 fail-fast：B 端无法自行修复，等 admin 向导补齐（ADR-0018）。
		if err := configboot.RequireComplete("biz-api", values); err != nil {
			return nil, err
		}
		return values, nil
	})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	secretruntime.ApplyIdentitySubjectKey(&appCfg.Identity, subjectKey)
	var (
		iamOnce     sync.Once
		iamRT       *iamruntime.Runtime
		iamErr      error
		identityOn  sync.Once
		identityRT  *identityruntime.Runtime
		identityErr error
		// tenantBind 由 NewAuthGuards 填充（buildGuards 先于 buildAuthN 执行），
		// identity 运行时在构造期读取，平台 Deps 不再承载业务语义函数字段。
		tenantBind runtimebind.Tenant
	)
	buildIAM := func(deps *platform.Deps) (*iamruntime.Runtime, error) {
		iamOnce.Do(func() { iamRT, iamErr = newIAMRuntime(deps, appCfg.IAM) })
		return iamRT, iamErr
	}
	buildIdentity := func(deps *platform.Deps) (*identityruntime.Runtime, error) {
		identityOn.Do(func() {
			identityRT, identityErr = identityruntime.New(deps, appCfg.Identity, tenantBind)
		})
		return identityRT, identityErr
	}
	return platform.Run(context.Background(), platform.Options{
		Config: &appCfg.Config,
		Build:  httpserver.BuildInfo{Version: version, Commit: commit, BuildTime: buildTime},
		// B 端是多租户通道：认证通过后还需确认商户仍在服务期（ENT-09），
		// 并执行 API 配额（ENT-14）。守卫顺序由 tenantruntime 显式声明：
		// 租户状态 → 配额，均包在 AuthMW 内层。
		NewAuthGuards: func(deps *platform.Deps) ([]func(http.Handler) http.Handler, error) {
			guards, bind, err := tenantruntime.AuthGuards(deps)
			if err != nil {
				return nil, err
			}
			tenantBind = bind
			return guards, nil
		},
		NewSessionValidator: func(deps *platform.Deps) (platform.SessionValidator, error) {
			built, err := buildIdentity(deps)
			if err != nil {
				return nil, err
			}
			if built == nil || built.Checker == nil {
				return nil, nil
			}
			return built.Checker, nil
		},
		NewAuthorizer: func(deps *platform.Deps) (*security.Authorizer, error) {
			built, err := buildIAM(deps)
			if err != nil {
				return nil, err
			}
			return built.Authorizer, nil
		},
		Register: func(deps *platform.Deps, mux *http.ServeMux) error {
			configboot.RegisterInstallReadyCheck(deps.Health, boot.ConfigAPIURL, boot.HTTPClient)
			built, err := buildIAM(deps)
			if err != nil {
				return err
			}
			identityBuilt, err := buildIdentity(deps)
			if err != nil {
				return err
			}
			secretClient, serr := secretruntime.NewFromEnv()
			if serr != nil {
				return fmt.Errorf("secretclient: %w", serr)
			}
			deps.Logger.Info("secretclient enabled")
			if ferr := secretruntime.WarmDemoHMAC(context.Background(), secretClient,
				appCfg.Env, deps.Logger); ferr != nil {
				deps.Logger.Warn("demo hmac secret warm failed", "err", ferr)
			}
			// 动态刷新：快照可用性 / stale 指标 + ADR-0015 白名单键热更视图。
			if refreshRT, rerr := configcenterruntime.NewRefresh(deps); rerr != nil {
				deps.Logger.Warn("configcenter refresh unavailable", "err", rerr)
			} else if refreshRT != nil {
				refreshRT.StartRefresh(deps, 0)
				// ADR-0015：入口限流跟随热更视图，`rate_limit.*` 发布后无需重启。
				refreshRT.ApplyRuntimeParams(deps)
			}
			return registerRoutes(deps, mux, built, identityBuilt, robotGatewayPrivateKey, appCfg.RobotGateway, appCfg.Filestore)
		},
	})
}

// newIAMRuntime 装配 B 端 IAM，并注入 B 端静态回滚表。
func newIAMRuntime(deps *platform.Deps, iamCfg iamconfig.IAMConfig) (*iamruntime.Runtime, error) {
	return iamruntime.New(deps, iamCfg, iamruntime.Options{StaticChecker: staticChecker()})
}

// staticChecker 是 mode=off 的回滚表：当前不授予任何业务权限。
//
// 刻意不授予 IAM 管理权限点：B 端自助授权必须走 enforce + 真实绑定，
// 否则一次配置回滚（enforce → off）就会把商户管理员权限放大给所有员工。
// 后续接入 B 端业务域时，仅可在本表补充该域的只读回滚权限。
func staticChecker() *rbac.Checker {
	return rbac.New()
}
