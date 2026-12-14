package audit

// 稳定 action 常量，须与 docs/audit/EVENTS.md 同步（AUD-01）。
const (
	ActionAuthLogin           = "auth.login"
	ActionAuthLoginFailed     = "auth.login_failed"
	ActionAuthAccountCreated  = "auth.account.created"
	ActionAuthAccountLocked   = "auth.account.locked"
	ActionAuthAccountDisabled = "auth.account.disabled"
	ActionAuthAccountEnabled  = "auth.account.enabled"
	ActionAuthAccountUnlocked = "auth.account.unlocked"
	ActionAuthAccountDeleted  = "auth.account.deleted"
	ActionAuthAccountRestored = "auth.account.restored"
	ActionAuthPasswordChanged = "auth.password.changed"
	ActionAuthPasswordReset   = "auth.password.reset"
	ActionAuthProfileUpdated  = "auth.profile.updated"
	ActionAuthPhoneRebound    = "auth.phone.rebound"
	ActionAuthAccountRead     = "auth.account.read"
	ActionAuthSessionRead     = "auth.session.read"
	ActionAuthLogout          = "auth.logout"
	ActionAuthTokenRefresh    = "auth.token.refresh" //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthTokenReused     = "auth.token.reused"  //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthTokenRevoked    = "auth.token.revoked" //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthMFABound        = "auth.mfa.bound"
	ActionAuthMFAFailed       = "auth.mfa.failed"
	ActionAuthMFADisabled     = "auth.mfa.disabled"
	ActionAuthMFAReset        = "auth.mfa.reset"
	ActionAuthMFASetup        = "auth.mfa.setup"
	ActionAuthMFARecoveryUsed = "auth.mfa.recovery_used"
	ActionAuthMFATicketReplay = "auth.mfa.ticket_replay"
	ActionAuthSMS             = "auth.sms.send"
	ActionAuthOAuthAuthorize  = "auth.oauth.authorize"
	ActionAuthOAuthCallback   = "auth.oauth.callback"
	ActionAuthSAMLAuthorize   = "auth.saml.authorize"
	ActionAuthSAMLCallback    = "auth.saml.callback"
	// M2M 机器身份（§21.2.5）：签发成功 / 失败与客户端生命周期。
	ActionAuthM2MTokenIssued    = "auth.m2m.token.issued" //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthM2MTokenDenied    = "auth.m2m.token.denied" //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthM2MClientCreated  = "auth.m2m.client.created"
	ActionAuthM2MClientUpdated  = "auth.m2m.client.updated"
	ActionAuthM2MClientDisabled = "auth.m2m.client.disabled"
	ActionAuthM2MClientEnabled  = "auth.m2m.client.enabled"
	ActionAuthM2MClientDeleted  = "auth.m2m.client.deleted"
	ActionAuthM2MSecretRotated  = "auth.m2m.secret.rotated" //nolint:gosec // G101 误报：审计动作名，非凭据。
	// SCIM 2.0 目录同步（§21.1.5）：资源变更与令牌生命周期。
	ActionAuthScimUserCreated  = "auth.scim.user.created"
	ActionAuthScimUserUpdated  = "auth.scim.user.updated"
	ActionAuthScimUserDeact    = "auth.scim.user.deactivated"
	ActionAuthScimUserDeleted  = "auth.scim.user.deleted"
	ActionAuthScimGroupUpdated = "auth.scim.group.updated"
	ActionAuthScimTokenCreated = "auth.scim.token.created" //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthScimTokenRevoked = "auth.scim.token.revoked" //nolint:gosec // G101: 审计动作名，不是凭证
	ActionAuthRateLimited      = "auth.rate_limited"
	ActionAuthSessionEvicted   = "auth.session.evicted"
	ActionAuthTenantSwitch     = "auth.tenant_switch"
	ActionRBACRoleChange       = "rbac.role_change"
	ActionRBACBindingChange    = "rbac.binding_change"
	ActionRBACBreakglass       = "rbac.breakglass"
	ActionRBACMenuChange       = "rbac.menu_change"
	ActionRBACSodChange        = "rbac.sod_change"
	// ActionRBACCertification 访问复核：创建 / 激活 / 关闭活动、裁决任务与证据导出。
	ActionRBACCertification = "rbac.certification"
	ActionConfigChange      = "config.change"
	ActionConfigItemCreate  = "config.item.create"
	ActionConfigItemArchive = "config.item.archive"
	// 配置中心（ADR-0013）：初始化、发布、回滚与审批。
	ActionConfigBootstrapCompleted = "config.bootstrap.completed"
	ActionConfigInstallBegin       = "config.install.begin"
	ActionConfigInstallApply       = "config.install.apply"
	ActionConfigInstallImport      = "config.install.import"
	ActionConfigInstallComplete    = "config.install.complete"
	ActionConfigInstallFail        = "config.install.fail"
	ActionConfigReleaseCreate      = "config.release.create"
	ActionConfigReleasePublish     = "config.release.publish"
	ActionConfigReleaseRollback    = "config.release.rollback"
	// 业务密钥（ADR-0014）：创建、轮换、吊销、授权与解析访问。
	ActionConfigSecretCreate      = "config.secret.create"       //nolint:gosec // G101: 审计动作名，非凭据。
	ActionConfigSecretRotate      = "config.secret.rotate"       //nolint:gosec // G101: 审计动作名，非凭据。
	ActionConfigSecretRevoke      = "config.secret.revoke"       //nolint:gosec // G101: 审计动作名，非凭据。
	ActionConfigSecretGrant       = "config.secret.grant"        //nolint:gosec // G101: 审计动作名，非凭据。
	ActionConfigSecretGrantRevoke = "config.secret.grant.revoke" //nolint:gosec // G101: 审计动作名，非凭据。
	ActionConfigSecretResolve     = "config.secret.resolve"      //nolint:gosec // G101: 审计动作名，非凭据。
	ActionDataExport              = "data.export"
	ActionDataQueryScope          = "data.query_scope"
	ActionPaymentCapture          = "payment.capture"
	ActionPaymentRefund           = "payment.refund"
	// ActionAuditQuery 审计事件查询（ENT-04）；记录查询范围摘要，不记过滤结果原文。
	ActionAuditQuery = "audit.query"
	// ActionAuditExport 审计事件导出（ENT-04）；含导出范围、条数与操作者。
	ActionAuditExport = "audit.export"
	// ActionAuditRetentionPurge 审计到期清理（ENT-04）；清理动作本身必须留痕。
	ActionAuditRetentionPurge = "audit.retention_purge"
	// 机器人网关（ros-gateway 接入）：设备注册表、验签公钥治理与 token 签发。
	ActionRobotDeviceRegister    = "robot.device.register"
	ActionRobotDeviceStatus      = "robot.device.status"
	ActionRobotDeviceInstallLink = "robot.device.install_link"
	ActionRobotKeysStage         = "robot.keys.stage"
	ActionRobotKeysRevoke        = "robot.keys.revoke"
	ActionRobotControlAction     = "robot.control.action"
	// ActionRobotTokenIssue 签发机器人 scoped token；只记 jti 摘要，不落 token 原文。
	ActionRobotTokenIssue = "robot.token.issue" //nolint:gosec // G101: 审计动作名，非凭据。
	// ActionRobotTokenRevoke 按 jti 吊销机器人 scoped token；只记 jti 摘要。
	ActionRobotTokenRevoke = "robot.token.revoke" //nolint:gosec // G101: 审计动作名，非凭据。

	// ---- 文件中心（ADR-0020）----
	//
	// 所有动作只用 file_id 与 category 定位对象，**不记 filename**：
	// 文件名可能含 PII（如「张三身份证.jpg」），一旦入审计就只能靠保留期
	// 才能清除，与最小化原则冲突（SEC-05 / data-inventory.md）。
	// 签名 URL 同样禁止入审计与日志：它本身就是短期免鉴权凭证。

	// ActionFileUpload 上传完成登记成功（`POST .../tickets/{id}/complete`）。
	ActionFileUpload = "file.upload"
	// ActionFileDownload 签发下载地址（先审计后签发，顺序不可反）。
	ActionFileDownload = "file.download"
	// ActionFileDelete 软删进回收站。
	ActionFileDelete = "file.delete"
	// ActionFileRestore 从回收站恢复。
	ActionFileRestore = "file.restore"
	// ActionFilePurge 物理删除（sweep 或租户级联处置）。
	ActionFilePurge = "file.purge"
	// ActionFileUploadRejected 类型 / 大小 / 魔数校验拒绝。
	ActionFileUploadRejected = "file.upload_rejected"
	// ActionFileUploadAborted 客户端主动放弃票据。
	ActionFileUploadAborted = "file.upload_aborted"
	// ActionFileQuotaRejected 租户存储配额耗尽拒绝签发票据。
	ActionFileQuotaRejected = "file.quota_rejected"
	// ActionFileScanResult 内容扫描结果（M4 启用后）。
	ActionFileScanResult = "file.scan_result"
	// ActionFileUsageReconciled 用量对账修正（人工确认后执行）。
	ActionFileUsageReconciled = "file.usage_reconciled"
)

