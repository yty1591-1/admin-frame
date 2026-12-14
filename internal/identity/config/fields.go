package config

import (
	"encoding/json"
	"strconv"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "identity"
	configOwner     = "team-identity"
)

// FieldSpecs returns identity-owned configuration declarations for the config center.
//
// Exclusions stay as before: multi-version key rings, deploy identity/endpoints,
// derived values, and dynamic OAuth client_secret provider keys.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		sensitiveField("identity.hash_key",
			"PII / 短信码摘要主密钥（32 字节；M2 密钥子域；首次按 secret_rule 生成）",
			configspec.LocalRandomRule(32, 32, "hex")),
		sensitiveField("identity.mfa.secret_key",
			"MFA 主密钥（32 字节；M2 密钥子域；首次按 secret_rule 生成）",
			configspec.LocalRandomRule(32, 32, "hex")),
		sensitiveField("identity.saml.private_key",
			"SAML SP 私钥 PEM（密钥子域；本地可生成）",
			configspec.LocalPEMRule("rsa-pem")),
		sensitiveField("identity.subject.key",
			"主体加密当前 active 密钥（32 字节 hex；多版本环仍排除 subject.keys）",
			configspec.LocalRandomRule(32, 32, "hex")),
		sensitiveField("identity.sms.aliyun.access_key_id",
			"C 端短信阿里云 AccessKeyId（密钥子域；由运维提供真值）",
			configspec.ExternalPlaintextRule(1)),
		sensitiveField("identity.sms.aliyun.access_key_secret",
			"C 端短信阿里云 AccessKeySecret（密钥子域；由运维提供真值）",
			configspec.ExternalPlaintextRule(1)),

		boolField("identity.enabled", false, "是否启用登录、刷新、登出与撤销检查"),
		durationField("identity.access_ttl", "15m", "访问令牌有效期"),
		durationField("identity.refresh_ttl", "168h", "刷新令牌有效期"),
		durationField("identity.session.idle_timeout", "72h", "会话空闲上限"),
		durationField("identity.session.absolute_ttl", "720h", "设备会话绝对生命上限"),
		intField("identity.session.max_per_account", 10, "单账号最大活跃会话数", int64Ptr(1), nil),
		durationField("identity.session.refresh_grace", "10s", "并发刷新宽限窗口"),
		intField("identity.retention.session_days", 30, "会话与设备保留天数", int64Ptr(1), nil),
		intField("identity.retention.login_attempt_days", 180, "登录尝试记录保留天数", int64Ptr(1), nil),
		intField("identity.retention.archive_days", 365, "归档表保留天数；负数关闭归档", nil, nil),
		durationField("identity.retention.cleanup_interval", "1h", "身份域清理任务执行间隔"),
		stringField("identity.revocation.driver", "redis", "撤销存储驱动",
			enumValues("redis")),
		stringField("identity.revocation.failure_mode", "fail_closed", "撤销存储故障策略",
			enumValues("fail_closed", "fail_open")),
		durationField("identity.revocation.local_cache_ttl", "1s", "撤销 L1 快照 TTL"),
		intField("identity.revocation.local_cache_capacity", 4096, "撤销 L1 单类别条目上限", int64Ptr(1), nil),
		durationField("identity.revocation.token_grace", "30s", "jti 本地宽限窗口"),
		intField("identity.lockout.max_failures", 5, "登录失败锁定阈值", int64Ptr(1), nil),
		durationField("identity.lockout.window", "15m", "登录失败计数窗口"),
		durationField("identity.lockout.duration", "15m", "账号锁定时长"),
		rateField("identity.login_rate_limit.rps", "1", "登录账号级令牌桶每秒补充"),
		intField("identity.login_rate_limit.burst", 5, "登录账号级令牌桶容量", int64Ptr(1), nil),
		rateField("identity.login_rate_limit.ip_rps", "20", "登录 IP 级令牌桶每秒补充"),
		intField("identity.login_rate_limit.ip_burst", 40, "登录 IP 级令牌桶容量", int64Ptr(1), nil),
		stringField("identity.login_rate_limit.failure_mode", "fail_closed", "登录限流 Redis 故障策略",
			enumValues("fail_closed", "fail_open")),
		rateField("identity.refresh_rate_limit.rps", "10", "refresh / logout 账号级令牌桶每秒补充"),
		intField("identity.refresh_rate_limit.burst", 20, "refresh / logout 账号级令牌桶容量", int64Ptr(1), nil),
		rateField("identity.refresh_rate_limit.ip_rps", "0", "refresh / logout IP 级令牌桶每秒补充；0 表示运行期默认"),
		stringField("identity.refresh_rate_limit.failure_mode", "fail_closed",
			"refresh / logout 限流 Redis 故障策略", enumValues("fail_closed", "fail_open")),
		durationField("identity.password.wait_timeout", "2s", "密码哈希并发槽位等待上限"),
		intField("identity.password.history_count", 5, "密码历史保留条数", int64Ptr(0), nil),
		durationField("identity.password.history_window", "8760h", "密码复用限制窗口"),
		boolField("identity.mfa.admin_required", false, "A 端密码登录是否强制 MFA",
			envDefaults(map[string]string{"non-prod": "false", "prod-like": "true"})),
		boolField("identity.mfa.biz_required", false, "B 端是否强制绑定 MFA"),
		stringField("identity.mfa.issuer", "AdminFrame", "otpauth URI 的 issuer"),
		boolField("identity.sms.enabled", false, "是否启用短信验证码发送端点"),
		stringField("identity.sms.driver", "memory", "短信驱动",
			enumValues("memory", "aliyun")),
		stringField("identity.sms.template_id", "", "短信厂商模板编码",
			noDefault("厂商模板，启用短信后由运维填写")),
		stringField("identity.sms.sign_name", "", "短信签名",
			noDefault("短信签名，启用短信后由运维填写")),
		stringField("identity.sms.locale", "", "短信语言 / 地区提示",
			noDefault("可选语言提示")),
		stringField("identity.sms.default_region", "", "默认地区；空表示只接受 E.164",
			noDefault("可空表示只接受 E.164")),
		stringField("identity.sms.quota_timezone", "", "短信日配额时区；空表示 UTC",
			noDefault("可空表示 UTC")),
		durationField("identity.sms.code_ttl", "5m", "短信验证码有效期"),
		intField("identity.sms.max_attempts", 5, "单个验证码最大错误次数", int64Ptr(1), nil),
		durationField("identity.sms.resend_interval", "1m", "同手机号最小重发间隔"),
		intField("identity.sms.daily_per_phone", 10, "同手机号每日发送上限", int64Ptr(1), nil),
		intField("identity.sms.hourly_per_ip", 30, "同 IP 每小时发送上限", int64Ptr(1), nil),
		intField("identity.sms.daily_budget", 0, "短信全局日预算；0 表示不限制", int64Ptr(0), nil),
		intField("identity.sms.breaker_failures", 5, "短信供应商熔断失败阈值", int64Ptr(1), nil),
		durationField("identity.sms.breaker_timeout", "60s", "短信供应商熔断持续时长"),
		boolField("identity.oauth.auto_provision", false, "OAuth 未映射身份是否自动建号"),
		rateField("identity.oauth.rate_limit.rps", "1", "OAuth 账号级令牌桶每秒补充"),
		intField("identity.oauth.rate_limit.burst", 5, "OAuth 账号级令牌桶容量", int64Ptr(1), nil),
		rateField("identity.oauth.rate_limit.ip_rps", "0", "OAuth IP 级令牌桶每秒补充；0 表示运行期默认"),
		stringField("identity.oauth.rate_limit.failure_mode", "fail_closed",
			"OAuth 限流 Redis 故障策略", enumValues("fail_closed", "fail_open")),
		durationField("identity.oauth.timeout", "5s", "单次 IdP 调用超时"),
		intField("identity.oauth.breaker_failures", 5, "OAuth IdP 熔断失败阈值", int64Ptr(1), nil),
		durationField("identity.oauth.breaker_timeout", "60s", "OAuth IdP 熔断持续时长"),
		boolField("identity.saml.enabled", false, "是否启用 SAML 登录"),
		boolField("identity.saml.auto_provision", false, "SAML 未映射主体是否自动建号"),
		durationField("identity.saml.timeout", "5s", "SAML IdP 元数据拉取超时"),
		durationField("identity.saml.metadata_ttl", "15m", "SAML IdP 元数据缓存时长"),
		durationField("identity.saml.metadata_min_refresh", "1m", "SAML 元数据强刷最小间隔"),
		durationField("identity.saml.clock_skew", "2m", "SAML 断言时钟偏差容忍"),
		durationField("identity.saml.assertion_ttl", "5m", "SAML 断言最大生命周期"),
		durationField("identity.saml.request_ttl", "10m", "SAML AuthnRequest / state 有效期"),
		durationField("identity.saml.ticket_ttl", "1m", "SAML 一次性兑换票据有效期"),
		rateField("identity.saml.rate_limit.rps", "1", "SAML 账号级令牌桶每秒补充"),
		intField("identity.saml.rate_limit.burst", 5, "SAML 账号级令牌桶容量", int64Ptr(1), nil),
		rateField("identity.saml.rate_limit.ip_rps", "0", "SAML IP 级令牌桶每秒补充；0 表示运行期默认"),
		stringField("identity.saml.rate_limit.failure_mode", "fail_closed",
			"SAML 限流 Redis 故障策略", enumValues("fail_closed", "fail_open")),
		boolField("identity.m2m.enabled", false, "是否启用 client_credentials 令牌端点"),
		arrayField("identity.m2m.allowed_scopes", `[]`, configspec.ValueTypeString, true,
			"M2M 可授予的权限码白名单"),
		durationField("identity.m2m.token_ttl", "15m", "机器令牌有效期"),
		durationField("identity.m2m.rotate_grace", "24h", "旧 secret 退役宽限"),
		durationField("identity.m2m.max_secret_age", "2160h", "secret 最长生命周期"),
		rateField("identity.m2m.rate_limit.rps", "5", "M2M 签发端点令牌桶每秒补充"),
		intField("identity.m2m.rate_limit.burst", 10, "M2M 签发端点令牌桶容量", int64Ptr(1), nil),
		rateField("identity.m2m.rate_limit.ip_rps", "0", "M2M IP 级令牌桶每秒补充；0 表示运行期默认"),
		stringField("identity.m2m.rate_limit.failure_mode", "fail_closed",
			"M2M 限流 Redis 故障策略", enumValues("fail_closed", "fail_open")),
		boolField("identity.scim.enabled", false, "是否启用 SCIM 2.0 服务端"),
		stringField("identity.scim.provider", "", "SCIM 目录提供方标识（如 okta）",
			noDefault("启用 SCIM 后由运维填写"),
			pattern(`^[a-z][a-z0-9_-]{1,31}$`)),
		mapField("identity.scim.group_role_map", `{}`, configspec.ValueTypeString,
			"SCIM 组显示名到 A 端角色 code 的映射"),
		intField("identity.scim.page_size", 50, "SCIM 列表默认每页条数", int64Ptr(1), nil),
		intField("identity.scim.max_payload", 1048576, "SCIM 单请求体上限（字节）", int64Ptr(1024), nil),
		durationField("identity.scim.request_timeout", "10s", "SCIM 单请求处理超时"),
		durationField("identity.scim.token_grace", "168h", "旧 SCIM 令牌退役宽限"),
		rateField("identity.scim.rate_limit.rps", "10", "SCIM 端点令牌桶每秒补充"),
		intField("identity.scim.rate_limit.burst", 20, "SCIM 端点令牌桶容量", int64Ptr(1), nil),
		rateField("identity.scim.rate_limit.ip_rps", "0", "SCIM IP 级令牌桶每秒补充；0 表示运行期默认"),
		stringField("identity.scim.rate_limit.failure_mode", "fail_closed",
			"SCIM 限流 Redis 故障策略", enumValues("fail_closed", "fail_open")),
		durationField("identity.consumer.delete_reauth_window", "10m", "自助注销再认证窗口"),
	}
}

