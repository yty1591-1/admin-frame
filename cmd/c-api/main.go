package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	appconfig "github.com/admin-frame/admin-frame/cmd/internal/appconfig"
	"github.com/admin-frame/admin-frame/cmd/internal/configboot"
	configcenterruntime "github.com/admin-frame/admin-frame/cmd/internal/configcenterruntime"
	identityruntime "github.com/admin-frame/admin-frame/cmd/internal/identityruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/runtimebind"
	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/internal/platform/httpserver"
	"github.com/admin-frame/admin-frame/pkg/configclient"

	// 注册全部云存储驱动；C 端如需独立裁剪可只 import 所需驱动。
	_ "github.com/admin-frame/admin-frame/pkg/storage/all"
	// 注册阿里云短信驱动，供 identity.sms.driver=aliyun 使用。
	_ "github.com/admin-frame/admin-frame/pkg/sms/aliyun"
)

// 由 -ldflags -X 注入（RELS-03）；本地默认 dev。
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

func main() {
	if err := run(); err != nil {
		log.Printf("c-api: %v", err)
		os.Exit(1)
	}
}

// run 只做装配声明；平台生命周期由 platform.Run 统一负责。
//
// 身份域运行时在装配期构造一次：撤销检查器必须在 AuthMW 构造前返回
// （NewSessionValidator），路由注册复用同一实例。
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
	subjectKey, _ := secretruntime.ResolveIdentitySubjectKeyFromEnv(ctx, boot.Env)
	appCfg, err := appconfig.LoadFromValues(func() (map[string]json.RawMessage, error) {
		// Env 必须在此注入，供 Normalize/Validate 使用（CC-R-01）。
		values := configboot.WithProcessIdentity(boot.Values, configboot.ProcessIdentity{
			Service: "c-api", Channel: "c", Env: boot.Env, Addr: ":8083",
		})
		// C 端启用登录路由；prod-like 短信渠道由 ApplyChannelProcessDefaults 补齐。
		values["identity.enabled"] = configboot.JSONBool(true)
		// identity 强依赖 jwt；非生产快照可能仍是 demo，须覆盖而不能 SetIfEmpty。
		values["auth.mode"] = configboot.JSONString("jwt")
		configboot.SetStringIfEmpty(values, "auth.jwt.alg", "HS256")
		configboot.SetStringIfEmpty(values, "auth.jwt.issuer", "admin-frame")
		configboot.SetIfEmpty(values, "auth.jwt.audience", json.RawMessage(`["c"]`))
		configboot.ApplyChannelProcessDefaults(values, boot.Env, "c")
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
		// enabled=false 时注入私钥会触发 Validate 失败（密钥仍可由配置中心托管）。
		if samlPrivateKey != "" && strings.EqualFold(configclient.ValueAsString(values["identity.saml.enabled"]), "true") {
			values[secretruntime.IdentitySAMLPrivateKeyValueKey] = configboot.JSONString(samlPrivateKey)
		}
		// 缺必填键时 fail-fast：C 端无法自行修复，等 admin 向导补齐（ADR-0018）。
		if err := configboot.RequireComplete("c-api", values); err != nil {
			return nil, err
		}
		return values, nil
	})
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	secretruntime.ApplyIdentitySubjectKey(&appCfg.Identity, subjectKey)
	var (
		identityOnce sync.Once
		identityRT   *identityruntime.Runtime
		identityErr  error
	)
	buildIdentity := func(deps *platform.Deps) (*identityruntime.Runtime, error) {
		// C 端不装配租户守卫：租户状态 / 成员关系判定不适用，传空绑定。
		identityOnce.Do(func() {
			identityRT, identityErr = identityruntime.New(deps, appCfg.Identity, runtimebind.Tenant{})
		})
		return identityRT, identityErr
	}
	return platform.Run(context.Background(), platform.Options{
		Config: &appCfg.Config,
		Build:  httpserver.BuildInfo{Version: version, Commit: commit, BuildTime: buildTime},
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
		Register: func(deps *platform.Deps, mux *http.ServeMux) error {
			configboot.RegisterInstallReadyCheck(deps.Health, boot.ConfigAPIURL, boot.HTTPClient)
			built, err := buildIdentity(deps)
			if err != nil {
				return err
			}
			// 动态刷新：快照可用性 / stale 指标 + ADR-0015 白名单键热更视图。
			if refreshRT, rerr := configcenterruntime.NewRefresh(deps); rerr != nil {
				deps.Logger.Warn("configcenter refresh unavailable", "err", rerr)
			} else if refreshRT != nil {
				refreshRT.StartRefresh(deps, 0)
				// ADR-0015：入口限流跟随热更视图，`rate_limit.*` 发布后无需重启。
				refreshRT.ApplyRuntimeParams(deps)
			}
			return registerRoutes(deps, mux, built, appCfg.Filestore)
		},
	})
}