// KnownActions 返回目录内全部已知 action（供门禁与单测）。
func KnownActions() []string {
	return []string{
		ActionAuthLogin,
		ActionAuthLoginFailed,
		ActionAuthAccountCreated,
		ActionAuthAccountLocked,
		ActionAuthAccountDisabled,
		ActionAuthAccountEnabled,
		ActionAuthAccountUnlocked,
		ActionAuthAccountDeleted,
		ActionAuthAccountRestored,
		ActionAuthPasswordChanged,
		ActionAuthPasswordReset,
		ActionAuthProfileUpdated,
		ActionAuthPhoneRebound,
		ActionAuthAccountRead,
		ActionAuthSessionRead,
		ActionAuthLogout,
		ActionAuthTokenRefresh,
		ActionAuthTokenReused,
		ActionAuthTokenRevoked,
		ActionAuthMFABound,
		ActionAuthMFAFailed,
		ActionAuthMFADisabled,
		ActionAuthMFAReset,
		ActionAuthMFASetup,
		ActionAuthMFARecoveryUsed,
		ActionAuthMFATicketReplay,
		ActionAuthSMS,
		ActionAuthOAuthAuthorize,
		ActionAuthOAuthCallback,
		ActionAuthSAMLAuthorize,
		ActionAuthSAMLCallback,
		ActionAuthM2MTokenIssued,
		ActionAuthM2MTokenDenied,
		ActionAuthM2MClientCreated,
		ActionAuthM2MClientUpdated,
		ActionAuthM2MClientDisabled,
		ActionAuthM2MClientEnabled,
		ActionAuthM2MClientDeleted,
		ActionAuthM2MSecretRotated,
		ActionAuthScimUserCreated,
		ActionAuthScimUserUpdated,
		ActionAuthScimUserDeact,
		ActionAuthScimUserDeleted,
		ActionAuthScimGroupUpdated,
		ActionAuthScimTokenCreated,
		ActionAuthScimTokenRevoked,
		ActionAuthRateLimited,
		ActionAuthSessionEvicted,
		ActionAuthTenantSwitch,
		ActionRBACRoleChange,
		ActionRBACBindingChange,
		ActionRBACBreakglass,
		ActionRBACMenuChange,
		ActionRBACSodChange,
		ActionRBACCertification,
		ActionConfigChange,
		ActionConfigItemCreate,
		ActionConfigItemArchive,
		ActionConfigBootstrapCompleted,
		ActionConfigInstallBegin,
		ActionConfigInstallApply,
		ActionConfigInstallImport,
		ActionConfigInstallComplete,
		ActionConfigInstallFail,
		ActionConfigReleaseCreate,
		ActionConfigReleasePublish,
		ActionConfigReleaseRollback,
		ActionConfigSecretCreate,
		ActionConfigSecretRotate,
		ActionConfigSecretRevoke,
		ActionConfigSecretGrant,
		ActionConfigSecretGrantRevoke,
		ActionConfigSecretResolve,
		ActionDataExport,
		ActionDataQueryScope,
		ActionPaymentCapture,
		ActionPaymentRefund,
		ActionAuditQuery,
		ActionAuditExport,
		ActionAuditRetentionPurge,
		ActionRobotDeviceRegister,
		ActionRobotDeviceStatus,
		ActionRobotDeviceInstallLink,
		ActionRobotKeysStage,
		ActionRobotKeysRevoke,
		ActionRobotTokenIssue,
		ActionRobotTokenRevoke,
		ActionRobotControlAction,
		ActionFileUpload,
		ActionFileDownload,
		ActionFileDelete,
		ActionFileRestore,
		ActionFilePurge,
		ActionFileUploadRejected,
		ActionFileUploadAborted,
		ActionFileQuotaRejected,
		ActionFileScanResult,
		ActionFileUsageReconciled,
	}
}
