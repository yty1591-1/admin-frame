package persistence

import (
	"context"
	"database/sql"
	"errors"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ErrKeySetNotFound 表示指定机器人无 active 公钥集合。
var ErrKeySetNotFound = errors.New("robotgateway: key set not found")

// KeySetIDGenerator 为公钥集合行生成分布式主键。
type KeySetIDGenerator interface{ Next() (int64, error) }

// KeySetRepository 持久化公钥集合及其生命周期状态。
type KeySetRepository struct {
	db  *sql.DB
	ids KeySetIDGenerator
}

// NewKeySetRepository 构造基于 MySQL 的公钥仓储。
func NewKeySetRepository(db *sql.DB, ids KeySetIDGenerator) (*KeySetRepository, error) {
	if db == nil || ids == nil {
		return nil, errors.New("robotgateway: database and ID generator required")
	}
	return &KeySetRepository{db: db, ids: ids}, nil
}

// Put 预置公钥集合，内部使用后台 Context。
func (r *KeySetRepository) Put(set domain.KeySet) error {
	return r.PutContext(context.Background(), set)
}

// PutContext 向数据库插入 provisioning 状态的公钥版本。
func (r *KeySetRepository) PutContext(ctx context.Context, set domain.KeySet) error {
	if _, err := domain.NewKeySet(set.RobotID, set.Version, set.JWKS, set.UpdatedAt); err != nil {
		return err
	}
	id, err := r.ids.Next()
	if err != nil {
		return err
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO robot_gateway_keyset (id, robot_id, version, jwks, status, created_at) VALUES (?, ?, ?, ?, 'provisioning', ?)`, id, set.RobotID, set.Version, set.JWKS, set.UpdatedAt.UTC())
	if err != nil && isDuplicateEntry(err) {
		return domain.ErrDeviceConflict
	}
	return err
}

// Current 返回机器人当前 active 公钥，内部使用后台 Context。
func (r *KeySetRepository) Current(robotID string) (domain.KeySet, error) {
	return r.CurrentContext(context.Background(), robotID)
}

// CurrentContext 查询机器人最新 active 公钥并校验 JWKS。
func (r *KeySetRepository) CurrentContext(ctx context.Context, robotID string) (domain.KeySet, error) {
	var set domain.KeySet
	err := r.db.QueryRowContext(ctx, `SELECT id, robot_id, version, jwks, created_at FROM robot_gateway_keyset WHERE robot_id = ? AND status = 'active' ORDER BY created_at DESC LIMIT 1`, robotID).Scan(&set.ID, &set.RobotID, &set.Version, &set.JWKS, &set.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.KeySet{}, ErrKeySetNotFound
	}
	if err != nil {
		return domain.KeySet{}, err
	}
	if _, err := domain.NewKeySet(set.RobotID, set.Version, set.JWKS, set.UpdatedAt); err != nil {
		return domain.KeySet{}, err
	}
	return set, nil
}

// ActivateAfterProvision 激活指定版本并退役其它 active 版本。
func (r *KeySetRepository) ActivateAfterProvision(ctx context.Context, robotID, version string) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `UPDATE robot_gateway_keyset SET status = 'retired' WHERE robot_id = ? AND status = 'active' AND version <> ?`, robotID, version); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE robot_gateway_keyset SET status = 'active' WHERE robot_id = ? AND version = ? AND status IN ('provisioning', 'active')`, robotID, version)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		// MySQL 默认返回「实际改变的行数」而不是「匹配的行数」：版本已是 active 时
		// 这条 UPDATE 不产生变更，RowsAffected 为 0。这不等于版本不存在——
		// 设备对已生效版本回执是正常情况（首版预置即 active；回执重传）。
		// 只有查不到该版本、或版本处于其它状态时才按 not found 处理。
		var status string
		scanErr := tx.QueryRowContext(ctx,
			`SELECT status FROM robot_gateway_keyset WHERE robot_id = ? AND version = ?`,
			robotID, version).Scan(&status)
		if errors.Is(scanErr, sql.ErrNoRows) {
			return ErrKeySetNotFound
		}
		if scanErr != nil {
			return scanErr
		}
		if status != string(domain.KeySetActive) {
			return ErrKeySetNotFound
		}
	}
	return tx.Commit()
}

// RevokeAll 将该机器人全部公钥版本标记为 revoked。
func (r *KeySetRepository) RevokeAll(ctx context.Context, robotID string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_keyset SET status = 'revoked' WHERE robot_id = ? AND status IN ('provisioning', 'active', 'retired')`, robotID)
	return err
}

// Versions 返回该设备的全部公钥版本（按创建时间倒序）。
func (r *KeySetRepository) Versions(ctx context.Context, robotID string) ([]domain.KeySetVersion, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT robot_id, version, status, created_at
		FROM robot_gateway_keyset WHERE robot_id = ? ORDER BY created_at DESC, version DESC`, robotID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	versions := make([]domain.KeySetVersion, 0, 4)
	for rows.Next() {
		var item domain.KeySetVersion
		var status string
		if err := rows.Scan(&item.RobotID, &item.Version, &status, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.Status = domain.KeySetStatus(status)
		versions = append(versions, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return versions, nil
}