type fieldOption func(*configspec.Field)

func enumValues(values ...string) fieldOption {
	return func(field *configspec.Field) { field.Enum = values }
}

func envDefaults(defaults map[string]string) fieldOption {
	return func(field *configspec.Field) {
		out := make(map[string]json.RawMessage, len(defaults))
		for key, value := range defaults {
			out[key] = configspec.TextDefault(field.ValueType, value)
		}
		field.EnvDefaults = out
	}
}

func noDefault(reason string) fieldOption {
	return func(field *configspec.Field) {
		field.Default = nil
		field.NoDefaultReason = reason
	}
}

func pattern(value string) fieldOption {
	return func(field *configspec.Field) { field.Pattern = value }
}

func applyOptions(field configspec.Field, opts []fieldOption) configspec.Field {
	for _, opt := range opts {
		opt(&field)
	}
	return field
}

func stringField(key, defaultValue, description string, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner,
	}, opts)
}

func rateField(key, defaultValue, description string) configspec.Field {
	parsed, err := strconv.ParseFloat(defaultValue, 64)
	if err != nil {
		parsed = 0
	}
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeNumber,
		Default: configspec.NumberDefault(parsed), Description: description, Owner: configOwner,
		MinNumber: float64Ptr(0),
	}
}

func durationField(key, defaultValue, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeDuration,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner,
	}
}

