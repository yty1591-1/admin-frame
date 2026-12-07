// Package memory 是机器人网关的进程内仓储，供单测与本地开发使用。
package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// DeviceRepository 在内存中维护设备登记与证书索引。
type DeviceRepository struct {
	mu      sync.RWMutex
	byRobot map[string]domain.Device
	byCert  map[string]string
}

// NewDeviceRepository 构造内存版设备仓储。
func NewDeviceRepository() *DeviceRepository {
	return &DeviceRepository{byRobot: make(map[string]domain.Device), byCert: make(map[string]string)}
}

// Create 登记新设备，证书指纹或 robot_id 冲突时返回 ErrDeviceConflict。
func (r *DeviceRepository) Create(ctx context.Context, device domain.Device) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := device.Validate(); err != nil {
		return err
	}
	fingerprint := strings.ToLower(strings.TrimSpace(device.CertificateFingerprint))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byRobot[device.RobotID]; exists {
		return domain.ErrDeviceConflict
	}
	if fingerprint != "" {
		if _, exists := r.byCert[fingerprint]; exists {
			return domain.ErrDeviceConflict
		}
		r.byCert[fingerprint] = device.RobotID
	}
	device.CertificateFingerprint = fingerprint
	r.byRobot[device.RobotID] = device
	return nil
}

// Get 按 robot_id 查询设备。
func (r *DeviceRepository) Get(ctx context.Context, robotID string) (domain.Device, error) {
	if err := ctx.Err(); err != nil {
		return domain.Device{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	device, ok := r.byRobot[strings.TrimSpace(robotID)]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	return device, nil
}

// GetByCertificateFingerprint 按客户端证书指纹查询设备。
func (r *DeviceRepository) GetByCertificateFingerprint(ctx context.Context, fingerprint string) (domain.Device, error) {
	if err := ctx.Err(); err != nil {
		return domain.Device{}, err
	}
	fp := strings.ToLower(strings.TrimSpace(fingerprint))
	if fp == "" {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	robotID, ok := r.byCert[fp]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	return r.byRobot[robotID], nil
}

// BindCertificateFingerprint 写入或确认设备证书指纹。
func (r *DeviceRepository) BindCertificateFingerprint(ctx context.Context, robotID, fingerprint string, updatedAt time.Time) (domain.Device, error) {
	if err := ctx.Err(); err != nil {
		return domain.Device{}, err
	}
	fp, err := domain.NormalizeCertificateFingerprint(fingerprint)
	if err != nil || fp == "" {
		return domain.Device{}, domain.ErrInvalidDevice
	}
	robotID = strings.TrimSpace(robotID)
	r.mu.Lock()
	defer r.mu.Unlock()
	device, ok := r.byRobot[robotID]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	if device.CertificateBound() {
		if device.CertificateFingerprint == fp {
			return device, nil
		}
		return domain.Device{}, domain.ErrCertificateConflict
	}
	if owner, exists := r.byCert[fp]; exists && owner != robotID {
		return domain.Device{}, domain.ErrCertificateConflict
	}
	device.CertificateFingerprint = fp
	device.UpdatedAt = updatedAt.UTC()
	r.byRobot[robotID] = device
	r.byCert[fp] = robotID
	return device, nil
}

// SetStatus 更新设备启用或停用状态。
func (r *DeviceRepository) SetStatus(ctx context.Context, robotID string, status domain.DeviceStatus, updatedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if status != domain.DeviceActive && status != domain.DeviceDisabled {
		return domain.ErrInvalidDevice
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	robotID = strings.TrimSpace(robotID)
	device, ok := r.byRobot[robotID]
	if !ok {
		return domain.ErrDeviceNotFound
	}
	device.Status = status
	device.UpdatedAt = updatedAt.UTC()
	r.byRobot[robotID] = device
	return nil
}

// List 按过滤条件分页返回设备列表及总数。
func (r *DeviceRepository) List(ctx context.Context, filter domain.DeviceFilter) ([]domain.Device, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	tenantID := strings.TrimSpace(filter.TenantID)
	keyword := strings.ToLower(strings.TrimSpace(filter.Keyword))
	modelCode := strings.TrimSpace(filter.ModelCode)

	r.mu.RLock()
	defer r.mu.RUnlock()

	matched := make([]domain.Device, 0, len(r.byRobot))
	for _, device := range r.byRobot {
		if tenantID != "" && device.TenantID != tenantID {
			continue
		}
		if filter.Status != "" && device.Status != filter.Status {
			continue
		}
		if keyword != "" && !strings.Contains(strings.ToLower(device.RobotID), keyword) {
			continue
		}
		if modelCode != "" {
			got, ok := domain.ModelCodeFromRobotID(device.RobotID)
			if !ok || got != modelCode {
				continue
			}
		}
		matched = append(matched, device)
	}
	// 固定排序：robot_id 升序，保证分页结果稳定可复现。
	sort.Slice(matched, func(i, j int) bool { return matched[i].RobotID < matched[j].RobotID })

	total := len(matched)
	start := filter.Offset
	if start > total {
		start = total
	}
	if start < 0 {
		start = 0
	}
	end := total
	if filter.Limit > 0 && start+filter.Limit < end {
		end = start + filter.Limit
	}
	return matched[start:end], total, nil
}
