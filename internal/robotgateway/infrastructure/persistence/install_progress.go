package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// InstallProgressRepository 持久化安装引导进度。
type InstallProgressRepository struct {
	db *sql.DB
}

// NewInstallProgressRepository 构造进度仓储。
func NewInstallProgressRepository(db *sql.DB) (*InstallProgressRepository, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &InstallProgressRepository{db: db}, nil
}

// Append 插入进度记录。
func (r *InstallProgressRepository) Append(ctx context.Context, progress domain.InstallProgress) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_install_progress
		(id, robot_id, link_id, stage, status, detail, reported_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		progress.ID, progress.RobotID, progress.LinkID, progress.Stage, string(progress.Status),
		nullIfEmpty(progress.Detail), progress.ReportedAt.UTC(), progress.CreatedAt.UTC())
	return err
}

// LatestByRobotID 返回该设备最近一条进度。
func (r *InstallProgressRepository) LatestByRobotID(ctx context.Context, robotID string) (domain.InstallProgress, error) {
	var p domain.InstallProgress
	var detail sql.NullString
	var status string
	err := r.db.QueryRowContext(ctx, `SELECT id, robot_id, link_id, stage, status, detail, reported_at, created_at
		FROM robot_gateway_install_progress WHERE robot_id = ?
		ORDER BY reported_at DESC, id DESC LIMIT 1`, strings.TrimSpace(robotID)).
		Scan(&p.ID, &p.RobotID, &p.LinkID, &p.Stage, &status, &detail, &p.ReportedAt, &p.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.InstallProgress{}, domain.ErrInstallProgressNotFound
	}
	if err != nil {
		return domain.InstallProgress{}, err
	}
	p.Status = domain.InstallProgressStatus(status)
	if detail.Valid {
		p.Detail = detail.String
	}
	return p, nil
}

func nullIfEmpty(v string) any {
	if strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}
