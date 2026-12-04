package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// SNAllocator 基于 MySQL 计数器分配 SN 流水。
type SNAllocator struct {
	db  *sql.DB
	now func() time.Time
}

// NewSNAllocator 构造持久化发号器。
func NewSNAllocator(db *sql.DB) (*SNAllocator, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &SNAllocator{db: db, now: func() time.Time { return time.Now().UTC() }}, nil
}

// NextSerial 原子递增并返回新流水号。
func (a *SNAllocator) NextSerial(ctx context.Context, modelCode, yearWeek string) (int, error) {
	modelCode = strings.ToUpper(strings.TrimSpace(modelCode))
	yearWeek = strings.TrimSpace(yearWeek)
	if modelCode == "" || yearWeek == "" {
		return 0, domain.ErrInvalidModelCode
	}
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	var last int
	err = tx.QueryRowContext(ctx, `SELECT last_serial FROM robot_gateway_sn_counter
		WHERE model_code = ? AND year_week = ? FOR UPDATE`, modelCode, yearWeek).Scan(&last)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		last = 1
		_, err = tx.ExecContext(ctx, `INSERT INTO robot_gateway_sn_counter
			(model_code, year_week, last_serial, updated_at) VALUES (?, ?, ?, ?)`,
			modelCode, yearWeek, last, a.now().UTC())
		if err != nil {
			return 0, err
		}
	case err != nil:
		return 0, err
	default:
		if last >= 99999 {
			return 0, domain.ErrSNExhausted
		}
		last++
		_, err = tx.ExecContext(ctx, `UPDATE robot_gateway_sn_counter
			SET last_serial = ?, updated_at = ? WHERE model_code = ? AND year_week = ?`,
			last, a.now().UTC(), modelCode, yearWeek)
		if err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return last, nil
}

var _ domain.SNAllocator = (*SNAllocator)(nil)
