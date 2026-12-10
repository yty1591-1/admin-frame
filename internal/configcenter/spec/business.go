package spec

// 业务域配置命名空间（CFG-07：每个键必须有明确负责人；owner 随模块 FieldSpecs）。
const (
	// NamespaceIdentity 是身份域配置命名空间。
	NamespaceIdentity = "identity"
	// NamespaceAudit 是审计域配置命名空间。
	NamespaceAudit = "audit"
	// NamespaceTenant 是租户域配置命名空间。
	NamespaceTenant = "tenant"
	// NamespaceNotification 是通知域配置命名空间。
	NamespaceNotification = "notification"
)
