package configcenterruntime

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/pkg/configclient"
)

// 进程内 Peek 用的密钥逻辑名（与 secretruntime / KeySpec 一致，禁止 HTTP 自调用）。
const (
	consoleJWTSecretName          = "auth.jwt.private_key" //nolint:gosec // G101: 密钥名
	consoleIdentityHashKeyName    = "identity.hash_key"
	consoleIdentitySubjectKeyName = "identity.subject.key"
	consoleIdentityMFASecretName  = "identity.mfa.secret_key" //nolint:gosec // G101: 密钥名
)

// ConsoleBootstrap 是配置台控制台面从本地库读到的密钥与 Redis 连接参数。
//
// 不经 secretclient / CONFIG_API_URL 自调用；启动自举未 ready 时 Ready=false 且字段可空，
// 调用方保持占位 JWT / 跳过登录装配。ready 后缺必填项由 ValidateConsoleBootstrap 失败关闭。
type ConsoleBootstrap struct {
	Status domain.InstallStatus
	Ready  bool

	RedisAddr     string
	RedisUsername string
	RedisPassword string
	RedisDB       int

	JWTSecret            string
	IdentityHashKey      string
	IdentitySubjectKey   string
	IdentityMFASecretKey string
}

// LoadConsoleBootstrap 从本地生效快照与密钥子域装配控制台面依赖（清单第 12 项）。
//
// 时序：须在 NewConfigAPI 之后调用（依赖 Snapshots / Secrets / InstallService）。
// 自举未 ready：返回 Ready=false，不报错（内部面仍可用）。
// 已 ready：读 platform 快照的 redis.*，并用 PeekActivePlaintext 解 JWT / 身份密钥。
func LoadConsoleBootstrap(ctx context.Context, env string, rt *Runtime) (*ConsoleBootstrap, error) {
	if rt == nil || rt.InstallService == nil {
		return nil, fmt.Errorf("console bootstrap requires configcenter runtime with install service")
	}
	env = strings.TrimSpace(env)
	if env == "" {
		return nil, fmt.Errorf("console bootstrap requires env")
	}
	state, err := rt.InstallService.Status(ctx, env)
	if err != nil {
		return nil, fmt.Errorf("console bootstrap install status: %w", err)
	}
	out := &ConsoleBootstrap{Status: state.Status, Ready: state.Status == domain.InstallReady}
	if !out.Ready {
		return out, nil
	}
	if rt.Snapshots == nil {
		return nil, fmt.Errorf("console bootstrap requires snapshot service when install is ready")
	}
	if rt.Secrets == nil {
		return nil, fmt.Errorf("console bootstrap requires secret service when install is ready")
	}

	snap, err := rt.Snapshots.Load(ctx, env, spec.NamespacePlatform)
	if err != nil {
		return nil, fmt.Errorf("console bootstrap platform snapshot: %w", err)
	}
	out.RedisAddr = strings.TrimSpace(configclient.ValueAsString(snap.Values["redis.addr"]))
	out.RedisUsername = strings.TrimSpace(configclient.ValueAsString(snap.Values["redis.username"]))
	out.RedisDB = parseRedisDB(configclient.ValueAsString(snap.Values["redis.db"]))

	if out.JWTSecret, err = peekRequired(ctx, rt, env, spec.NamespacePlatform, consoleJWTSecretName); err != nil {
		return nil, err
	}
	if out.IdentityHashKey, err = peekRequired(ctx, rt, env, spec.NamespaceIdentity, consoleIdentityHashKeyName); err != nil {
		return nil, err
	}
	if out.IdentitySubjectKey, err = peekRequired(ctx, rt, env, spec.NamespaceIdentity, consoleIdentitySubjectKeyName); err != nil {
		return nil, err
	}
	// MFA 密钥在 prod-like 控制台（channel=admin）必填；非 prod 缺失时允许空。
	mfa, mfaErr := rt.Secrets.PeekActivePlaintext(ctx, env, spec.NamespaceIdentity, consoleIdentityMFASecretName)
	if mfaErr == nil {
		out.IdentityMFASecretKey = strings.TrimSpace(mfa)
	}
	pw, pwErr := rt.Secrets.PeekActivePlaintext(ctx, env, spec.NamespacePlatform, secretruntime.RedisPasswordSecretName)
	if pwErr == nil {
		out.RedisPassword = strings.TrimSpace(pw)
	}

	if err := ValidateConsoleBootstrap(env, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ValidateConsoleBootstrap 校验 ready 态自举结果；未 ready 直接通过。
//
// prod-like：redis.addr、JWT、hash_key、subject.key、mfa.secret_key 均必填。
// 其它环境：JWT / hash_key / subject.key 必填（与 admin-api 解密同一主体），redis 可选。
func ValidateConsoleBootstrap(env string, boot *ConsoleBootstrap) error {
	if boot == nil || !boot.Ready {
		return nil
	}
	missing := make([]string, 0, 5)
	if strings.TrimSpace(boot.JWTSecret) == "" {
		missing = append(missing, "platform/"+consoleJWTSecretName)
	}
	if strings.TrimSpace(boot.IdentityHashKey) == "" {
		missing = append(missing, "identity/"+consoleIdentityHashKeyName)
	}
	if strings.TrimSpace(boot.IdentitySubjectKey) == "" {
		missing = append(missing, "identity/"+consoleIdentitySubjectKeyName)
	}
	if platformconfig.IsProdLikeEnv(env) {
		if strings.TrimSpace(boot.RedisAddr) == "" {
			missing = append(missing, "platform/redis.addr")
		}
		if strings.TrimSpace(boot.IdentityMFASecretKey) == "" {
			missing = append(missing, "identity/"+consoleIdentityMFASecretName)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("console bootstrap incomplete after install ready: missing %s",
			strings.Join(missing, ", "))
	}
	return nil
}

// ApplyConsoleRedis 按自举结果打开 Redis 并挂到 deps（含健康检查）。
//
// 未 ready 或 addr 为空：保持 deps.Redis 原样（通常为 nil）。
// 已有客户端时先 Close 再替换，避免泄漏。
func ApplyConsoleRedis(ctx context.Context, deps *platform.Deps, boot *ConsoleBootstrap) error {
	if deps == nil || deps.Config == nil {
		return fmt.Errorf("console redis apply requires platform deps")
	}
	if boot == nil || !boot.Ready || strings.TrimSpace(boot.RedisAddr) == "" {
		return nil
	}
	cfg := deps.Config.Redis
	cfg.Addr = boot.RedisAddr
	cfg.Username = boot.RedisUsername
	cfg.Password = boot.RedisPassword
	cfg.DB = boot.RedisDB
	client, err := platform.OpenRedis(ctx, cfg)
	if err != nil {
		return fmt.Errorf("console redis: %w", err)
	}
	if deps.Redis != nil {
		_ = deps.Redis.Close()
	}
	deps.Redis = client
	deps.Config.Redis = cfg
	if deps.Health != nil && client != nil {
		deps.Health.Register("redis", client.Checker())
	}
	if deps.Logger != nil {
		deps.Logger.Info("config console redis applied from local snapshot",
			"addr", cfg.Addr, "db", cfg.DB)
	}
	return nil
}

func peekRequired(ctx context.Context, rt *Runtime, env, namespace, name string) (string, error) {
	plain, err := rt.Secrets.PeekActivePlaintext(ctx, env, namespace, name)
	if err != nil {
		return "", fmt.Errorf("console bootstrap peek %s/%s: %w", namespace, name, err)
	}
	plain = strings.TrimSpace(plain)
	if plain == "" {
		return "", fmt.Errorf("console bootstrap peek %s/%s: empty plaintext", namespace, name)
	}
	return plain, nil
}

func parseRedisDB(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0
	}
	return n
}
