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

// TunnelSessionRepository 持久化隧道会话位置注册表（MySQL）。
type TunnelSessionRepository struct {
	db *sql.DB
}

// NewTunnelSessionRepository 构造基于 MySQL 的注册表仓储。
func NewTunnelSessionRepository(db *sql.DB) (*TunnelSessionRepository, error) {
	if db == nil {
		return nil, errors.New("robotgateway: nil database")
	}
	return &TunnelSessionRepository{db: db}, nil
}

// Upsert 覆盖写入设备的当前会话位置。
//
// 用 ON DUPLICATE KEY UPDATE 而不是「先查再写」：登录是并发路径，
// 两步写会丢失更新，也让每次登录多一次往返。
func (r *TunnelSessionRepository) Upsert(ctx context.Context, record domain.TunnelSessionRecord) error {
	if err := record.Validate(); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_tunnel_session
		(robot_id, pod_name, pod_ip, generation, expires_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON DUPLICATE KEY UPDATE
			pod_name   = VALUES(pod_name),
			pod_ip     = VALUES(pod_ip),
			generation = VALUES(generation),
			expires_at = VALUES(expires_at),
			updated_at = VALUES(updated_at)`,
		strings.TrimSpace(record.RobotID), record.PodName, record.PodIP,
		record.Generation, record.ExpiresAt.UTC(), record.UpdatedAt.UTC())
	return err
}

// Renew 仅续期令牌匹配的记录，不存在或已迁移时不执行插入。
func (r *TunnelSessionRepository) Renew(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	if err := record.Validate(); err != nil {
		return false, err
	}
	result, err := r.db.ExecContext(ctx, `UPDATE robot_gateway_tunnel_session
		SET pod_name = ?, pod_ip = ?, expires_at = ?, updated_at = ?
		WHERE robot_id = ? AND generation = ?`, record.PodName, record.PodIP,
		record.ExpiresAt.UTC(), record.UpdatedAt.UTC(), strings.TrimSpace(record.RobotID), record.Generation)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	return affected > 0, err
}

// InsertIfAbsent 使用唯一键保证重试不覆盖其他连接，且不忽略其他数据库错误。
func (r *TunnelSessionRepository) InsertIfAbsent(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	if err := record.Validate(); err != nil {
		return false, err
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO robot_gateway_tunnel_session
		(robot_id, pod_name, pod_ip, generation, expires_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)`, strings.TrimSpace(record.RobotID), record.PodName, record.PodIP,
		record.Generation, record.ExpiresAt.UTC(), record.UpdatedAt.UTC())
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
		return false, nil
	}
	return err == nil, err
}

// Delete 仅在 generation 匹配时删除，返回是否真的删掉了一行。
//
// 条件里带 generation 是防迟到删除：设备已在别的副本重连时会写入新 token，
// 旧连接的删除请求不得抹掉新记录。
func (r *TunnelSessionRepository) Delete(ctx context.Context, robotID string, generation int64) (bool, error) {
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM robot_gateway_tunnel_session WHERE robot_id = ? AND generation = ?`,
		strings.TrimSpace(robotID), generation)
	if err != nil {
		return false, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, err
	}
	return affected > 0, nil
}

// Lookup 查询设备当前位置；未命中与过期分别返回 NotFound / Stale。
func (r *TunnelSessionRepository) Lookup(ctx context.Context, robotID string, now time.Time) (domain.TunnelSessionRecord, error) {
	row := r.db.QueryRowContext(ctx, `SELECT robot_id, pod_name, pod_ip, generation, expires_at, updated_at
		FROM robot_gateway_tunnel_session WHERE robot_id = ?`, strings.TrimSpace(robotID))
	var record domain.TunnelSessionRecord
	if err := row.Scan(&record.RobotID, &record.PodName, &record.PodIP,
		&record.Generation, &record.ExpiresAt, &record.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.TunnelSessionRecord{}, domain.ErrSessionRecordNotFound
		}
		return domain.TunnelSessionRecord{}, err
	}
	if record.Expired(now) {
		return record, domain.ErrSessionRecordStale
	}
	return record, nil
}

// SweepExpired 按过期时间、设备 ID 升序清理不晚于 before 过期的记录。
func (r *TunnelSessionRepository) SweepExpired(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	// 先查主键再按主键删：MySQL 的 DELETE ... LIMIT 不支持 ORDER BY 之外的
	// 精细控制，两步写法可复用 expires_at 索引，也让删除行数确定。
	rows, err := r.db.QueryContext(ctx,
		`SELECT robot_id FROM robot_gateway_tunnel_session WHERE expires_at <= ? ORDER BY expires_at, robot_id LIMIT ?`,
		before.UTC(), limit)
	if err != nil {
		return 0, err
	}
	candidates := make([]string, 0, limit)
	for rows.Next() {
		var robotID string
		if scanErr := rows.Scan(&robotID); scanErr != nil {
			_ = rows.Close()
			return 0, scanErr
		}
		candidates = append(candidates, robotID)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return 0, err
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	if len(candidates) == 0 {
		return 0, nil
	}

	placeholders := make([]string, len(candidates))
	args := make([]any, 0, len(candidates)+1)
	args = append(args, before.UTC())
	for i, robotID := range candidates {
		placeholders[i] = "?"
		args = append(args, robotID)
	}
	// 二次带 expires_at 条件：查与删之间若被心跳续期，就不该删掉。
	// 拼接的只有固定占位符 "?"，不含任何外部输入。
	result, err := r.db.ExecContext(ctx,
		`DELETE FROM robot_gateway_tunnel_session WHERE expires_at <= ? AND robot_id IN (`+ //nolint:gosec // G202: 仅拼接固定占位符
			strings.Join(placeholders, ",")+`)`, args...)
	if err != nil {
		return 0, err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(affected), nil
}
