package persistence

import (
	"context"
	"database/sql"
	"errors"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var ErrKeySetNotFound = errors.New("robotgateway: key set not found")

type KeySetIDGenerator interface{ Next() (int64, error) }
type KeySetRepository struct {
	db  *sql.DB
	ids KeySetIDGenerator
}

func NewKeySetRepository(db *sql.DB, ids KeySetIDGenerator) (*KeySetRepository, error) {
	if db == nil || ids == nil {
		return nil, errors.New("robotgateway: database and ID generator required")
	}
	return &KeySetRepository{db: db, ids: ids}, nil
}
func (r *KeySetRepository) Put(set domain.KeySet) error {
	return r.PutContext(context.Background(), set)
}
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
func (r *KeySetRepository) Current(robotID string) (domain.KeySet, error) {
	return r.CurrentContext(context.Background(), robotID)
}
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
		return ErrKeySetNotFound
	}
	return tx.Commit()
}
func (r *KeySetRepository) RevokeAll(ctx context.Context, robotID string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_keyset SET status = 'revoked' WHERE robot_id = ? AND status IN ('provisioning', 'active', 'retired')`, robotID)
	return err
}

func (r *KeySetRepository) Versions(ctx context.Context, robotID string) ([]domain.KeySetVersion, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT robot_id, version, status, created_at
		FROM robot_gateway_keyset WHERE robot_id = ? ORDER BY created_at DESC, version DESC`, robotID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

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
