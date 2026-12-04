package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// IssuedTokenRepository 持久化已签发的机器人访问令牌 jti。
type IssuedTokenRepository struct{ db *sql.DB }

// NewIssuedTokenRepository 构造签发台账仓储。
func NewIssuedTokenRepository(db *sql.DB) (*IssuedTokenRepository, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &IssuedTokenRepository{db: db}, nil
}

// Register 插入签发记录；重复 jti 视为冲突。
func (r *IssuedTokenRepository) Register(ctx context.Context, token domain.IssuedToken) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_issued_token
		(jti, robot_id, tenant_id, subject, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?, NULL, ?)`,
		token.JTI, token.RobotID, token.TenantID, token.Subject, token.ExpiresAt.UTC(), token.CreatedAt.UTC())
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.ErrDeviceConflict
		}
		return err
	}
	return nil
}

// Get 按 jti 查询签发记录。
func (r *IssuedTokenRepository) Get(ctx context.Context, jti string) (domain.IssuedToken, error) {
	var token domain.IssuedToken
	var revoked sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT jti, robot_id, tenant_id, subject, expires_at, revoked_at, created_at
		FROM robot_gateway_issued_token WHERE jti = ?`, strings.TrimSpace(jti)).
		Scan(&token.JTI, &token.RobotID, &token.TenantID, &token.Subject, &token.ExpiresAt, &revoked, &token.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.IssuedToken{}, domain.ErrIssuedTokenNotFound
	}
	if err != nil {
		return domain.IssuedToken{}, err
	}
	if revoked.Valid {
		t := revoked.Time.UTC()
		token.RevokedAt = &t
	}
	return token, nil
}

// MarkRevoked 标记吊销；不存在返回 ErrIssuedTokenNotFound；已吊销视为成功（幂等）。
func (r *IssuedTokenRepository) MarkRevoked(ctx context.Context, jti string, revokedAt time.Time) error {
	result, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_issued_token
		SET revoked_at = ? WHERE jti = ? AND revoked_at IS NULL`, revokedAt.UTC(), strings.TrimSpace(jti))
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows > 0 {
		return nil
	}
	_, getErr := r.Get(ctx, jti)
	if errors.Is(getErr, domain.ErrIssuedTokenNotFound) {
		return domain.ErrIssuedTokenNotFound
	}
	if getErr != nil {
		return getErr
	}
	return nil
}

var _ domain.IssuedTokenRepository = (*IssuedTokenRepository)(nil)
