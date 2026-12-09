// Package persistence 是机器人网关的 MySQL 持久化实现。
package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func isDuplicateEntry(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	return strings.Contains(err.Error(), "Error 1062") || strings.Contains(err.Error(), "Duplicate entry")
}

// DeviceRepository 持久化网关注册设备与租户归属。
type DeviceRepository struct {
	db *sql.DB
}

// NewDeviceRepository 构造基于 MySQL 的设备仓储。
func NewDeviceRepository(db *sql.DB) (*DeviceRepository, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &DeviceRepository{db: db}, nil
}

// Create 向数据库插入新登记设备。
func (r *DeviceRepository) Create(ctx context.Context, device domain.Device) error {
	if err := device.Validate(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_device
		(id, robot_id, tenant_id, certificate_fingerprint, profile, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, device.ID, device.RobotID, device.TenantID,
		nullFingerprint(device.CertificateFingerprint), device.Profile, device.Status,
		device.CreatedAt.UTC(), device.UpdatedAt.UTC())
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.ErrDeviceConflict
		}
		return err
	}
	return nil
}

// Get 按 robot_id 查询设备。
func (r *DeviceRepository) Get(ctx context.Context, robotID string) (domain.Device, error) {
	return r.get(ctx, `WHERE robot_id = ?`, strings.TrimSpace(robotID))
}

// GetByCertificateFingerprint 按客户端证书指纹查询设备。
func (r *DeviceRepository) GetByCertificateFingerprint(ctx context.Context, fingerprint string) (domain.Device, error) {
	fp := strings.ToLower(strings.TrimSpace(fingerprint))
	if fp == "" {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	return r.get(ctx, `WHERE certificate_fingerprint = ?`, fp)
}

func (r *DeviceRepository) get(ctx context.Context, where, value string) (domain.Device, error) {
	var device domain.Device
	var status string
	var fingerprint sql.NullString
	err := r.db.QueryRowContext(ctx, `SELECT id, robot_id, tenant_id, certificate_fingerprint, profile, status, created_at, updated_at
		FROM robot_gateway_device `+where, value).Scan(&device.ID, &device.RobotID, &device.TenantID,
		&fingerprint, &device.Profile, &status, &device.CreatedAt, &device.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	if err != nil {
		return domain.Device{}, err
	}
	device.CertificateFingerprint = fingerprint.String
	device.Status = domain.DeviceStatus(status)
	if err := device.Validate(); err != nil {
		return domain.Device{}, err
	}
	return device, nil
}

// BindCertificateFingerprint 写入或确认设备证书指纹。
func (r *DeviceRepository) BindCertificateFingerprint(ctx context.Context, robotID, fingerprint string, updatedAt time.Time) (domain.Device, error) {
	fp, err := domain.NormalizeCertificateFingerprint(fingerprint)
	if err != nil || fp == "" {
		return domain.Device{}, domain.ErrInvalidDevice
	}
	robotID = strings.TrimSpace(robotID)
	device, err := r.Get(ctx, robotID)
	if err != nil {
		return domain.Device{}, err
	}
	if device.CertificateBound() {
		if device.CertificateFingerprint == fp {
			return device, nil
		}
		return domain.Device{}, domain.ErrCertificateConflict
	}
	if other, lookupErr := r.GetByCertificateFingerprint(ctx, fp); lookupErr == nil && other.RobotID != robotID {
		return domain.Device{}, domain.ErrCertificateConflict
	} else if lookupErr != nil && !errors.Is(lookupErr, domain.ErrDeviceNotFound) {
		return domain.Device{}, lookupErr
	}
	result, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_device
		SET certificate_fingerprint = ?, updated_at = ?
		WHERE robot_id = ? AND (certificate_fingerprint IS NULL OR certificate_fingerprint = '')`,
		fp, updatedAt.UTC(), robotID)
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.Device{}, domain.ErrCertificateConflict
		}
		return domain.Device{}, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return domain.Device{}, err
	}
	if rows == 0 {
		// 并发下可能已被其他兑换绑上；重新读取判定。
		device, err = r.Get(ctx, robotID)
		if err != nil {
			return domain.Device{}, err
		}
		if device.CertificateFingerprint == fp {
			return device, nil
		}
		return domain.Device{}, domain.ErrCertificateConflict
	}
	device.CertificateFingerprint = fp
	device.UpdatedAt = updatedAt.UTC()
	return device, nil
}

func nullFingerprint(fp string) any {
	if strings.TrimSpace(fp) == "" {
		return nil
	}
	return fp
}

// SetStatus 更新设备启用或停用状态。
func (r *DeviceRepository) SetStatus(ctx context.Context, robotID string, status domain.DeviceStatus, updatedAt time.Time) error {
	if status != domain.DeviceActive && status != domain.DeviceDisabled {
		return domain.ErrInvalidDevice
	}
	result, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_device SET status = ?, updated_at = ? WHERE robot_id = ?`,
		status, updatedAt.UTC(), strings.TrimSpace(robotID))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return domain.ErrDeviceNotFound
	}
	return nil
}

// List 按过滤条件分页查询设备列表及总数。
func (r *DeviceRepository) List(ctx context.Context, filter domain.DeviceFilter) ([]domain.Device, int, error) {
	where := make([]string, 0, 4)
	args := make([]any, 0, 4)
	if tenantID := strings.TrimSpace(filter.TenantID); tenantID != "" {
		where = append(where, "tenant_id = ?")
		args = append(args, tenantID)
	}
	if filter.Status != "" {
		where = append(where, "status = ?")
		args = append(args, string(filter.Status))
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		where = append(where, "robot_id LIKE ?")
		args = append(args, "%"+escapeLike(keyword)+"%")
	}
	if modelCode := strings.TrimSpace(filter.ModelCode); modelCode != "" {
		// 16 位 SN：品牌(2)+型号(3)+…；库内 robot_id 已按发号规范大写存储。
		where = append(where, "CHAR_LENGTH(robot_id) = 16 AND UPPER(SUBSTRING(robot_id, 3, 3)) = ?")
		args = append(args, strings.ToUpper(modelCode))
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM robot_gateway_device`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := filter.Limit
	if limit <= 0 {
		return []domain.Device{}, total, nil
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id, robot_id, tenant_id, certificate_fingerprint, profile, status, created_at, updated_at
		FROM robot_gateway_device`+clause+` ORDER BY robot_id LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	devices := make([]domain.Device, 0, limit)
	for rows.Next() {
		var device domain.Device
		var status string
		var fingerprint sql.NullString
		if err := rows.Scan(&device.ID, &device.RobotID, &device.TenantID, &fingerprint,
			&device.Profile, &status, &device.CreatedAt, &device.UpdatedAt); err != nil {
			return nil, 0, err
		}
		device.CertificateFingerprint = fingerprint.String
		device.Status = domain.DeviceStatus(status)
		if err := device.Validate(); err != nil {
			return nil, 0, err
		}
		devices = append(devices, device)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return devices, total, nil
}

// escapeLike 转义 LIKE 的通配符，避免用户输入的 % / _ 改变匹配语义。
func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}
