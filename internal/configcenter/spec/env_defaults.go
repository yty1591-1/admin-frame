package spec

import "github.com/admin-frame/admin-frame/internal/configcenter/domain"

// 默认值来源（与 OpenAPI SchemaDefault.source / 前端徽标对齐）。
const (
	DefaultSourceNone = "none"
	DefaultSourceCode = "code_default"
	DefaultSourceProd = "prod_default"
	DefaultSourceDev  = "dev_default"
)

// ResolveDefault 按精确环境、环境组、兼容 overlay、通用默认值顺序解析。
func ResolveDefault(env string, keySpec domain.KeySpec) (value, source string) {
	if !isKnownEnvironment(env) || keySpec.Sensitive {
		return "", DefaultSourceNone
	}
	if value, ok := keySpec.EnvDefaults[env]; ok {
		return value, environmentSource(env)
	}
	group := environmentGroup(env)
	if value, ok := keySpec.EnvDefaults[group]; ok {
		return value, environmentSource(env)
	}
	if keySpec.NoDefaultReason != "" {
		return "", DefaultSourceNone
	}
	if value, source := envOverlay(env, keySpec.Key); source != "" {
		return value, source
	}
	if keySpec.Default != "" {
		return keySpec.Default, DefaultSourceCode
	}
	return "", DefaultSourceNone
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
func EnvDefaults(env string) map[string]string {
	defaults := make(map[string]string)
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

func envOverlay(env, key string) (value, source string) {
	defaults := prodLikeDefaults
	source = DefaultSourceProd
	if isNonProd(env) {
		defaults = nonProdDefaults
		source = DefaultSourceDev
	}
	value, ok := defaults[key]
	if !ok {
		return "", ""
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

// prodLikeDefaults contains defaults not yet moved into module declarations.
// Most platform keys now live on platform FieldSpecs.EnvDefaults.
// auth.jwt.issuer/audience stay here because Required cannot combine with EnvDefaults.
var prodLikeDefaults = map[string]string{
	"auth.jwt.issuer":                    "admin-frame",
	"auth.jwt.audience":                  `["admin","biz","c","worker","internal"]`,
	"identity.mfa.admin_required":        "true",
	"notification.channels.email.driver": "disabled",
	"notification.channels.sms.driver":   "disabled",
	"notification.channels.push.driver":  "disabled",
}

// nonProdDefaults contains defaults not yet moved into module declarations.
var nonProdDefaults = map[string]string{
	"auth.jwt.issuer":                    "admin-frame",
	"auth.jwt.audience":                  `["admin","biz","c","worker","internal"]`,
	"identity.mfa.admin_required":        "false",
	"notification.channels.email.driver": "memory",
	"notification.channels.sms.driver":   "memory",
	"notification.channels.push.driver":  "memory",
}

var emptyRecommendReasons = map[string]string{
	"iam.mode":                                   "端别互斥；admin/biz 进程补齐 enforce，c/worker 保持 off",
	"filestore.bucket":                           "激活时为空表示用 default 桶，无需每环境填具体桶名",
	"identity.sms.template_id":                   "厂商模板，启用短信后由运维填写",
	"identity.sms.sign_name":                     "短信签名，启用短信后由运维填写",
	"identity.sms.locale":                        "可选语言提示",
	"identity.sms.default_region":                "可空表示只接受 E.164",
	"identity.sms.quota_timezone":                "可空表示 UTC",
	"identity.scim.provider":                     "启用 SCIM 后由运维填写",
	"notification.channels.email.from":           "email.driver=smtp 时必填",
	"notification.channels.email.from_name":      "可选显示名",
	"notification.channels.email.smtp.host":      "email.driver=smtp 时必填",
	"notification.channels.email.smtp.username":  "按 SMTP 认证需要填写",
	"notification.channels.email.smtp.helo_name": "可选 EHLO 名称",
	"notification.channels.sms.template_id":      "启用短信渠道后由运维填写",
	"notification.channels.sms.sign_name":        "启用短信渠道后由运维填写",
	"notification.channels.push.platform":        "可空时按驱动推导",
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
