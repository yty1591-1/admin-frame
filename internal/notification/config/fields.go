package config

import (
	"strconv"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "notification"
	configOwner     = "team-notification"
)

// FieldSpecs returns notification-owned configuration declarations for the config center.
//
// Channel drivers carry env overlays (prod-like disabled / non-prod memory).
// Secrets stay Sensitive with SecretRule; SMTP connection params remain ordinary keys.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		sensitiveField("notification.blacklist_salt",
			"通知黑名单 HMAC 盐（≥32 字节；密钥子域；首次自动生成）",
			&configspec.SecretRule{MinLen: 32, Encoding: "raw", AutoGenerate: true}),
		sensitiveField("notification.callback_secret",
			"通知供应商回调验签密钥（≥32 字节；密钥子域；首次自动生成）",
			&configspec.SecretRule{MinLen: 32, Encoding: "raw", AutoGenerate: true}),
		sensitiveField("notification.smtp.password",
			"SMTP 密码（密钥子域；email.driver=smtp 时必填；安装向导可覆盖）",
			&configspec.SecretRule{MinLen: 1, Encoding: "raw", AutoGenerate: false}),
		sensitiveField("notification.sms.aliyun.access_key_id",
			"阿里云短信 AccessKeyId（密钥子域；prod-like 播种可占位生成，须轮换真值）",
			&configspec.SecretRule{MinLen: 1, Encoding: "raw", AutoGenerate: false}),
		sensitiveField("notification.sms.aliyun.access_key_secret",
			"阿里云短信 AccessKeySecret（密钥子域；prod-like 播种可占位生成，须轮换真值）",
			&configspec.SecretRule{MinLen: 1, Encoding: "raw", AutoGenerate: false}),
		sensitiveField("notification.push.apns.private_key",
			"APNs 私钥 PEM（密钥子域；prod-like 播种可占位生成，须轮换真值）",
			&configspec.SecretRule{MinLen: 32, Encoding: "raw", AutoGenerate: false, Algorithm: "ec-p256-pem"}),
		sensitiveField("notification.push.fcm.credentials_json",
			"FCM 服务账号 JSON（密钥子域；prod-like 播种可占位生成，须轮换真值）",
			&configspec.SecretRule{MinLen: 32, Encoding: "raw", AutoGenerate: false, Algorithm: "fcm-sa-json"}),

		stringField("notification.channels.email.driver", "memory", "邮件渠道驱动",
			enumValues("memory", "smtp", "disabled"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "disabled"})),
		stringField("notification.channels.email.from", "", "默认发件地址",
			noDefault("email.driver=smtp 时必填")),
		stringField("notification.channels.email.from_name", "", "发件人显示名",
			noDefault("可选显示名")),
		stringField("notification.channels.email.smtp.host", "",
			"SMTP 主机；email.driver=smtp 时必填",
			noDefault("email.driver=smtp 时必填")),
		intField("notification.channels.email.smtp.port", 587, "SMTP 端口", int64Ptr(1), nil),
		stringField("notification.channels.email.smtp.encryption", "starttls", "SMTP 加密",
			enumValues("starttls", "tls", "none")),
		stringField("notification.channels.email.smtp.auth", "plain", "SMTP 认证方式",
			enumValues("plain", "login", "none")),
		stringField("notification.channels.email.smtp.username", "", "SMTP 认证用户名",
			noDefault("按 SMTP 认证需要填写")),
		stringField("notification.channels.email.smtp.helo_name", "", "SMTP EHLO 名称",
			noDefault("可选 EHLO 名称")),
		stringField("notification.channels.email.smtp.tls_min_version", "1.2", "SMTP TLS 最低版本",
			enumValues("1.2", "1.3")),
		boolField("notification.channels.email.smtp.allow_insecure", false,
			"允许明文 SMTP 或无认证；生产禁止"),

		stringField("notification.channels.sms.driver", "memory", "短信渠道驱动",
			enumValues("memory", "aliyun", "disabled"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "disabled"})),
		stringField("notification.channels.sms.template_id", "", "短信通知模板编码",
			noDefault("启用短信渠道后由运维填写")),
		stringField("notification.channels.sms.sign_name", "", "短信默认签名",
			noDefault("启用短信渠道后由运维填写")),

		stringField("notification.channels.push.driver", "memory", "移动推送驱动",
			enumValues("memory", "apns", "fcm", "disabled"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "disabled"})),
		stringField("notification.channels.push.platform", "", "推送平台；空时按驱动推导",
			noDefault("可空时按驱动推导")),
	}
}

type fieldOption func(*configspec.Field)

func enumValues(values ...string) fieldOption {
	return func(field *configspec.Field) { field.Enum = values }
}

func envDefaults(defaults map[string]string) fieldOption {
	return func(field *configspec.Field) { field.EnvDefaults = defaults }
}

func noDefault(reason string) fieldOption {
	return func(field *configspec.Field) {
		field.Default = ""
		field.NoDefaultReason = reason
	}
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
		Default: defaultValue, Description: description, Owner: configOwner,
	}, opts)
}

func intField(key string, defaultValue int64, description string, minValue, maxValue *int64) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeInt,
		Default: strconv.FormatInt(defaultValue, 10), Description: description, Owner: configOwner,
		MinInt: minValue, MaxInt: maxValue,
	}
}

func boolField(key string, defaultValue bool, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeBool,
		Default: strconv.FormatBool(defaultValue), Description: description, Owner: configOwner,
	}
}

func sensitiveField(key, description string, rule *configspec.SecretRule) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Description: description, Owner: configOwner, Sensitive: true, SecretRule: rule,
	}
}

func int64Ptr(value int64) *int64 { return &value }
