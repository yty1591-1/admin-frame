package spec

import (
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
)

// 安装导入 / 环境校验的拒绝原因（与 OpenAPI ImportIssue.reason 对齐）。
const (
	ImportReasonUndeclared       = "undeclared"
	ImportReasonExcluded         = "excluded"
	ImportReasonForbiddenOverlay = "forbidden_overlay"
	ImportReasonSensitiveRule    = "sensitive_rule"
	ImportReasonValueInvalid     = "value_invalid"
	ImportReasonEnvConstraint    = "env_constraint"
	ImportReasonEmptyValue       = "empty_value"
)

// EnvConstraint 描述「在指定环境下取值非法」的规则。
type EnvConstraint struct {
	Key     string
	Reason  string
	Matcher func(env, value string) bool
}

// EnvConstraints 返回安装导入时按环境校验的硬约束（CFG-05 / §6.3）。
//
// 只覆盖可从扁平键值直接判定、且与平台 Validate 口径一致的规则；
// 依赖 channel / 完整结构体的规则仍由进程启动 Validate 负责。
func EnvConstraints() []EnvConstraint {
	return []EnvConstraint{
		{
			Key:    "auth.mode",
			Reason: "auth.mode=demo is forbidden when env=prod",
			Matcher: func(env, value string) bool {
				return isProdEnv(env) && strings.EqualFold(strings.TrimSpace(value), "demo")
			},
		},
		{
			Key:    "log.format",
			Reason: "log.format=text is forbidden when env=prod",
			Matcher: func(env, value string) bool {
				return isProdEnv(env) && strings.EqualFold(strings.TrimSpace(value), "text")
			},
		},
		{
			Key:    "storage.driver",
			Reason: "storage.driver=memory is forbidden when env=prod",
			Matcher: func(env, value string) bool {
				return isProdEnv(env) && strings.EqualFold(strings.TrimSpace(value), "memory")
			},
		},
		{
			Key:    "db.driver",
			Reason: "db.driver=memory is forbidden when env is prod/staging",
			Matcher: func(env, value string) bool {
				return isProdLike(env) && strings.EqualFold(strings.TrimSpace(value), "memory")
			},
		},
		{
			Key:    "notification.channels.email.driver",
			Reason: "notification.channels.email.driver=memory is forbidden when env is prod/staging",
			Matcher: func(env, value string) bool {
				return isProdLike(env) && strings.EqualFold(strings.TrimSpace(value), "memory")
			},
		},
		{
			Key:    "notification.channels.sms.driver",
			Reason: "notification.channels.sms.driver=memory is forbidden when env is prod/staging",
			Matcher: func(env, value string) bool {
				return isProdLike(env) && strings.EqualFold(strings.TrimSpace(value), "memory")
			},
		},
		{
			Key:    "notification.channels.push.driver",
			Reason: "notification.channels.push.driver=memory is forbidden when env is prod/staging",
			Matcher: func(env, value string) bool {
				return isProdLike(env) && strings.EqualFold(strings.TrimSpace(value), "memory")
			},
		},
		{
			Key:    "tracing.exporter",
			Reason: "tracing.exporter=stdout is forbidden when env=prod",
			Matcher: func(env, value string) bool {
				return isProdEnv(env) && strings.EqualFold(strings.TrimSpace(value), "stdout")
			},
		},
	}
}

// CheckEnvConstraint 若 value 在 env 下命中硬约束则返回说明，否则返回空串。
func CheckEnvConstraint(env, key, value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	for _, rule := range EnvConstraints() {
		if rule.Key != key {
			continue
		}
		if rule.Matcher(env, value) {
			return rule.Reason
		}
	}
	return ""
}

// CheckEnvConstraintsSet 在完整导入集合上做跨键环境约束（驱动 + enabled）。
func CheckEnvConstraintsSet(env string, values map[string]string) map[string]string {
	if len(values) == 0 || !isProdLike(env) {
		return nil
	}
	out := make(map[string]string)
	if strings.EqualFold(strings.TrimSpace(values["idempotency.enabled"]), "true") &&
		strings.EqualFold(strings.TrimSpace(values["idempotency.driver"]), "memory") {
		out["idempotency.driver"] = "idempotency.driver must be redis when enabled in prod/staging"
	}
	if strings.EqualFold(strings.TrimSpace(values["rate_limit.enabled"]), "true") &&
		strings.EqualFold(strings.TrimSpace(values["rate_limit.driver"]), "memory") {
		out["rate_limit.driver"] = "rate_limit.driver must be redis when enabled in prod/staging"
	}
	return out
}

// ImportExcludedKey 报告键是否永久不进配置中心播种（§3.1.1）。
func ImportExcludedKey(key string) (reason string, excluded bool) {
	if reason, ok := importExcludedExact[key]; ok {
		return reason, true
	}
	for prefix, reason := range importExcludedPrefixes {
		if strings.HasPrefix(key, prefix) {
			return reason, true
		}
	}
	return "", false
}

// ReverseYAMLPath 把文件路径映射回逻辑键（与 YAMLPath 对偶）。
func ReverseYAMLPath(path string) string {
	for key, alias := range ValueAliases() {
		if alias == path {
			return key
		}
	}
	return path
}

// ValidateImportValue 按声明与环境校验单个导入值。
//
// 敏感键走 SecretRule；普通键走 KeySpec.ValidateValue，再叠加环境硬约束。
func ValidateImportValue(env string, keySpec domain.KeySpec, value string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("%s", ImportReasonEmptyValue)
	}
	if keySpec.Sensitive {
		if keySpec.SecretRule == nil {
			return fmt.Errorf("sensitive key has no secret_rule")
		}
		return keySpec.SecretRule.MatchPlaintext(value)
	}
	raw, err := keySpec.LegacyTextJSON(value)
	if err != nil {
		return err
	}
	if err := keySpec.ValidateValue(raw); err != nil {
		return err
	}
	if reason := CheckEnvConstraint(env, keySpec.Key, value); reason != "" {
		return fmt.Errorf("%s", reason)
	}
	return nil
}

func isProdEnv(env string) bool {
	return env == domain.EnvProd
}

// importExcludedExact 与 appconfig 覆盖率门禁口径对齐的「不可导入」精确键。
var importExcludedExact = map[string]string{
	"env":     "部署身份，由进程注入",
	"service": "部署身份，由进程注入",
	"channel": "部署身份，由进程注入",
	"db.dsn":  "含数据库凭据；仅 ADMIN_FRAME_DB_DSN",
}

// importExcludedPrefixes 与 §3.1.1 永久排除前缀对齐。
var importExcludedPrefixes = map[string]string{ // #nosec G101 -- 键名前缀不是凭据值，仅用于排除播种。
	"cors.":              "随网关部署，不进配置中心",
	"storage.local.":     "随节点部署，不进配置中心",
	"storage.oss.":       "云厂商连接参数，不进配置中心",
	"storage.cos.":       "云厂商连接参数，不进配置中心",
	"storage.obs.":       "云厂商连接参数，不进配置中心",
	"storage.lifecycle.": "生命周期随桶部署",
	"storage.buckets":    "桶映射随部署",
	"secrets.":           "密钥来源配置，不进 Item 播种",
	"auth.jwt.secret":    "JWT 密钥走密钥子域",
	"auth.jwt.keys":      "JWT 密钥环走密钥子域",
}
