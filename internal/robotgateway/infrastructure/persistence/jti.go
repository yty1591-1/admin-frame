package persistence

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/go-sql-driver/mysql"
)

type JTIStore struct{ db *sql.DB }

func NewJTIStore(db *sql.DB) (*JTIStore, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &JTIStore{db: db}, nil
}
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
