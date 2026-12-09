// Package admin 是机器人网关的平台侧管理 Handler（设备注册表与验签公钥）。
//
// 只暴露 A 端治理动作：设备登记、启停与公钥预置 / 吊销。
// B 端的 token 签发在 transport/biz，两者共用 app 层用例但权限点不同
// （robot:device:* / robot:keys:* 为 admin，scope 授权码为 biz）。
package admin

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

const maxRequestBodyBytes = 64 << 10

// 审计动作常量引用 shared/audit：与 docs/audit/EVENTS.md 由门禁双向校验。
const (
	ActionDeviceRegister    = audit.ActionRobotDeviceRegister
	ActionDeviceStatus      = audit.ActionRobotDeviceStatus
	ActionDeviceInstallLink = audit.ActionRobotDeviceInstallLink
	ActionKeysStage         = audit.ActionRobotKeysStage
	ActionKeysRevoke        = audit.ActionRobotKeysRevoke
)

// DeviceService 是 handler 依赖的设备用例。
type DeviceService interface {
	Register(ctx context.Context, in app.DeviceRegistration) (domain.Device, error)
	Get(ctx context.Context, robotID string) (domain.Device, error)
	List(ctx context.Context, query app.DeviceListQuery) ([]domain.Device, int, error)
	SetStatus(ctx context.Context, robotID, status string) (domain.Device, error)
	ListModels(ctx context.Context) ([]domain.DeviceModel, error)
}

// InstallLinkService 签发一次性安装链接并查询安装态。
type InstallLinkService interface {
	IssueLink(ctx context.Context, robotID string, ttlSeconds int) (app.IssuedInstallLink, error)
	InstallStatus(ctx context.Context, robotID string) (app.InstallStatusView, error)
}

// KeySetService 是 handler 依赖的公钥治理用例。
type KeySetService interface {
	Stage(ctx context.Context, robotID, version, jwks string) (domain.KeySet, error)
	Versions(ctx context.Context, robotID string) ([]domain.KeySetVersion, error)
	RevokeAll(ctx context.Context, robotID string) error
}

// IDGenerator 生成审计事件 ID。
type IDGenerator interface{ NextString() (string, error) }

// Handler 是机器人网关 A 端 Handler。
type Handler struct {
	devices DeviceService
	keys    KeySetService
	audit   audit.Emitter
	ids     IDGenerator
	service string
	now     func() time.Time
	// tunnel 是可选能力：配置了隧道内部接口时才下发吊销，未配置时只做库侧吊销。
	tunnel TunnelKeyDispatcher
	// versions 是可选能力：装配了台账仓储时暴露版本只读接口。
	versions  DeviceLedgerService
	monitor   TunnelSessionReader
	telemetry TunnelTelemetryReader
	actions   TunnelActionDispatcher
	install   InstallLinkService
}

// DeviceLedgerService 是 A 端设备版本台账只读用例。
//
// 只读是真约束：台账由隧道进程在设备登录时写穿，管理面写入会被下一次登录覆盖，
// 表现为「平台改了却不生效」。
type DeviceLedgerService interface {
	// Get 查询单台设备的版本台账。
	Get(ctx context.Context, robotID string) (domain.DeviceLedgerEntry, error)
	// List 分页查询台账。
	List(ctx context.Context, filter domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error)
	// Distribution 返回 profile × 固件版本的设备数分布。
	Distribution(ctx context.Context) ([]domain.DeviceLedgerBucket, error)
}

// TunnelKeyDispatcher 把密钥/会话动作下发到隧道进程（ADR-0021）。
//
// 用接口而不是直接依赖客户端包：管理面只关心「下发成功/无在线会话/失败」，
// 传输细节（HTTP、身份头、错误码）留在客户端实现里。
type TunnelKeyDispatcher interface {
	// RevokeKeys 下发 auth.revoke_keys。
	RevokeKeys(ctx context.Context, robotID string) error
	// ProvisionKeys 重新下发 auth.keys。
	ProvisionKeys(ctx context.Context, robotID string) error
	// DisconnectSession 踢掉在线隧道会话；返回 sent 或 offline。
	DisconnectSession(ctx context.Context, robotID string) (string, error)
}

// TunnelSessionReader 读取设备所在隧道副本的会话快照。
type TunnelSessionReader interface {
	Session(ctx context.Context, robotID string) (TunnelSessionSnapshot, error)
}

// TunnelTelemetryReader owns bounded read-topic subscriptions for an admin session.
type TunnelTelemetryReader interface {
	Telemetry(ctx context.Context, robotID, ownerID string, topics []string) ([]TelemetrySnapshot, error)
	ReleaseTelemetry(ctx context.Context, robotID, ownerID string, topics []string) error
}

// TunnelActionDispatcher forwards only cataloged robot actions (service or publish).
type TunnelActionDispatcher interface {
	CallService(ctx context.Context, robotID, service string, args []byte, idempotencyKey string) error
	Publish(ctx context.Context, robotID, topic string, msg []byte, idempotencyKey string) error
}

// TelemetrySnapshot is the latest tunnel sample for a whitelisted read topic.
type TelemetrySnapshot struct {
	Topic         string
	Message       []byte
	ReceivedAgeMs int64
	ReceivedAt    time.Time
}

// TunnelSessionSnapshot 是 admin 控制台展示所需的隧道状态摘要。
type TunnelSessionSnapshot struct {
	Connected          bool
	KeysReady          bool
	KeySetVersion      string
	FirmwareVersion    string
	FirmwareKnown      bool
	ROSProfile         string
	ProfileKnown       bool
	ROSDistro          string
	CapabilityRevision string
	GrantedScopes      []string
	ReadTopics         []string
	Routable           bool
	UpdatedAt          time.Time
}

// HandlerOptions 构造参数。
type HandlerOptions struct {
	Devices DeviceService
	Keys    KeySetService
	Audit   audit.Emitter
	IDs     IDGenerator
	Service string
	Now     func() time.Time
	// Tunnel 为空表示未配置隧道内部接口：吊销只落库，响应标记 dispatch=unconfigured。
	Tunnel TunnelKeyDispatcher
	// Versions 为空表示未装配台账仓储：版本只读路由不注册。
	Versions DeviceLedgerService
	// Monitor 为空表示 robot-tunnel 内部接口未配置：状态查询返回依赖不可用。
	Monitor TunnelSessionReader
	// Telemetry 为空表示遥测接口未配置。
	Telemetry TunnelTelemetryReader
	// Actions 为空表示命令式控制未配置。
	Actions TunnelActionDispatcher
	// Install 为空时 install-links 返回依赖不可用。
	Install InstallLinkService
}

// NewHandler 构造 Handler。
func NewHandler(o HandlerOptions) (*Handler, error) {
	if o.Devices == nil || o.Keys == nil || o.Audit == nil || o.IDs == nil || strings.TrimSpace(o.Service) == "" {
		return nil, errors.New("robotgateway admin handler requires devices, keys, audit, ids and service")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Handler{
		devices: o.Devices, keys: o.Keys, audit: o.Audit, ids: o.IDs,
		service: o.Service, now: o.Now, tunnel: o.Tunnel, versions: o.Versions, monitor: o.Monitor,
		telemetry: o.Telemetry, actions: o.Actions, install: o.Install,
	}, nil
}
