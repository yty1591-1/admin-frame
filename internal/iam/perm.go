package iam

// PermissionCode 是权限点的稳定标识，形如 resource:action 或 domain:resource:action。
//
// 权限码是跨版本契约：发布后不得改名、不得复用；废弃通过 iam_permission.status=deprecated
// 表达，而不是删除常量，否则历史审计与旧客户端无法解释。新增权限码必须同步
// docs/iam/PERMISSIONS.md、本文件与 migrations/000003_seed_iam_baseline.up.sql，
// 由 internal/iam/catalog 的单元测试做门禁。
type PermissionCode string

// String 返回权限码字面量，便于日志、错误信息与测试断言。
func (c PermissionCode) String() string { return string(c) }

// AudienceConfigConsole 是配置台访问令牌的 JWT aud；与管理台 admin 令牌互不认。
const AudienceConfigConsole = "config-console"

// 权限点目录基线。命名规则：
//   - 全小写，段间以 ":" 分隔，2～4 段；
//   - 禁止通配符 "*"（超级权限只由 breakglass 角色在审批有效期内动态展开）；
//   - IAM 自身管理权限统一以 "iam:" 开头，便于按资源聚合。
const (
	// PermPermissionRead 查看权限点目录。
	PermPermissionRead PermissionCode = "iam:permission:read"
	// PermRoleRead 查看角色定义与已授予权限。
	PermRoleRead PermissionCode = "iam:role:read"
	// PermRoleWrite 创建、更新、停用、软删角色（不含授权）。
	PermRoleWrite PermissionCode = "iam:role:write"
	// PermRoleGrant 替换角色权限点集合。
	PermRoleGrant PermissionCode = "iam:role:grant"
	// PermBindingRead 查看主体与角色的绑定关系。
	PermBindingRead PermissionCode = "iam:binding:read"
	// PermBindingWrite 绑定或解绑主体角色。
	PermBindingWrite PermissionCode = "iam:binding:write"
	// PermCheck 模拟鉴权，用于排障与灰度比对。
	PermCheck PermissionCode = "iam:check"
	// PermMenuRead 查看菜单 / 路由资源管理列表（A 端专属）。
	PermMenuRead PermissionCode = "iam:menu:read"
	// PermMenuWrite 创建、更新、停用菜单资源（A 端专属，不含授权关系）。
	PermMenuWrite PermissionCode = "iam:menu:write"
	// PermSodRead 查看互斥角色组（RBAC2）。
	PermSodRead PermissionCode = "iam:sod:read"
	// PermSodWrite 管理互斥角色组（RBAC2），含成员与阈值变更。
	PermSodWrite PermissionCode = "iam:sod:write"
	// PermIdentityAccountRead 查看身份账号列表 / 详情与目标账号会话（A 端专属）。
	PermIdentityAccountRead PermissionCode = "identity:account:read"
	// PermIdentityAccountWrite 管理身份账号生命周期（停用 / 启用 / 锁定 / 解锁 / 软删恢复）。
	PermIdentityAccountWrite PermissionCode = "identity:account:write"
	// PermIdentityAccountCredential 重置目标账号密码 / MFA（凭据处置，A 端专属）。
	//
	// 与生命周期写、删除、会话撤销分离，落实职责分离（SEC-02 / P1-14）。
	PermIdentityAccountCredential PermissionCode = "identity:account:credential"
	// PermIdentityAccountDelete 软删目标账号（不可逆操作的入口）。
	PermIdentityAccountDelete PermissionCode = "identity:account:delete"
	// PermIdentityAccountSession 撤销目标账号的会话（单设备或全部）。
	PermIdentityAccountSession PermissionCode = "identity:account:session"
	// PermIdentityM2MRead 查看 M2M 客户端列表与状态（A 端专属，§21.2.4）。
	PermIdentityM2MRead PermissionCode = "identity:m2m:read"
	// PermIdentityM2MWrite 创建 / 停用 / 启用 / 软删 M2M 客户端（A 端专属）。
	PermIdentityM2MWrite PermissionCode = "identity:m2m:write"
	// PermIdentityM2MCredential 轮换 M2M 客户端密钥（返回一次性明文）。
	//
	// 与 write 分离：能建客户端不等于能取走密钥，落实职责分离（SEC-02）。
	PermIdentityM2MCredential PermissionCode = "identity:m2m:credential" //nolint:gosec // G101 误报：权限码，非凭据。
	// PermIdentitySCIMRead 查看 SCIM 令牌指纹与组映射状态（A 端专属，§21.1.6）。
	PermIdentitySCIMRead PermissionCode = "identity:scim:read"
	// PermIdentitySCIMWrite 签发与吊销 SCIM 令牌（A 端专属）。
	PermIdentitySCIMWrite PermissionCode = "identity:scim:write"
	// PermChangeRead 查看高风险变更审批单。
	PermChangeRead PermissionCode = "iam:change:read"
	// PermChangeApprove 审批角色 / 绑定等高风险变更。
	PermChangeApprove PermissionCode = "iam:change:approve"
	// PermChangeRequest 以本商户身份发起审批单，并查看本商户待办列表（B 端专属）。
	//
	// 与 A 端的 iam:change:read 刻意分离：即使 B 端商户过滤逻辑出错，
	// 持有本权限点的主体也无法读取平台级审批单（纵深防御，SEC-14）。
	PermChangeRequest PermissionCode = "iam:change:request"
	// PermChangeReview 审批本商户变更（B 端专属），申请人不得自审（SoD）。
	PermChangeReview PermissionCode = "iam:change:review"
	// PermBreakglassRequest 申请限时超级权限。
	PermBreakglassRequest PermissionCode = "iam:breakglass:request"
	// PermBreakglassApprove 审批破玻璃申请。
	PermBreakglassApprove PermissionCode = "iam:breakglass:approve"
	// PermCertificationRead 查看访问复核活动、任务与证据导出（A 端专属）。
	PermCertificationRead PermissionCode = "iam:certification:read"
	// PermCertificationWrite 创建 / 激活 / 关闭访问复核活动并生成任务清单（A 端专属）。
	PermCertificationWrite PermissionCode = "iam:certification:write"
	// PermCertificationDecide 裁决复核任务（确认保留 / 驳回回收）；与 write 分离以落实职责分离。
	PermCertificationDecide PermissionCode = "iam:certification:decide"

	// PermOrderRead 查询订单。
	//
	// Deprecated：订单演示域已移除；保留权限码与既有授权以解释历史审计，禁止新授。
	PermOrderRead PermissionCode = "order:read"
	// PermOrderWrite 创建、更新、取消订单。
	//
	// Deprecated：订单演示域已移除；保留权限码与既有授权以解释历史审计，禁止新授。
	PermOrderWrite PermissionCode = "order:write"
	// PermFileRead 下载或预览文件。
	//
	// Deprecated：文件演示域已移除；保留权限码与既有授权以解释历史审计，禁止新授。
	PermFileRead PermissionCode = "file:read"
	// PermFileWrite 上传、替换、删除文件。
	//
	// Deprecated：文件演示域已移除；保留权限码与既有授权以解释历史审计，禁止新授。
	PermFileWrite PermissionCode = "file:write"
	// PermAuditRead 查询审计事件。
	PermAuditRead PermissionCode = "audit:read"
	// PermDataExport 批量导出业务数据。
	PermDataExport PermissionCode = "data:export"
	// PermConfigConsoleAccess 登录配置台（签发 config-console 令牌闸门）。
	PermConfigConsoleAccess PermissionCode = "config:console:access"
	// PermConfigRead 查看运行时配置。
	PermConfigRead PermissionCode = "config:read"
	// PermConfigWrite 修改运行时配置。
	PermConfigWrite PermissionCode = "config:write"
	// PermConfigPublish 发布配置 Release。
	PermConfigPublish PermissionCode = "config:publish"
	// PermConfigSecretRead 查看业务密钥元数据（不含明文）。
	PermConfigSecretRead PermissionCode = "config:secret:read" //nolint:gosec // G101: 权限码常量，非凭据。
	// PermConfigSecretWrite 创建、轮换、吊销业务密钥（明文一次性输入）。
	PermConfigSecretWrite PermissionCode = "config:secret:write" //nolint:gosec // G101: 权限码常量，非凭据。
	// PermTenantRead 查看租户（ENT-09）。
	PermTenantRead PermissionCode = "tenant:read"
	// PermTenantWrite 创建租户与变更租户状态（ENT-09）。
	PermTenantWrite PermissionCode = "tenant:write"
	// PermTenantApprove 入驻审核裁决（ENT-09 审核流）。
	//
	// 与 tenant:write 分开：提交申请用 tenant:write，通过 / 驳回用本权限，
	// 便于把「能建租户」与「能批准自己建的租户」拆给不同角色（职责分离）。
	PermTenantApprove PermissionCode = "tenant:approve"
	// PermNotificationRead 查询通知与投递状态（ENT-10）。
	PermNotificationRead PermissionCode = "notification:read"
	// PermNotificationWrite 代发通知、DLQ 补偿重放与模板管理（ENT-10）。
	PermNotificationWrite PermissionCode = "notification:write"
	// PermFeatureFlagRead 查询特性开关与灰度规则（ENT-11）。
	PermFeatureFlagRead PermissionCode = "featureflag:read"
	// PermFeatureFlagWrite 管理特性开关（启停 / 规则 / 到期治理）（ENT-11）。
	PermFeatureFlagWrite PermissionCode = "featureflag:write"

	// ---- 机器人网关（ros-gateway 接入）----
	//
	// 以下能力授权码与 internal/robotgateway/domain 的 Scope 一一对应：
	// 端上能拿到的 token scope 由这里授予的权限点取交集得出，
	// 因此它们必须可在 B 端（商户）授予——B 端操作员才是实际控制机器人的人。
	// 命名刻意与 scope 保持同构（robot.<scope 前半>:<scope 后半>），
	// 映射关系的唯一真相是 cmd/internal/robotgatewayruntime/iam_permissions.go。

	// PermRobotStateRead 读取机器人状态类数据。
	PermRobotStateRead PermissionCode = "robot:state:read"
	// PermRobotStateSubscribe 订阅机器人只读白名单话题。
	PermRobotStateSubscribe PermissionCode = "robot:state:subscribe"
	// PermRobotMotionAcquire 申领与释放运动租约。
	PermRobotMotionAcquire PermissionCode = "robot:motion:acquire"
	// PermRobotMotionCommand 下发运动指令（速度、停车）。
	PermRobotMotionCommand PermissionCode = "robot:motion:command"
	// PermRobotMotionSpeed 调整运动速度档位。
	PermRobotMotionSpeed PermissionCode = "robot:motion:speed"
	// PermRobotControlMode 切换仲裁控制模式（隧道专属能力）。
	PermRobotControlMode PermissionCode = "robot:control:mode"
	// PermRobotNetworkCellular 配置蜂窝网络策略（隧道专属能力）。
	PermRobotNetworkCellular PermissionCode = "robot:network:cellular"
	// PermRobotNetworkWiFi 配置 Wi-Fi（隧道专属能力）。
	PermRobotNetworkWiFi PermissionCode = "robot:network:wifi"
	// PermRobotAuthRevoke 触发机器人侧凭证吊销（隧道专属能力）。
	PermRobotAuthRevoke PermissionCode = "robot:auth:revoke"
	// PermRobotBodyConnect 连接 / 断开机体控制通道（隧道专属能力）。
	PermRobotBodyConnect PermissionCode = "robot:body:connect"
	// PermRobotBodyStand 执行起身动作。
	PermRobotBodyStand PermissionCode = "robot:body:stand"
	// PermRobotBodyLie 执行卧倒动作。
	PermRobotBodyLie PermissionCode = "robot:body:lie"
	// PermRobotBodySkill 执行特技动作集（隧道专属能力）。
	PermRobotBodySkill PermissionCode = "robot:body:skill"
	// PermRobotBodyGeneralMode 切换平地/通用控制模式。
	PermRobotBodyGeneralMode PermissionCode = "robot:body:general_mode"
	// PermRobotBodyStairEnter 进入楼梯模式。
	PermRobotBodyStairEnter PermissionCode = "robot:body:stair_enter"
	// PermRobotNavigationMission 导航任务请求、暂停、继续、取消。
	PermRobotNavigationMission PermissionCode = "robot:navigation:mission"
	// PermRobotNavigationCharge 充电开始与取消、电源控制（隧道专属能力）。
	PermRobotNavigationCharge PermissionCode = "robot:navigation:charge"
	// PermRobotVoiceControl 语音唤醒与会话控制。
	PermRobotVoiceControl PermissionCode = "robot:voice:control"
	// PermRobotHMIAlarm 告警静音与按钮控制。
	PermRobotHMIAlarm PermissionCode = "robot:hmi:alarm"

	// PermRobotDeviceRead 查看机器人网关设备注册与在线状态（A 端专属）。
	PermRobotDeviceRead PermissionCode = "robot:device:read"
	// PermRobotDeviceWrite 注册 / 停用机器人网关设备并绑定证书指纹（A 端专属）。
	PermRobotDeviceWrite PermissionCode = "robot:device:write"
	// PermRobotKeysRead 查看机器人验签公钥集合版本（A 端专属，不含私钥）。
	PermRobotKeysRead PermissionCode = "robot:keys:read"
	// PermRobotKeysWrite 预置 / 轮换 / 全量吊销机器人验签公钥集合（A 端专属）。
	PermRobotKeysWrite PermissionCode = "robot:keys:write"
	// PermRobotControlRead 查看机器人隧道状态与已授予能力（A 端专属）。
	PermRobotControlRead PermissionCode = "robot:control:read"
	// PermRobotControlOperate 执行已批准的离散控制动作（A 端专属）。
	PermRobotControlOperate PermissionCode = "robot:control:operate"
	// PermRobotControlMotion 运动租约与 A 端速度流（A 端专属）。
	PermRobotControlMotion PermissionCode = "robot:control:motion"

	// ---- 文件中心（ADR-0020）----
	//
	// 不复用已弃用的 file:read / file:write：那两个是演示域遗留码，语义为
	// 「任意文件读写」且没有租户维度；复用会让历史授权意外获得新域能力。
	// 三条对象码 channel=both 且 data_bearing=1：A/B/C 三端都要读写自己的文件，
	// 必须同时受 tenant_id 与数据范围（all / merchant / self）收缩。
	// 两条配额码 channel=admin：容量报表与提额属于平台运营职责，商户不得自行提额。

	// PermStorageObjectRead 查看文件元数据与签发短 TTL 下载地址。
	PermStorageObjectRead PermissionCode = "storage:object:read"
	// PermStorageObjectWrite 创建直传票据、确认上传与放弃上传。
	PermStorageObjectWrite PermissionCode = "storage:object:write"
	// PermStorageObjectDelete 软删文件与从回收站恢复。
	PermStorageObjectDelete PermissionCode = "storage:object:delete"
	// PermStorageQuotaRead 查看租户存储容量与配额报表（A 端专属）。
	PermStorageQuotaRead PermissionCode = "storage:quota:read"
	// PermStorageQuotaWrite 调整租户存储配额（A 端专属，复用租户配额端点）。
	PermStorageQuotaWrite PermissionCode = "storage:quota:write"
)
