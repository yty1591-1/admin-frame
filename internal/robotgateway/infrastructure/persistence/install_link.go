package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// InstallLinkRepository 持久化一次性安装链接。
type InstallLinkRepository struct {
	db *sql.DB
}

// NewInstallLinkRepository 构造安装链接仓储。
func NewInstallLinkRepository(db *sql.DB) (*InstallLinkRepository, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &InstallLinkRepository{db: db}, nil
}

// Create 插入安装链接。
func (r *InstallLinkRepository) Create(ctx context.Context, link domain.InstallLink) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_install_link
		(id, robot_id, token_hash, expires_at, redeemed_at, created_at)
		VALUES (?, ?, ?, ?, NULL, ?)`,
		link.ID, link.RobotID, link.TokenHash, link.ExpiresAt.UTC(), link.CreatedAt.UTC())
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.ErrDeviceConflict
		}
		return err
	}
	return nil
}

// GetByTokenHash 按 token 哈希查询。
func (r *InstallLinkRepository) GetByTokenHash(ctx context.Context, tokenHash string) (domain.InstallLink, error) {
	var link domain.InstallLink
	var redeemed sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT id, robot_id, token_hash, expires_at, redeemed_at, created_at
		FROM robot_gateway_install_link WHERE token_hash = ?`,
		strings.ToLower(strings.TrimSpace(tokenHash))).
		Scan(&link.ID, &link.RobotID, &link.TokenHash, &link.ExpiresAt, &redeemed, &link.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.InstallLink{}, domain.ErrInstallLinkNotFound
	}
	if err != nil {
		return domain.InstallLink{}, err
	}
	if redeemed.Valid {
		t := redeemed.Time.UTC()
		link.RedeemedAt = &t
	}
	return link, nil
}

// MarkRedeemed 将链接标记为已兑换；重复兑换返回 ErrInstallLinkRedeemed。
func (r *InstallLinkRepository) MarkRedeemed(ctx context.Context, id int64, redeemedAt time.Time) error {
	result, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_install_link
		SET redeemed_at = ? WHERE id = ? AND redeemed_at IS NULL`, redeemedAt.UTC(), id)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return domain.ErrInstallLinkRedeemed
	}
	return nil
}

// LatestByRobotID 返回该设备最近一条安装链接。
func (r *InstallLinkRepository) LatestByRobotID(ctx context.Context, robotID string) (domain.InstallLink, error) {
	var link domain.InstallLink
	var redeemed sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT id, robot_id, token_hash, expires_at, redeemed_at, created_at
		FROM robot_gateway_install_link WHERE robot_id = ?
		ORDER BY created_at DESC LIMIT 1`, strings.TrimSpace(robotID)).
		Scan(&link.ID, &link.RobotID, &link.TokenHash, &link.ExpiresAt, &redeemed, &link.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.InstallLink{}, domain.ErrInstallLinkNotFound
	}
	if err != nil {
		return domain.InstallLink{}, err
	}
	if redeemed.Valid {
		t := redeemed.Time.UTC()
		link.RedeemedAt = &t
	}
	return link, nil
}