func intField(key string, defaultValue int64, description string, minValue, maxValue *int64) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeInt,
		Default: configspec.IntDefault(defaultValue), Description: description, Owner: configOwner,
		MinInt: minValue, MaxInt: maxValue,
	}
}

func boolField(key string, defaultValue bool, description string, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeBool,
		Default: configspec.BoolDefault(defaultValue), Description: description, Owner: configOwner,
	}, opts)
}

func arrayField(key, defaultValue string, elementType configspec.ValueType, uniqueItems bool, description string) configspec.Field {
	var def json.RawMessage
	if defaultValue != "" {
		def = json.RawMessage(defaultValue)
	}
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeArray,
		ElementType: elementType, UniqueItems: uniqueItems,
		Default: def, Description: description, Owner: configOwner,
	}
}

func mapField(key, defaultValue string, mapValueType configspec.ValueType, description string) configspec.Field {
	var def json.RawMessage
	if defaultValue != "" {
		def = json.RawMessage(defaultValue)
	}
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeMap,
		MapValueType: mapValueType,
		Default:      def, Description: description, Owner: configOwner,
	}
}

func sensitiveField(key, description string, rule *configspec.SecretRule) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Description: description, Owner: configOwner, Sensitive: true, SecretRule: rule,
	}
}

func int64Ptr(value int64) *int64 { return &value }

func float64Ptr(value float64) *float64 { return &value }
