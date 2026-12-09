// Package app 实现机器人网关的应用服务（设备、隧道会话与密钥预置）。
package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var (
	// ErrInvalidDeviceRequest 表示设备注册参数不完整或格式非法。
	ErrInvalidDeviceRequest = errors.New("robotgateway: invalid device request")
	// ErrDeviceListLimit 表示分页条数越界。
	ErrDeviceListLimit = errors.New("robotgateway: device list limit out of range")
)

// maxDevicePageSize 是设备列表单页上限，与平台分页上限（API-05）保持一致。
const maxDevicePageSize = 100

// DeviceRegistration 是注册一台网关设备的输入。
//
// 目标态优先提交 ModelCode，由平台按 sn-provisioning 生成 RobotID；
// 过渡期仍接受显式 RobotID。CertificateFingerprint 可空（改走 install redeem）。
type DeviceRegistration struct {
	ModelCode              string
	RobotID                string
	TenantID               string
	CertificateFingerprint string
	Profile                string
}

// DeviceListQuery 是设备列表查询条件。
type DeviceListQuery struct {
	TenantID  string
	Status    string
	Keyword   string
	ModelCode string
	Limit     int
	Offset    int
}

// DeviceService 是设备注册表的管理用例。
//
// 只负责身份登记与状态迁移；是否允许该设备登录由 TunnelAuthenticator
// 在每次 mTLS 握手时重新判定，两者不共享缓存。
type DeviceService struct {
	devices   domain.DeviceRepository
	allocator domain.SNAllocator
	models    domain.ModelCatalog
	ids       IDGenerator
	now       func() time.Time
}

// NewDeviceService 构造设备管理用例。
//
// allocator / models 可为空：此时仅允许显式 RobotID 注册（过渡/测试）；
// 生产装配必须注入两者以支持 model_code 发号。
func NewDeviceService(devices domain.DeviceRepository, ids IDGenerator, allocator domain.SNAllocator, models domain.ModelCatalog) (*DeviceService, error) {
	if devices == nil || ids == nil {
		return nil, errors.New("robotgateway: device service requires repository and id generator")
	}
	return &DeviceService{
		devices:   devices,
		allocator: allocator,
		models:    models,
		ids:       ids,
		now:       func() time.Time { return time.Now().UTC() },
	}, nil
}

// Register 登记一台设备并返回落库后的视图。
//
// robot_id 与证书指纹各带唯一约束：任一重复都视为冲突而非覆盖，
// 避免误操作把已有设备的证书指向新设备（等于静默接管）。
func (s *DeviceService) Register(ctx context.Context, in DeviceRegistration) (domain.Device, error) {
	in.ModelCode = strings.TrimSpace(in.ModelCode)
	in.RobotID = strings.TrimSpace(in.RobotID)
	in.TenantID = strings.TrimSpace(in.TenantID)
	in.Profile = strings.TrimSpace(in.Profile)
	fp, err := domain.NormalizeCertificateFingerprint(in.CertificateFingerprint)
	if err != nil {
		return domain.Device{}, ErrInvalidDeviceRequest
	}
	in.CertificateFingerprint = fp

	hasModel := in.ModelCode != ""
	hasRobot := in.RobotID != ""
	switch {
	case hasModel && hasRobot:
		return domain.Device{}, ErrInvalidDeviceRequest
	case hasModel:
		robotID, profile, err := s.allocateFromModel(ctx, in.ModelCode, in.Profile)
		if err != nil {
			return domain.Device{}, err
		}
		in.RobotID = robotID
		in.Profile = profile
	case hasRobot:
		if in.Profile == "" {
			return domain.Device{}, ErrInvalidDeviceRequest
		}
		// 过渡期：若显式 SN 归一化后长度为 16，则必须通过校验位；短 ID 仍放行供本地联调。
		if normalized := domain.NormalizeSN(in.RobotID); len(normalized) == domain.SNLength {
			parsed, err := domain.ParseSN(normalized, false)
			if err != nil {
				return domain.Device{}, ErrInvalidDeviceRequest
			}
			in.RobotID = parsed
		}
	default:
		return domain.Device{}, ErrInvalidDeviceRequest
	}

	id, err := nextInt64ID(s.ids)
	if err != nil {
		return domain.Device{}, err
	}
	device, err := domain.NewDevice(id, in.RobotID, in.TenantID, in.CertificateFingerprint, in.Profile, s.now())
	if err != nil {
		return domain.Device{}, ErrInvalidDeviceRequest
	}
	if err := s.devices.Create(ctx, device); err != nil {
		return domain.Device{}, err
	}
	return device, nil
}

