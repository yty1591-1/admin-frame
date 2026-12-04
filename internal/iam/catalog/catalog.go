// Package catalog 维护 IAM 权限点目录的唯一真相，并提供目录与常量、种子迁移、
// 文档三处一致性的校验入口。
//
// 目录只描述「有哪些权限点」，不存放角色授权关系；授权关系在 iam_role_permission。
// 新增 / 废弃权限点必须同时修改本文件、internal/iam/perm.go、
// migrations/*_seed_*.up.sql（追加式种子，禁止改写已应用的种子文件）
// 与 docs/iam/PERMISSIONS.md；四者不一致时本包的单元测试失败。
package catalog

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/admin-frame/admin-frame/internal/iam"
)

// Channel 表示权限点可授予的端别。
type Channel string

// 端别取值。both 表示 A / B 两端均可授予，由授权时的端别校验决定实际范围。
const (
	// ChannelAdmin 仅 A 端（平台）可授予。
	ChannelAdmin Channel = "admin"
	// ChannelBiz 仅 B 端（商户）可授予。
	ChannelBiz Channel = "biz"
	// ChannelBoth A / B 两端均可授予。
	ChannelBoth Channel = "both"
)

// Status 表示权限点生命周期状态。
type Status string

// 权限点状态取值。
const (
	// StatusActive 可用，可继续授予。
	StatusActive Status = "active"
	// StatusDeprecated 已弃用，保留既有授权但禁止新授。
	StatusDeprecated Status = "deprecated"
)

