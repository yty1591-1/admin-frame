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
		keys.sensitiveAuto("robotgateway.signing.private_key", "机器人 JWT 签名私钥 PEM", nil),
		keys.boolean("robotgateway.tunnel.enabled", false, "是否在本进程启动机器人 mTLS 隧道监听"),
		keys.str("robotgateway.tunnel.listen_addr", ":9443", "机器人 mTLS 隧道监听地址"),
		keys.sensitiveAuto("robotgateway.tunnel.client_ca_ref", "机器人设备证书 CA 引用", nil),
	}
}