func (s *DeviceService) allocateFromModel(ctx context.Context, modelCode, profile string) (robotID, resolvedProfile string, err error) {
	if s.allocator == nil || s.models == nil {
		return "", "", ErrInvalidDeviceRequest
	}
	entry, err := s.models.Get(ctx, modelCode)
	if err != nil {
		return "", "", err
	}
	if !entry.Allocatable() {
		return "", "", domain.ErrModelNotFound
	}
	code, err := domain.ParseModelCode(entry.Code)
	if err != nil {
		return "", "", ErrInvalidDeviceRequest
	}
	resolvedProfile = profile
	if resolvedProfile == "" {
		resolvedProfile = entry.DefaultProfile
	}
	yearWeek := domain.ISOYearWeek(s.now())
	serial, err := s.allocator.NextSerial(ctx, code, yearWeek)
	if err != nil {
		if errors.Is(err, domain.ErrSNExhausted) || errors.Is(err, domain.ErrInvalidModelCode) {
			return "", "", err
		}
		return "", "", err
	}
	robotID, err = domain.BuildSN(code, yearWeek, serial)
	if err != nil {
		return "", "", err
	}
	return robotID, resolvedProfile, nil
}

// ListModels 返回当前可展示的型号目录（内置或后续 CRUD 持久化）。
func (s *DeviceService) ListModels(ctx context.Context) ([]domain.DeviceModel, error) {
	if s.models == nil {
		return nil, ErrInvalidDeviceRequest
	}
	return s.models.List(ctx)
}

// Get 按 robot_id 查设备。
func (s *DeviceService) Get(ctx context.Context, robotID string) (domain.Device, error) {
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return domain.Device{}, ErrInvalidDeviceRequest
	}
	return s.devices.Get(ctx, robotID)
}

// List 返回设备列表与过滤后的总数。
func (s *DeviceService) List(ctx context.Context, query DeviceListQuery) ([]domain.Device, int, error) {
	if query.Limit <= 0 || query.Limit > maxDevicePageSize {
		return nil, 0, ErrDeviceListLimit
	}
	if query.Offset < 0 {
		return nil, 0, ErrDeviceListLimit
	}
	status := domain.DeviceStatus(strings.TrimSpace(query.Status))
	if status != "" && status != domain.DeviceActive && status != domain.DeviceDisabled {
		return nil, 0, ErrInvalidDeviceRequest
	}
	modelCode := strings.TrimSpace(query.ModelCode)
	if modelCode != "" {
		parsed, err := domain.ParseModelCode(modelCode)
		if err != nil {
			return nil, 0, ErrInvalidDeviceRequest
		}
		modelCode = parsed
	}
	return s.devices.List(ctx, domain.DeviceFilter{
		TenantID:  strings.TrimSpace(query.TenantID),
		Status:    status,
		Keyword:   query.Keyword,
		ModelCode: modelCode,
		Limit:     query.Limit,
		Offset:    query.Offset,
	})
}

// SetStatus 启停设备。
//
// 停用后该设备的隧道登录与 token 签发都会被拒绝（两处都查 Device.Status），
// 因此这里不额外清理 keyset：密钥保留以便恢复，避免恢复时重新走一次 provision。
func (s *DeviceService) SetStatus(ctx context.Context, robotID, status string) (domain.Device, error) {
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return domain.Device{}, ErrInvalidDeviceRequest
	}
	target := domain.DeviceStatus(strings.TrimSpace(status))
	if target != domain.DeviceActive && target != domain.DeviceDisabled {
		return domain.Device{}, ErrInvalidDeviceRequest
	}
	if err := s.devices.SetStatus(ctx, robotID, target, s.now()); err != nil {
		return domain.Device{}, err
	}
	return s.devices.Get(ctx, robotID)
}