// codePattern 约束权限码：全小写，2～4 段，仅字母、数字、下划线。
//
// 不允许通配符 "*"：超级权限只能由 breakglass 角色在审批有效期内动态展开，
// 不能以目录中的一条通配记录表达（否则一次误授权即成为永久超管）。
var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_]*:[a-z][a-z0-9_]*(?::[a-z][a-z0-9_]*){0,2}$`)

// Entry 是权限点目录中的一条记录。
//
// 字段与 iam_permission 表列一一对应；Resource 由 Code 派生且库内为生成列，
// 不单独写入，避免目录内部自相矛盾。
type Entry struct {
	// Code 权限点稳定标识，对应 iam_permission.code。
	Code iam.PermissionCode
	// Name 显示名，对应 iam_permission.name。
	Name string
	// Channel 可授予端别，对应 iam_permission.channel。
	Channel Channel
	// DataBearing 是否涉及数据范围，对应 iam_permission.data_bearing。
	DataBearing bool
	// Status 生命周期状态，对应 iam_permission.status。
	Status Status
	// Sort 排序值，对应 iam_permission.sort。
	Sort int
	// Description 设计说明，仅用于文档与 Review，不落库。
	Description string
}

// Resource 返回权限码首段，用于数据范围匹配。
func (e Entry) Resource() string {
	return strings.SplitN(string(e.Code), ":", 2)[0]
}

// Validate 校验单条目录记录的自洽性。
//
// 只做与其它条目无关的检查；唯一性与排序由 Validate 负责。
func (e Entry) Validate() error {
	code := string(e.Code)
	if code == "" {
		return errors.New("权限码不能为空")
	}
	if len(code) > 128 {
		return fmt.Errorf("权限码 %q 超过 128 字节（iam_permission.code 列宽）", code)
	}
	if !codePattern.MatchString(code) {
		return fmt.Errorf("权限码 %q 不合法：须全小写、2～4 段、仅 [a-z0-9_]，且禁止通配符", code)
	}
	if e.Name == "" {
		return fmt.Errorf("权限码 %q 缺少显示名（iam_permission.name NOT NULL）", code)
	}
	if len(e.Name) > 128 {
		return fmt.Errorf("权限码 %q 的显示名超过 128 字节", code)
	}
	switch e.Channel {
	case ChannelAdmin, ChannelBiz, ChannelBoth:
	default:
		return fmt.Errorf("权限码 %q 的 channel=%q 非法：仅允许 admin / biz / both", code, e.Channel)
	}
	switch e.Status {
	case StatusActive, StatusDeprecated:
	default:
		return fmt.Errorf("权限码 %q 的 status=%q 非法：仅允许 active / deprecated", code, e.Status)
	}
	if e.Sort < 0 {
		return fmt.Errorf("权限码 %q 的 sort=%d 不得为负", code, e.Sort)
	}
	return nil
}

// entries 是权限点目录的唯一真相，顺序即授权页排序（Sort 必须严格递增）。
//
// 变更要求：新增条目只能追加，Sort 取当前最大值 + 10；不得调整既有条目的
// Code / Channel / DataBearing，否则视为破坏性变更，须走 ADR 与数据迁移。
var entries = []Entry{
	{
		Code:        iam.PermPermissionRead,
		Name:        "查看权限目录",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        10,
		Description: "读取权限点目录，供菜单与授权页展示；不含角色授权关系。",
	},
	{
		Code:        iam.PermRoleRead,
		Name:        "查看角色",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        20,
		Description: "查看角色定义与已授予权限；B 端限本商户。",
	},
	{
		Code:        iam.PermRoleWrite,
		Name:        "管理角色",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        30,
		Description: "创建、更新、停用、软删角色；不包含授权。",
	},
	{
		Code:        iam.PermRoleGrant,
		Name:        "授予角色权限",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        40,
		Description: "替换角色权限点集合；强制 Idempotency-Key 并写审计。",
	},
	{
		Code:        iam.PermBindingRead,
		Name:        "查看绑定",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        50,
		Description: "查看主体与角色的绑定关系；B 端限本商户。",
	},
	{
		Code:        iam.PermBindingWrite,
		Name:        "管理绑定",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        60,
		Description: "绑定或解绑主体角色；重复绑定幂等，解绑幂等。",
	},
	{
		Code:        iam.PermCheck,
		Name:        "模拟鉴权",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        70,
		Description: "以指定主体与资源模拟鉴权结果，用于排障与灰度比对；不改变授权。",
	},
	{
		Code:        iam.PermChangeRead,
		Name:        "查看审批单",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        80,
		Description: "查看高风险变更审批单与审批记录。",
	},
	{
		Code:        iam.PermChangeApprove,
		Name:        "审批变更",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        90,
		Description: "审批角色 / 绑定变更；申请人不得自审。",
	},
	{
		Code:        iam.PermBreakglassRequest,
		Name:        "申请破玻璃",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        100,
		Description: "申请限时超级权限；必须填写原因与有效期，默认上限 2 小时。",
	},
	{
		Code:        iam.PermBreakglassApprove,
		Name:        "审批破玻璃",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        110,
		Description: "审批破玻璃申请；普通主体与申请人强制分离；system_admin 可自批并记审计。",
	},
	{
		Code:        iam.PermOrderRead,
		Name:        "查询订单",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusDeprecated,
		Sort:        120,
		Description: "演示域已移除；保留既有授权，禁止新授。",
	},
	{
		Code:        iam.PermOrderWrite,
		Name:        "变更订单",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusDeprecated,
		Sort:        130,
		Description: "演示域已移除；保留既有授权，禁止新授。",
	},
	{
		Code:        iam.PermFileRead,
		Name:        "查看文件",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusDeprecated,
		Sort:        140,
		Description: "演示域已移除；保留既有授权，禁止新授。",
	},
	{
		Code:        iam.PermFileWrite,
		Name:        "管理文件",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusDeprecated,
		Sort:        150,
		Description: "演示域已移除；保留既有授权，禁止新授。",
	},
	{
		Code:        iam.PermAuditRead,
		Name:        "查询审计",
		Channel:     ChannelAdmin,
		DataBearing: true,
		Status:      StatusActive,
		Sort:        160,
		Description: "查询审计事件；敏感字段脱敏，批量导出需额外 data:export。",
	},
	{
		Code:        iam.PermDataExport,
		Name:        "导出数据",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusActive,
		Sort:        170,
		Description: "批量导出业务数据；必须限流并记录导出审计。",
	},
	{
		Code:        iam.PermConfigRead,
		Name:        "查看配置",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        180,
		Description: "查看运行时配置；敏感项脱敏。",
	},
	{
		Code:        iam.PermConfigWrite,
		Name:        "修改配置",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        190,
		Description: "修改运行时配置；须审计并支持回滚。",
	},
	{
		Code:        iam.PermChangeRequest,
		Name:        "发起变更申请",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        200,
		Description: "以本商户身份发起高风险变更申请，并查看本商户审批单（仅 B 端）。",
	},
	{
		Code:        iam.PermChangeReview,
		Name:        "审批本商户变更",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        210,
		Description: "审批本商户变更申请；申请人不得自审（职责分离）。",
	},
	{
		Code:        iam.PermMenuRead,
		Name:        "查看菜单资源",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        220,
		Description: "查看菜单 / 路由资源管理列表；不改变前端可见性。",
	},
	{
		Code:        iam.PermMenuWrite,
		Name:        "管理菜单资源",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        230,
		Description: "创建、更新、停用菜单资源；菜单仅影响入口展示，不构成接口鉴权边界。",
	},
	{
		Code:        iam.PermSodRead,
		Name:        "查看互斥组",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        240,
		Description: "查看 RBAC2 互斥角色组及其存量违规；B 端限本商户。",
	},
	{
		Code:        iam.PermSodWrite,
		Name:        "管理互斥组",
		Channel:     ChannelBoth,
		Status:      StatusActive,
		Sort:        250,
		Description: "创建、更新、停用互斥角色组；变更前强制存量违规预检。",
	},
	{
		Code:        iam.PermIdentityAccountRead,
		Name:        "查看身份账号",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        255,
		Description: "查询账号列表 / 详情与目标账号会话；不包含任何处置动作。",
	},
	{
		Code:        iam.PermIdentityAccountWrite,
		Name:        "管理身份账号",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        260,
		Description: "停用、启用、锁定、解锁与恢复身份账号；不包含凭据重置、删除与会话撤销。",
	},
	{
		Code:        iam.PermIdentityAccountCredential,
		Name:        "重置身份凭据",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        265,
		Description: "重置目标账号密码或 MFA；属于账号接管高风险动作，必须与生命周期权限分离。",
	},
	{
		Code:        iam.PermIdentityAccountDelete,
		Name:        "删除身份账号",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        270,
		Description: "软删目标账号；不可逆操作入口，不包含恢复与会话撤销。",
	},
	{
		Code:        iam.PermIdentityAccountSession,
		Name:        "撤销身份会话",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        275,
		Description: "撤销目标账号指定会话或全部会话；不包含凭据与生命周期变更。",
	},
	{
		Code:        iam.PermIdentityM2MRead,
		Name:        "查看 M2M 客户端",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        280,
		Description: "查看机器客户端列表 / 状态 / scope 与最近轮换时间；不返回任何密钥材料。",
	},
	{
		Code:        iam.PermIdentityM2MWrite,
		Name:        "管理 M2M 客户端",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        281,
		Description: "创建、停用、启用与软删机器客户端；不包含密钥轮换。",
	},
	{
		Code:        iam.PermIdentityM2MCredential,
		Name:        "轮换 M2M 密钥",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        282,
		Description: "轮换机器客户端密钥并返回一次性明文；与客户端管理分离以落实职责分离。",
	},
	{
		Code:        iam.PermIdentitySCIMRead,
		Name:        "查看 SCIM 令牌",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        283,
		Description: "查看 SCIM 令牌指纹与组映射状态；不返回令牌原文。",
	},
	{
		Code:        iam.PermIdentitySCIMWrite,
		Name:        "管理 SCIM 令牌",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        284,
		Description: "签发与吊销 SCIM 目录同步令牌。",
	},
	{
		Code:        iam.PermTenantRead,
		Name:        "查看租户",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        285,
		Description: "查询租户列表与详情（含状态与状态原因）；不包含任何状态变更。",
	},
	{
		Code:        iam.PermTenantWrite,
		Name:        "管理租户",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        295,
		Description: "创建租户与迁移租户状态（启用 / 停用 / 恢复 / 终止）；每次迁移写审计。",
	},
	{
		Code:        iam.PermTenantApprove,
		Name:        "审核租户入驻",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        296,
		Description: "入驻审核裁决（通过 / 驳回）；与 tenant:write 拆开授予，领域层拒绝提交人自审。",
	},
	{
		Code:        iam.PermNotificationRead,
		Name:        "查看通知",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        305,
		Description: "查询通知单、渠道投递明细与模板版本历史；正文与收件人明文不在任何视图暴露。",
	},
	{
		Code:        iam.PermNotificationWrite,
		Name:        "管理通知",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        315,
		Description: "代发通知（notification.send 审计）、DLQ 死信补偿重放（notification.dlq.replay 审计）与模板注册 / 停用。",
	},
	{
		Code:        iam.PermFeatureFlagRead,
		Name:        "查看特性开关",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        325,
		Description: "查询特性开关列表、灰度规则与遗留 flag 台账（永久 / 即将到期 / 已过期分组）。",
	},
	{
		Code:        iam.PermFeatureFlagWrite,
		Name:        "管理特性开关",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        335,
		Description: "创建 / 变更 / 启停 / 删除特性开关（featureflag.* 审计）；kill switch 秒级生效，变更全部留痕。",
	},
	{
		Code:        iam.PermCertificationRead,
		Name:        "查看访问复核",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        345,
		Description: "查看访问复核活动、任务清单并导出证据（CSV / JSON）；不包含裁决与回收。",
	},
	{
		Code:        iam.PermCertificationWrite,
		Name:        "管理访问复核",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        355,
		Description: "创建 / 激活 / 关闭复核活动并生成任务清单；激活幂等，不覆盖已裁决任务。",
	},
	{
		Code:        iam.PermCertificationDecide,
		Name:        "裁决复核任务",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        365,
		Description: "确认保留或驳回回收复核任务；驳回前二次校验绑定指纹，与 write 分离以落实职责分离。",
	},
	{
		Code:        iam.PermConfigPublish,
		Name:        "发布配置",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        375,
		Description: "将配置草稿发布为不可变 Release；不包含审批与密钥操作。",
	},
	{
		Code:        iam.PermConfigApprove,
		Name:        "审批配置发布",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        385,
		Description: "审批配置发布单；普通主体申请人不得自审，system_admin 可自批并记审计；与 config:publish 分离。",
	},
	{
		Code:        iam.PermConfigSecretRead,
		Name:        "查看密钥元数据",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        395,
		Description: "查看业务密钥列表、版本与授权元数据；不返回明文、密文或 wrapped DEK。",
	},
	{
		Code:        iam.PermConfigSecretWrite,
		Name:        "管理业务密钥",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        405,
		Description: "创建、轮换、吊销业务密钥并提交审批；明文一次性输入，永不回显。",
	},
	{
		Code:        iam.PermConfigSecretApprove,
		Name:        "审批密钥操作",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        415,
		Description: "审批业务密钥创建、轮换、吊销与授权；提交人不得自审。",
	},

	// ---- 机器人网关（ros-gateway 接入）----
	//
	// scope 授权码 channel=biz：机器人由商户操作员实际操作，
	// 平台侧（A 端）不应默认持有这些能力。设备/公钥/控制台码 channel=admin：
	// 属于平台运维职责，与业务授权分离。
	{
		Code:        iam.PermRobotStateRead,
		Name:        "读取机器人状态",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        425,
		Description: "签发 scope=state.read 的机器人令牌，允许读取状态类数据；不代表设备已启用该能力。",
	},
	{
		Code:        iam.PermRobotStateSubscribe,
		Name:        "订阅机器人状态",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        435,
		Description: "签发 scope=state.subscribe 的机器人令牌，仅可订阅网关只读白名单话题。",
	},
	{
		Code:        iam.PermRobotMotionAcquire,
		Name:        "申领机器人运动租约",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        445,
		Description: "签发 scope=motion.acquire 的机器人令牌，用于租约 acquire / release；不含运动指令下发。",
	},
	{
		Code:        iam.PermRobotMotionCommand,
		Name:        "下发机器人运动指令",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        455,
		Description: "签发 scope=motion.command 的机器人令牌；仍需先持租约，不能绕过仲裁模式。",
	},
	{
		Code:        iam.PermRobotMotionSpeed,
		Name:        "调整机器人速度档位",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        465,
		Description: "签发 scope=motion.speed 的机器人令牌，用于速度档位与循迹速度调整。",
	},
	{
		Code:        iam.PermRobotControlMode,
		Name:        "切换机器人控制模式",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        475,
		Description: "签发 scope=control.mode 的机器人令牌；该能力仅允许隧道入口，LAN 侧一律拒绝。",
	},
	{
		Code:        iam.PermRobotNetworkCellular,
		Name:        "配置机器人蜂窝网络",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        485,
		Description: "签发 scope=network.cellular 的机器人令牌；仅允许隧道入口。",
	},
	{
		Code:        iam.PermRobotNetworkWiFi,
		Name:        "配置机器人 Wi-Fi",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        495,
		Description: "签发 scope=network.wifi 的机器人令牌；仅允许隧道入口。",
	},
	{
		Code:        iam.PermRobotAuthRevoke,
		Name:        "吊销机器人侧凭证",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        505,
		Description: "签发 scope=auth.revoke 的机器人令牌；仅允许隧道入口，网关版本可返回不支持。",
	},
	{
		Code:        iam.PermRobotBodyConnect,
		Name:        "连接机器人机体通道",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        515,
		Description: "签发 scope=body.connect 的机器人令牌，用于 connect / disconnect 与控制通道切换；仅允许隧道入口。",
	},
	{
		Code:        iam.PermRobotBodyStand,
		Name:        "机器人起身",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        525,
		Description: "签发 scope=body.stand 的机器人令牌，允许调用起身动作。",
	},
	{
		Code:        iam.PermRobotBodyLie,
		Name:        "机器人卧倒",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        535,
		Description: "签发 scope=body.lie 的机器人令牌，允许调用卧倒动作。",
	},
	{
		Code:        iam.PermRobotBodySkill,
		Name:        "机器人特技动作",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        545,
		Description: "签发 scope=body.skill 的机器人令牌，允许跳跃、翻滚等特技动作；仅允许隧道入口。",
	},
	{
		Code:        iam.PermRobotBodyGeneralMode,
		Name:        "机器人平地模式",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        548,
		Description: "签发 scope=body.general_mode 的机器人令牌，允许切换平地/通用控制模式。",
	},
	{
		Code:        iam.PermRobotBodyStairEnter,
		Name:        "机器人楼梯模式",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        549,
		Description: "签发 scope=body.stair_enter 的机器人令牌，允许进入楼梯模式。",
	},
	{
		Code:        iam.PermRobotNavigationMission,
		Name:        "机器人导航任务",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        555,
		Description: "签发 scope=nav.mission 的机器人令牌，允许导航任务请求、暂停、继续与取消。",
	},
	{
		Code:        iam.PermRobotNavigationCharge,
		Name:        "机器人充电控制",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        565,
		Description: "签发 scope=nav.charge 的机器人令牌，允许充电开始 / 取消 / 退出与电源控制；仅允许隧道入口。",
	},
	{
		Code:        iam.PermRobotVoiceControl,
		Name:        "机器人语音控制",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        575,
		Description: "签发 scope=voice.control 的机器人令牌，允许语音唤醒与会话结束。",
	},
	{
		Code:        iam.PermRobotHMIAlarm,
		Name:        "机器人告警控制",
		Channel:     ChannelBiz,
		Status:      StatusActive,
		Sort:        585,
		Description: "签发 scope=hmi.alarm 的机器人令牌，允许告警静音与按钮控制；受入口策略限制。",
	},
	{
		Code:        iam.PermRobotDeviceRead,
		Name:        "查看机器人网关设备",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        595,
		Description: "查看设备注册信息、证书指纹摘要与隧道在线状态；不返回证书私钥与 JWKS 私钥材料。",
	},
	{
		Code:        iam.PermRobotDeviceWrite,
		Name:        "管理机器人网关设备",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        605,
		Description: "注册机器人设备、绑定证书指纹、启停设备；每次变更写 robot.device.* 审计。",
	},
	{
		Code:        iam.PermRobotKeysRead,
		Name:        "查看机器人验签公钥",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        615,
		Description: "查看机器人验签公钥集合的版本与状态；JWKS 只含公钥，不含私钥成员。",
	},
	{
		Code:        iam.PermRobotKeysWrite,
		Name:        "管理机器人验签公钥",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        625,
		Description: "预置、轮换与全量吊销机器人验签公钥集合；吊销会影响该设备后续全部 WS 鉴权。",
	},

	// ---- 文件中心（ADR-0020）----
	//
	// 三条对象码 channel=both + data_bearing=1：A/B/C 三端都要读写自己的文件，
	// 且必须受 tenant 与数据范围双收缩；两条配额码 channel=admin，
	// 容量报表与提额属于平台运营职责，商户不得自行提额。
	{
		Code:        iam.PermStorageObjectRead,
		Name:        "查看文件与签发下载地址",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusActive,
		Sort:        635,
		Description: "读取文件元数据并签发票据内的短 TTL 下载地址；越权与不存在统一 40400。",
	},
	{
		Code:        iam.PermStorageObjectWrite,
		Name:        "上传文件",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusActive,
		Sort:        645,
		Description: "创建直传票据、确认上传与放弃上传；配额预占与审计发射在用例层完成。",
	},
	{
		Code:        iam.PermStorageObjectDelete,
		Name:        "删除与恢复文件",
		Channel:     ChannelBoth,
		DataBearing: true,
		Status:      StatusActive,
		Sort:        655,
		Description: "软删文件进入回收站并从回收站恢复；软删不释放配额，物理清除由 sweep 执行。",
	},
	{
		Code:        iam.PermStorageQuotaRead,
		Name:        "查看存储容量报表",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        665,
		Description: "按租户查看已用字节与配额上限；直接读用量表，不实时列举桶。",
	},
	{
		Code:        iam.PermStorageQuotaWrite,
		Name:        "调整存储配额",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        675,
		Description: "调整租户存储配额上限；复用租户配额端点，变更写 tenant.quota_change 审计。",
	},

	// ---- A 端机器人控制台 ----
	//
	// 只读监控 + 命令式动作。按目录追加规则排在末尾（sort=max+10）；
	// operate 默认不授予任何角色，须由管理员显式分配。
	{
		Code:        iam.PermRobotControlRead,
		Name:        "查看机器人监控状态与遥测",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        685,
		Description: "查看机器人隧道会话、密钥就绪、已授予能力与设备白名单遥测；不包含控制命令。",
	},
	{
		Code:        iam.PermRobotControlOperate,
		Name:        "执行已批准的机器人控制动作",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        695,
		Description: "执行封闭动作目录中的离散控制；须填写原因并审计；连续速度流另需 robot:control:motion。",
	},
	{
		Code:        iam.PermRobotControlMotion,
		Name:        "机器人运动租约与速度流",
		Channel:     ChannelAdmin,
		Status:      StatusActive,
		Sort:        705,
		Description: "申领运动租约并通过 A 端 control/stream 下发限速速度指令；断流须自动零速。",
	},
}

// All 返回目录副本，调用方可自由排序 / 过滤而不影响包内状态。
func All() []Entry {
	out := make([]Entry, len(entries))
	copy(out, entries)
	return out
}

// Codes 返回全部权限码，顺序与 All 一致。
func Codes() []iam.PermissionCode {
	out := make([]iam.PermissionCode, len(entries))
	for i, e := range entries {
		out[i] = e.Code
	}
	return out
}

// ByCode 按权限码查找目录条目。
func ByCode(code iam.PermissionCode) (Entry, bool) {
	for _, e := range entries {
		if e.Code == code {
			return e, true
		}
	}
	return Entry{}, false
}

// Validate 校验整个目录：逐条自洽、权限码唯一、排序严格递增、父节点存在。
//
// 该函数同时被启动期校验与单元测试调用；错误信息必须直接可行动，
// 指出具体权限码与修复方向。
func Validate() error {
	if len(entries) == 0 {
		return errors.New("权限目录为空，至少需要一条基线权限点")
	}
	seen := make(map[iam.PermissionCode]int, len(entries))
	prevSort := -1
	for i, e := range entries {
		if err := e.Validate(); err != nil {
			return fmt.Errorf("目录第 %d 条非法: %w", i+1, err)
		}
		if first, ok := seen[e.Code]; ok {
			return fmt.Errorf("权限码 %q 重复（第 %d 条与第 %d 条）", e.Code, first+1, i+1)
		}
		seen[e.Code] = i
		if e.Sort <= prevSort {
			return fmt.Errorf("权限码 %q 的 sort=%d 未严格递增（前一条为 %d），目录顺序必须稳定", e.Code, e.Sort, prevSort)
		}
		prevSort = e.Sort
	}
	return nil
}
