// Package configboot 在业务进程启动期从 config-api 拉取配置（ADR-0016）。
package configboot

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/pkg/configclient"
)

// Result 是启动拉取结果。
type Result struct {
	Values map[string]json.RawMessage
	Client *configclient.Client
	Env    string
	// InstallPending 已废弃：启动自举后不再以安装态兜底；字段保留为兼容旧调用，恒为 false。
	InstallPending bool
	HTTPClient     *http.Client
	ConfigAPIURL   string
}

// Load 拉取配置：远端成功写缓存；失败读缓存；都没有则返回错误。
//
// M4：不再查询安装态 HTTP；config-api 启动自举未完成时由拉取失败 fail-fast，
// 运维应检查配置台与部署变量。
func Load(ctx context.Context) (*Result, error) {
	base := strings.TrimSpace(os.Getenv("CONFIG_API_URL"))
	identity := strings.TrimSpace(os.Getenv("CONFIG_SERVICE_IDENTITY"))
	env := strings.TrimSpace(os.Getenv("CONFIGCENTER_ENV"))
	if env == "" {
		env = "dev"
	}
	if base == "" || identity == "" {
		return nil, fmt.Errorf("configboot: CONFIG_API_URL and CONFIG_SERVICE_IDENTITY are required")
	}
	namespaces := namespacesFromEnv()
	httpClient, err := secretruntime.LoadClientHTTPFromEnvFor(env)
	if err != nil {
		return nil, err
	}

	source, err := configclient.NewHTTPSource(configclient.HTTPSourceConfig{
		BaseURL: base, ServiceIdentity: identity, HTTPClient: httpClient,
	})
	if err != nil {
		return nil, err
	}
	notifier, err := configclient.NewLongPoller(configclient.LongPollerConfig{
		BaseURL: base, ServiceIdentity: identity, HTTPClient: httpClient,
	})
	if err != nil {
		return nil, err
	}
	cacheDir := strings.TrimSpace(os.Getenv("CONFIGCENTER_CACHE_DIR"))
	if cacheDir == "" {
		cacheDir = "var/configcenter-cache"
	}
	cache, err := configclient.NewDirCache(cacheDir)
	if err != nil {
		return nil, err
	}
	client, err := configclient.NewClient(configclient.ClientConfig{
		Source: source, Notifier: notifier, Cache: cache,
		Env: env, Namespaces: namespaces, PrimaryNamespace: spec.NamespacePlatform,
	})
	if err != nil {
		return nil, err
	}
	pullCtx, cancel := context.WithTimeout(ctx, time.Duration(len(client.Namespaces()))*5*time.Second)
	defer cancel()
	refreshErr := client.Refresh(pullCtx)
	var missing []string
	for _, namespace := range client.Namespaces() {
		if _, loaded := client.SnapshotFor(namespace); !loaded {
			missing = append(missing, namespace)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("configboot: namespaces unavailable from config-api and cache: %s: %v",
			strings.Join(missing, ", "), refreshErr)
	}
	if len(client.Values()) == 0 {
		return nil, fmt.Errorf("configboot: no config values from config-api or cache")
	}
	return &Result{
		Values: client.Values(), Client: client, Env: env,
		HTTPClient: httpClient, ConfigAPIURL: base,
	}, nil
}

// ProcessIdentity 是进程身份证；按规范不进配置中心，须由各 cmd 写死注入。
//
// Env 必须在此注入（来自 CONFIGCENTER_ENV / boot.Env），保证 LoadFromValues 的
// Normalize/Validate 看到真实环境（CC-R-01）；禁止 Load 成功后再赋值 Env。
type ProcessIdentity struct {
	Service string
	Channel string
	// Env 部署环境：local/dev/test/staging/prod；空则不覆盖（由调用方保证）。
	Env string
	// Addr 可选；非空时覆盖共享 platform 快照中的监听地址（多进程同 namespace）。
	Addr string
}

// WithProcessIdentity 把进程身份证合并进拉取结果；须在 Validate 前调用。
func WithProcessIdentity(values map[string]json.RawMessage, id ProcessIdentity) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(values)+5)
	for key, value := range values {
		out[key] = append(json.RawMessage(nil), value...)
	}
	if env := strings.TrimSpace(id.Env); env != "" {
		out["env"] = jsonString(env)
	}
	if service := strings.TrimSpace(id.Service); service != "" {
		out["service"] = jsonString(service)
	}
	if channel := strings.TrimSpace(id.Channel); channel != "" {
		out["channel"] = jsonString(channel)
		if rawEmpty(out["auth.expected_channel"]) {
			out["auth.expected_channel"] = jsonString(channel)
		}
	}
	if addr := strings.TrimSpace(id.Addr); addr != "" {
		// 监听地址属部署身份：进程声明优先于快照（附录 B）。
		out["addr"] = jsonString(addr)
		out["server.addr"] = jsonString(addr)
	}
	return out
}

// SetIfEmpty 仅在快照未提供时写入进程默认值（CC-R-15）。
func SetIfEmpty(values map[string]json.RawMessage, key string, value json.RawMessage) {
	if values == nil || strings.TrimSpace(key) == "" {
		return
	}
	if rawEmpty(values[key]) {
		values[key] = append(json.RawMessage(nil), value...)
	}
}

