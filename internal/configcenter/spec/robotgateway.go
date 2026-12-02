package spec

import "github.com/admin-frame/admin-frame/internal/configcenter/domain"

// NamespaceRobotGateway 是机器人网关配置命名空间。
const NamespaceRobotGateway = "robotgateway"

func robotGatewayKeySpecs() []domain.KeySpec {
	keys := namespaceSpecs{namespace: NamespaceRobotGateway, owner: "team-platform"}
	return []domain.KeySpec{
		keys.str("robotgateway.token.issuer", "admin-frame", "机器人访问令牌 iss 标识"),
		keys.duration("robotgateway.token.max_ttl", "5m", "机器人访问令牌最大有效期"),
		keys.str("robotgateway.signing.kid", "v1", "机器人访问令牌签名密钥版本"),
		keys.sensitiveAuto("robotgateway.signing.private_key_ref", "KMS/HSM 中机器人签名私钥引用", nil),
		// 必须带 secret_rule：biz-api 在 prod-like 缺该密钥即 fail-fast（
		// cmd/biz-api/main.go 解析 robotgateway.signing.private_key）。规则为 nil 时
		// EnsureAutoSecrets 直接跳过，密钥永远不会被播种 → 进程永久起不来。
		// ES256（P-256）与 robotgateway token 的签名算法对齐；prod-like 播种为
		// 占位密钥，上线须轮换为真实 KMS/HSM 私钥。
		keys.sensitiveAuto("robotgateway.signing.private_key",
			"机器人 JWT 签名私钥（ES256 PEM；密钥子域，prod-like 播种占位生成，须轮换真值）",
			&domain.SecretRule{
				MinLen: 32, Encoding: "raw", AutoGenerate: false,
				Algorithm: domain.SecretAlgorithmECP256PEM,
			}),
		keys.boolean("robotgateway.tunnel.enabled", false, "是否在本进程启动机器人 mTLS 隧道监听"),
		keys.str("robotgateway.tunnel.listen_addr", ":9443", "机器人 mTLS 隧道监听地址"),
		keys.sensitiveAuto("robotgateway.tunnel.client_ca_ref", "机器人设备证书 CA 引用", nil),
	}
}
