package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// DeviceLedgerRepository 持久化设备版本台账（MySQL）。
type DeviceLedgerRepository struct {
	db *sql.DB
}

// NewDeviceLedgerRepository 构造基于 MySQL 的台账仓储。
func NewDeviceLedgerRepository(db *sql.DB) (*DeviceLedgerRepository, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &DeviceLedgerRepository{db: db}, nil
}

// Upsert 覆盖写入设备的最近一次版本信息。
//
// 用 ON DUPLICATE KEY UPDATE 而不是「先查再写」：设备登录是并发路径，
// 两步写会出现丢失更新，也让每次登录多一次往返。
func (r *DeviceLedgerRepository) Upsert(ctx context.Context, entry domain.DeviceLedgerEntry) error {
	if err := entry.Validate(); err != nil {
		return err
	}
	issues := entry.IssuesText()
	var issuesArg any
	if issues != "" {
		issuesArg = issues
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_device_ledger
		(robot_id, firmware_version, firmware_known, ros_profile, profile_known, ros_distro, distro_known, issues, observed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			firmware_version = VALUES(firmware_version),
			firmware_known   = VALUES(firmware_known),
			ros_profile      = VALUES(ros_profile),
			profile_known    = VALUES(profile_known),
			ros_distro       = VALUES(ros_distro),
			distro_known     = VALUES(distro_known),
			issues           = VALUES(issues),
			observed_at      = VALUES(observed_at)`,
		strings.TrimSpace(entry.RobotID), entry.FirmwareVersion, entry.FirmwareKnown,
		entry.ROSProfile, entry.ProfileKnown, entry.ROSDistro, entry.DistroKnown,
		issuesArg, entry.ObservedAt.UTC())
	return err
}

// Get 按 robot_id 查询台账条目。
func (r *DeviceLedgerRepository) Get(ctx context.Context, robotID string) (domain.DeviceLedgerEntry, error) {
	row := r.db.QueryRowContext(ctx, `SELECT robot_id, firmware_version, firmware_known, ros_profile,
		profile_known, ros_distro, distro_known, issues, observed_at
		FROM robot_gateway_device_ledger WHERE robot_id = ?`, strings.TrimSpace(robotID))
	entry, err := scanLedgerEntry(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.DeviceLedgerEntry{}, domain.ErrLedgerEntryNotFound
	}
	return entry, err
}

// List 按过滤条件分页查询，返回总数不受分页限制。
func (r *DeviceLedgerRepository) List(ctx context.Context, filter domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error) {
	where := make([]string, 0, 2)
	args := make([]any, 0, 2)
	if profile := strings.TrimSpace(filter.ROSProfile); profile != "" {
		where = append(where, "ros_profile = ?")
		args = append(args, profile)
	}
	if version := strings.TrimSpace(filter.FirmwareVersion); version != "" {
		where = append(where, "firmware_version = ?")
		args = append(args, version)
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM robot_gateway_device_ledger`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 {
		return []domain.DeviceLedgerEntry{}, total, nil
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := r.db.QueryContext(ctx, `SELECT robot_id, firmware_version, firmware_known, ros_profile,
		profile_known, ros_distro, distro_known, issues, observed_at
		FROM robot_gateway_device_ledger`+clause+` ORDER BY robot_id LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()

	entries := make([]domain.DeviceLedgerEntry, 0, limit)
	for rows.Next() {
		entry, scanErr := scanLedgerEntry(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return entries, total, nil
}

// Distribution 返回 profile × 固件版本的设备数分布。
func (r *DeviceLedgerRepository) Distribution(ctx context.Context) ([]domain.DeviceLedgerBucket, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT ros_profile, firmware_version, firmware_known, COUNT(*)
		FROM robot_gateway_device_ledger
		GROUP BY ros_profile, firmware_version, firmware_known
		ORDER BY COUNT(*) DESC, ros_profile, firmware_version`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	buckets := make([]domain.DeviceLedgerBucket, 0, 8)
	for rows.Next() {
		var bucket domain.DeviceLedgerBucket
		if err := rows.Scan(&bucket.ROSProfile, &bucket.FirmwareVersion, &bucket.FirmwareKnown, &bucket.Count); err != nil {
			return nil, err
		}
		buckets = append(buckets, bucket)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return buckets, nil
}

// rowScanner 抽象 *sql.Row 与 *sql.Rows 的共同能力。
type rowScanner interface {
	Scan(dest ...any) error
}

func scanLedgerEntry(row rowScanner) (domain.DeviceLedgerEntry, error) {
	var entry domain.DeviceLedgerEntry
	var issues sql.NullString
	if err := row.Scan(&entry.RobotID, &entry.FirmwareVersion, &entry.FirmwareKnown, &entry.ROSProfile,
		&entry.ProfileKnown, &entry.ROSDistro, &entry.DistroKnown, &issues, &entry.ObservedAt); err != nil {
		return domain.DeviceLedgerEntry{}, err
	}
	if issues.Valid && strings.TrimSpace(issues.String) != "" {
		entry.Issues = strings.Split(issues.String, ";")
	}
	return entry, nil
}