// SetStringIfEmpty 写入 JSON 字符串字面量形式的进程默认值。
func SetStringIfEmpty(values map[string]json.RawMessage, key, value string) {
	SetIfEmpty(values, key, jsonString(value))
}

// ApplyChannelProcessDefaults 为端别强制项补齐快照缺失值。
//
// 共享 namespace 不能播种 iam.mode=enforce（会炸掉 c/worker）；由 admin/biz
// 在此补齐。JWT 与 C 端短信登录渠道路径同理。
//
// 为什么要覆盖非 prod-like 环境（历史实现只处理 prod/staging）：
// JWT 按设计不携带 roles / permissions，权限只认 IAM 快照。而 iam.mode 为
// off 时走静态守卫、按 JWT 里的 roles 判定——那份 roles 恒为空，于是
// admin/biz 的**每个**需要权限点的接口都返回 403，只有绕开权限中间件的
// 接口（如 /admin/v1/iam/me/permissions）看着正常。本地 `make local-up`
// 起来后管理员登录即全站 403，正是这个组合。
//
// 所以 iam.mode 对 admin/biz 不是「生产才要开」的开关，而是端别固有前提：
// 非 prod-like 用 SetIfEmpty 让快照可显式覆盖（例如测试里故意测降级路径），
// prod-like 仍强制赋值。c / worker 不在此列，保持 off。
func ApplyChannelProcessDefaults(values map[string]json.RawMessage, env, channel string) {
	if values == nil {
		return
	}
	ch := strings.TrimSpace(channel)
	if !platformconfig.IsProdLikeEnv(env) {
		if ch == "admin" || ch == "biz" {
			SetStringIfEmpty(values, "iam.mode", "enforce")
		}
		return
	}
	SetStringIfEmpty(values, "auth.mode", "jwt")
	SetStringIfEmpty(values, "auth.jwt.alg", "HS256")
	SetStringIfEmpty(values, "auth.jwt.issuer", "admin-frame")
	SetIfEmpty(values, "auth.jwt.audience",
		json.RawMessage(`["admin","biz","c","worker","internal"]`))

	switch strings.TrimSpace(channel) {
	case "admin", "biz":
		// 与 identity.enabled 同理：共享快照是 KeySpec 跨端安全默认值
		// （approval=false / cache=memory），admin/biz 在 prod 必须强制覆盖，
		// 不能 SetIfEmpty（否则永远吃到快照默认值，Validate 失败）。
		values["iam.mode"] = jsonString("enforce")
		values["iam.approval.enabled"] = json.RawMessage(`true`)
		values["iam.cache.driver"] = jsonString("redis")
		// prod-like 播种 identity.mfa.admin_required=true（A 端门禁）；
		// biz 进程必须关掉，否则 Validate 拒绝 channel=biz。
		if strings.TrimSpace(channel) == "biz" {
			values["identity.mfa.admin_required"] = json.RawMessage(`false`)
		}
	case "c":
		// 共享快照默认 sms.enabled=false / driver=memory；C 端 prod 必须强制覆盖。
		values["identity.sms.enabled"] = json.RawMessage(`true`)
		values["identity.sms.driver"] = jsonString("aliyun")
		SetStringIfEmpty(values, "identity.sms.template_id", "bootstrap-placeholder")
		SetStringIfEmpty(values, "identity.sms.sign_name", "bootstrap-placeholder")
		budget := configclient.ValueAsString(values["identity.sms.daily_budget"])
		if strings.TrimSpace(budget) == "" || strings.TrimSpace(budget) == "0" {
			values["identity.sms.daily_budget"] = json.RawMessage(`1000`)
		}
		values["identity.mfa.admin_required"] = json.RawMessage(`false`)
	case "worker":
		values["identity.mfa.admin_required"] = json.RawMessage(`false`)
	}
}

// JSONString 将 Go 字符串编码为 JSON 字符串字面量，供进程补齐 Values 使用。
func JSONString(value string) json.RawMessage {
	return jsonString(value)
}

// JSONBool 将布尔值编码为 JSON true/false。
func JSONBool(value bool) json.RawMessage {
	if value {
		return json.RawMessage(`true`)
	}
	return json.RawMessage(`false`)
}

func jsonString(value string) json.RawMessage {
	b, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

func rawEmpty(raw json.RawMessage) bool {
	return strings.TrimSpace(configclient.ValueAsString(raw)) == ""
}

func namespacesFromEnv() []string {
	raw := strings.TrimSpace(os.Getenv("CONFIGCENTER_NAMESPACES"))
	if raw == "" || raw == "all" || raw == "*" {
		registry, err := spec.Platform()
		if err != nil {
			return []string{spec.NamespacePlatform}
		}
		return registry.Namespaces()
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		ns := strings.TrimSpace(part)
		if ns == "" {
			continue
		}
		if _, ok := seen[ns]; ok {
			continue
		}
		seen[ns] = struct{}{}
		out = append(out, ns)
	}
	if len(out) == 0 {
		return []string{spec.NamespacePlatform}
	}
	return out
}
