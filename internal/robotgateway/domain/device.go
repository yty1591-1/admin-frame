package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	// ErrInvalidDevice 表示设备字段或状态不合法。
	ErrInvalidDevice = errors.New("robotgateway: invalid device")
	// ErrDeviceNotFound 表示未找到匹配的登记设备。
	ErrDeviceNotFound = errors.New("robotgateway: device not found")
	// ErrDeviceConflict 表示 robot_id 或证书指纹已被占用。
	ErrDeviceConflict = errors.New("robotgateway: device already exists")
)

// DeviceStatus 表示网关注册设备的生命周期状态。
type DeviceStatus string

// 设备登记状态：启用或停用。
const (
	DeviceActive   DeviceStatus = "active"
	DeviceDisabled DeviceStatus = "disabled"
)

// Device 表示一台已注册机器人在网关侧的身份与证书绑定。
type Device struct {
	ID                     int64
	RobotID                string
	TenantID               string
	CertificateFingerprint string
	Profile                string
	Status                 DeviceStatus
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

// NewDevice 校验字段并构造新注册设备。
func NewDevice(id int64, robotID, tenantID, fingerprint, profile string, now time.Time) (Device, error) {
	device := Device{
		ID:                     id,
		RobotID:                strings.TrimSpace(robotID),
		TenantID:               strings.TrimSpace(tenantID),
		CertificateFingerprint: strings.ToLower(strings.TrimSpace(fingerprint)),
		Profile:                strings.TrimSpace(profile),
		Status:                 DeviceActive,
		CreatedAt:              now.UTC(),
		UpdatedAt:              now.UTC(),
	}
	if device.ID <= 0 || device.RobotID == "" || device.TenantID == "" || device.Profile == "" || len(device.CertificateFingerprint) != 64 || device.CreatedAt.IsZero() {
		return Device{}, ErrInvalidDevice
	}
	for _, ch := range device.CertificateFingerprint {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return Device{}, ErrInvalidDevice
		}
	}
	return device, nil
}

// Validate 校验设备字段与状态是否一致。
func (d Device) Validate() error {
	_, err := NewDevice(d.ID, d.RobotID, d.TenantID, d.CertificateFingerprint, d.Profile, d.CreatedAt)
	if err != nil {
		return err
	}
	if d.Status != DeviceActive && d.Status != DeviceDisabled {
		return ErrInvalidDevice
	}
	if d.UpdatedAt.IsZero() {
		return ErrInvalidDevice
	}
	return nil
}

// DeviceRepository 持久化设备身份、证书指纹与租户归属。
type DeviceRepository interface {
	Create(ctx context.Context, device Device) error
	Get(ctx context.Context, robotID string) (Device, error)
	GetByCertificateFingerprint(ctx context.Context, fingerprint string) (Device, error)
	SetStatus(ctx context.Context, robotID string, status DeviceStatus, updatedAt time.Time) error
	// List 按租户过滤设备；tenantID 为空表示不限租户（仅 A 端治理路径使用）。
	//
	// limit 必须为正且不超过调用方上限；offset 为 0-based。
	// 返回的 total 是满足过滤条件的全部条数（不受分页限制），供前端分页。
	List(ctx context.Context, filter DeviceFilter) ([]Device, int, error)
}

// DeviceFilter 是设备列表的过滤条件。
type DeviceFilter struct {
	// TenantID 非空时只返回该租户设备；空值由调用方保证仅用于 A 端治理。
	TenantID string
	// Status 非空时只返回该状态设备。
	Status DeviceStatus
	// Keyword 对 robot_id 做大小写不敏感包含匹配。
	Keyword string
	Limit   int
	Offset  int
}
