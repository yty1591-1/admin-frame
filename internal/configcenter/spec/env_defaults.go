package spec

import (
	"encoding/json"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
)

// 默认值来源（与 OpenAPI SchemaDefault.source / 前端徽标对齐）。
const (
	DefaultSourceNone = "none"
	DefaultSourceCode = "code_default"
	DefaultSourceProd = "prod_default"
	DefaultSourceDev  = "dev_default"
)

// ResolveDefault 按精确环境、环境组、兼容 overlay、通用默认值顺序解析。
func ResolveDefault(env string, keySpec domain.KeySpec) (value json.RawMessage, source string) {
	if !isKnownEnvironment(env) || keySpec.Sensitive {
		return nil, DefaultSourceNone
	}
	if value, ok := keySpec.EnvDefaults[env]; ok {
		return value, environmentSource(env)
	}
	group := environmentGroup(env)
	if value, ok := keySpec.EnvDefaults[group]; ok {
		return value, environmentSource(env)
	}
	if keySpec.NoDefaultReason != "" {
		return nil, DefaultSourceNone
	}
	if overlay, overlaySource := envOverlay(env, keySpec.Key); overlaySource != "" {
		return append(json.RawMessage(nil), overlay...), overlaySource
	}
	if len(keySpec.Default) > 0 {
		return keySpec.Default, DefaultSourceCode
	}
	return nil, DefaultSourceNone
}

func environmentSource(env string) string {
	if isProdLike(env) {
		return DefaultSourceProd
	}
	return DefaultSourceDev
}

func environmentGroup(env string) string {
	if isProdLike(env) {
		return "prod-like"
	}
	if isNonProd(env) {
		return "non-prod"
	}
	return ""
}

// EnvDefaults returns the resolved defaults for all registered keys in an environment.
func EnvDefaults(env string) map[string]json.RawMessage {
	defaults := make(map[string]json.RawMessage)
	if !isKnownEnvironment(env) {
		return defaults
	}
	registry, err := Platform()
	if err != nil {
		return defaults
	}
	for _, namespace := range registry.Namespaces() {
		for _, keySpec := range registry.List(namespace) {
			if value, source := ResolveDefault(env, keySpec); source != DefaultSourceNone {
				defaults[keySpec.Key] = value
			}
		}
	}
	return defaults
}

// EmptyRecommendReasons lists keys intentionally lacking a recommended default.
func EmptyRecommendReasons() map[string]string {
	return copyStringMap(emptyRecommendReasons)
}

func envOverlay(env, key string) (value json.RawMessage, source string) {
	defaults := prodLikeDefaults
	source = DefaultSourceProd
	if isNonProd(env) {
		defaults = nonProdDefaults
		source = DefaultSourceDev
	}
	value, ok := defaults[key]
	if !ok {
		return nil, ""
	}
	return value, source
}

func isKnownEnvironment(env string) bool { return isProdLike(env) || isNonProd(env) }
func isProdLike(env string) bool         { return env == domain.EnvProd || env == domain.EnvStaging }

func isNonProd(env string) bool {
	switch env {
	case domain.EnvLocal, domain.EnvDev, domain.EnvTest:
		return true
	default:
		return false
	}
}

func copyStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}

// prodLikeDefaults 是尚未迁入模块声明的残留中心 overlay（M4 收敛后仅两项）。
// auth.jwt.issuer/audience 暂留：Required 尚不能与 EnvDefaults 组合。
// 取值为原生 JSON（array/string 字面量），不再经 LegacyTextJSON 转义。
var prodLikeDefaults = map[string]json.RawMessage{
	"auth.jwt.issuer":   json.RawMessage(`"admin-frame"`),
	"auth.jwt.audience": json.RawMessage(`["admin","biz","c","worker","internal"]`),
}

// nonProdDefaults 与 prodLikeDefaults 同源残留；解除 Required∩EnvDefaults 后删除。
var nonProdDefaults = map[string]json.RawMessage{
	"auth.jwt.issuer":   json.RawMessage(`"admin-frame"`),
	"auth.jwt.audience": json.RawMessage(`["admin","biz","c","worker","internal"]`),
}

// emptyRecommendReasons is the residual allowlist for keys that still lack
// NoDefaultReason on their module FieldSpecs. Prefer declaring NoDefaultReason.
var emptyRecommendReasons = map[string]string{
	// 非生产有 envDefaults；prod-like 故意留空，由运维填写真实地址。
	"redis.addr": "prod-like 无统一推荐；非生产由 FieldSpec envDefaults 播种",
}

// overlayForbiddenKeys lists process-specific values forbidden in shared snapshots.
var overlayForbiddenKeys = map[string]string{
	"iam.mode": "端别互斥（admin/biz=enforce）", "identity.enabled": "端别互斥",
	"iam.approval.enabled": "仅 admin/biz prod 进程强制", "iam.cache.driver": "仅 admin/biz prod 进程强制 redis",
	"identity.sms.enabled": "仅 c 端进程强制", "identity.sms.driver": "仅 c 端进程强制 aliyun",
	"identity.sms.template_id": "c 端占位由进程 SetIfEmpty", "identity.sms.sign_name": "c 端占位由进程 SetIfEmpty",
	"identity.sms.daily_budget": "c 端进程补齐", "auth.expected_channel": "跟随部署 channel",
}

// OverlayForbiddenReason reports why a key must not enter shared environment overlays.
func OverlayForbiddenReason(key string) (string, bool) {
	reason, forbidden := overlayForbiddenKeys[key]
	return reason, forbidden
}
