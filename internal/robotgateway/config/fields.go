package config

import (
	"strconv"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "robotgateway"
	configOwner     = "team-platform"
)

// FieldSpecs returns robotgateway-owned configuration declarations for the config center.
//
// private_key must keep a SecretRule so prod-like EnsureAutoSecrets can seed a
// placeholder ES256 PEM; refs may stay Sensitive without a generation rule.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		stringField("robotgateway.token.issuer", "admin-frame", "机器人访问令牌 iss 标识"),
		durationField("robotgateway.token.max_ttl", "5m", "机器人访问令牌最大有效期"),
		stringField("robotgateway.signing.kid", "v1", "机器人访问令牌签名密钥版本"),
		sensitiveField("robotgateway.signing.private_key_ref", "KMS/HSM 中机器人签名私钥引用", nil),
		// Must carry secret_rule: biz-api fail-fasts in prod-like when this key is
		// missing. Nil rule would skip EnsureAutoSecrets and leave the process unbootable.
		// ES256 (P-256) matches robotgateway token signing; rotate the placeholder in prod.
		sensitiveField("robotgateway.signing.private_key",
			"机器人 JWT 签名私钥（ES256 PEM；密钥子域，prod-like 播种占位生成，须轮换真值）",
			&configspec.SecretRule{MinLen: 32, Encoding: "raw", AutoGenerate: false, Algorithm: "ec-p256-pem"}),
		boolField("robotgateway.tunnel.enabled", false, "是否在本进程启动机器人 mTLS 隧道监听"),
		stringField("robotgateway.tunnel.listen_addr", ":9443", "机器人 mTLS 隧道监听地址"),
		sensitiveField("robotgateway.tunnel.client_ca_ref", "机器人设备证书 CA 引用", nil),
	}
}

func stringField(key, defaultValue, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Default: defaultValue, Description: description, Owner: configOwner,
	}
}

func durationField(key, defaultValue, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeDuration,
		Default: defaultValue, Description: description, Owner: configOwner,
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
