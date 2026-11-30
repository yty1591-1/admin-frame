package persistence

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// JTIStore 在数据库中记录已消费的 JWT ID，用于防重放。
type JTIStore struct{ db *sql.DB }

// NewJTIStore 构造基于 MySQL 的 JTI 存储。
func NewJTIStore(db *sql.DB) (*JTIStore, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &JTIStore{db: db}, nil
}

// Consume 尝试插入 jti；唯一键冲突表示已消费，返回 false。
func (s *JTIStore) Consume(ctx context.Context, robotID, jti string, expiresAt time.Time) (bool, error) {
	_, err := s.db.ExecContext(ctx, `INSERT INTO robot_gateway_jti (robot_id, jti, expires_at, created_at) VALUES (?, ?, ?, UTC_TIMESTAMP(3))`, robotID, jti, expiresAt.UTC())
	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

var _ domain.JTIStore = (*JTIStore)(nil)
