package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/pkg/db"
)

// UsageRepository 落 file_tenant_usage 表。
//
// 所有写路径都是单条原子 SQL，绝不「先 SELECT 再 UPDATE」：
// 并发签票据时读-改-写会集体穿透限额（docs/design/filestore/filestore.md §6.2）。
type UsageRepository struct {
	db *sql.DB
}

// NewUsageRepository 构造；空句柄拒绝。
func NewUsageRepository(sqlDB *sql.DB) (*UsageRepository, error) {
	if sqlDB == nil {
		return nil, errors.New("filestore usage repository requires a database handle")
	}
	return &UsageRepository{db: sqlDB}, nil
}

// Get 实现 domain.UsageRepository：行不存在返回零值用量而非错误。
func (r *UsageRepository) Get(ctx context.Context, tenantID string) (domain.Usage, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.Usage{}, domain.ErrInvalidArgument
	}
	var usage domain.Usage
	err := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT tenant_id, used_bytes, file_count, updated_at
		   FROM file_tenant_usage WHERE tenant_id = ?`, tenant).
		Scan(&usage.TenantID, &usage.UsedBytes, &usage.FileCount, &usage.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Usage{TenantID: tenant}, nil
	}
	if err != nil {
		return domain.Usage{}, fmt.Errorf("filestore: get usage of %s: %w", tenant, err)
	}
	return usage, nil
}

// Reserve 实现 domain.UsageRepository。
//
// 两步在同一事务内完成（docs/design/filestore/filestore.md §6.2）：
//  1. INSERT ... ON DUPLICATE KEY UPDATE used_bytes = used_bytes + ?（原子累加）
//  2. SELECT used_bytes ... FOR UPDATE 回读，超限则 ROLLBACK 使累加失效
//
// 不用「UPDATE 后靠 WHERE used_bytes + ? <= ? 判断」：那需要把 limit 塞进
// SQL，并在 limit 为 QuotaUnlimited 时退化；而「累加后回读」还能把实际
// 用量返回给审计与指标（file.quota_rejected 要记 used_bytes）。
func (r *UsageRepository) Reserve(ctx context.Context, tenantID string, declared, limit int64, now time.Time) (domain.Usage, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.Usage{}, domain.ErrInvalidArgument
	}
	if declared <= 0 {
		return domain.Usage{}, fmt.Errorf("%w: declared size must be positive", domain.ErrSizeRejected)
	}
	if tx, ok := db.TxFromContext(ctx); ok {
		// 已在调用方事务内：直接在其中累加 + 回读，不嵌套事务。
		return r.reserve(ctx, tx, tenant, declared, limit, now)
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Usage{}, fmt.Errorf("filestore: begin reserve tx %s: %w", tenant, err)
	}
	defer func() { _ = tx.Rollback() }()

	usage, err := r.reserve(ctx, tx, tenant, declared, limit, now)
	if err != nil {
		// 超限必须回滚，让累加不生效；其它错误同样回滚。
		return usage, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Usage{}, fmt.Errorf("filestore: commit reserve %s: %w", tenant, err)
	}
	return usage, nil
}

// reserve 在给定事务内执行累加与判定。
func (r *UsageRepository) reserve(ctx context.Context, tx *sql.Tx, tenant string, declared, limit int64, now time.Time) (domain.Usage, error) {
	updatedAt := now.UTC()
	_, err := tx.ExecContext(ctx,
		`INSERT INTO file_tenant_usage (tenant_id, used_bytes, file_count, updated_at)
		 VALUES (?, ?, 0, ?)
		 ON DUPLICATE KEY UPDATE used_bytes = used_bytes + VALUES(used_bytes),
		                         updated_at = VALUES(updated_at)`,
		tenant, declared, updatedAt)
	if err != nil {
		return domain.Usage{}, fmt.Errorf("filestore: reserve usage of %s: %w", tenant, err)
	}

	var usage domain.Usage
	if err := tx.QueryRowContext(ctx,
		`SELECT tenant_id, used_bytes, file_count, updated_at
		   FROM file_tenant_usage WHERE tenant_id = ? FOR UPDATE`, tenant).
		Scan(&usage.TenantID, &usage.UsedBytes, &usage.FileCount, &usage.UpdatedAt); err != nil {
		return domain.Usage{}, fmt.Errorf("filestore: read reserved usage of %s: %w", tenant, err)
	}

	// 判定用「累加前」的用量：QuotaCheck 的语义是 projected = used + declared。
	previous := usage.UsedBytes - declared
	if err := domain.QuotaCheck(previous, limit, declared); err != nil {
		// 回滚由调用方完成；返回的 usage 是回滚前的实际用量（供审计）。
		return usage, err
	}
	return usage, nil
}

// Adjust 实现 domain.UsageRepository：原子应用字节与计数差额。
//
// 计数只增不减（countDelta 为 -1 的释放走 Release），但仍允许负值以
// 兼容校正路径；`GREATEST(..., 0)` 保证不会出现负数用量。
func (r *UsageRepository) Adjust(ctx context.Context, tenantID string, byteDelta, countDelta int64, now time.Time) error {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.ErrInvalidArgument
	}
	_, err := execScope(ctx, r.db).ExecContext(ctx,
		`INSERT INTO file_tenant_usage (tenant_id, used_bytes, file_count, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON DUPLICATE KEY UPDATE used_bytes = GREATEST(used_bytes + VALUES(used_bytes), 0),
		                         file_count = GREATEST(file_count + VALUES(file_count), 0),
		                         updated_at = VALUES(updated_at)`,
		tenant, maxInt64(byteDelta, 0), maxInt64(countDelta, 0), now.UTC())
	if err != nil {
		return fmt.Errorf("filestore: adjust usage of %s: %w", tenant, err)
	}
	return nil
}

// Release 实现 domain.UsageRepository：释放整个对象的字节与计数。
func (r *UsageRepository) Release(ctx context.Context, tenantID string, sizeBytes int64, now time.Time) error {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.ErrInvalidArgument
	}
	if sizeBytes <= 0 {
		return nil
	}
	_, err := execScope(ctx, r.db).ExecContext(ctx,
		`UPDATE file_tenant_usage
		    SET used_bytes = GREATEST(used_bytes - ?, 0),
		        file_count = GREATEST(file_count - 1, 0),
		        updated_at = ?
		  WHERE tenant_id = ?`, sizeBytes, now.UTC(), tenant)
	if err != nil {
		return fmt.Errorf("filestore: release usage of %s: %w", tenant, err)
	}
	return nil
}

// List 实现 domain.UsageRepository（A 端容量报表）。
func (r *UsageRepository) List(ctx context.Context, afterTenantID string, limit int) ([]domain.Usage, error) {
	if limit <= 0 {
		return []domain.Usage{}, nil
	}
	rows, err := queryScope(ctx, r.db).QueryContext(ctx,
		`SELECT tenant_id, used_bytes, file_count, updated_at
		   FROM file_tenant_usage
		  WHERE tenant_id > ?
		  ORDER BY tenant_id ASC LIMIT ?`, strings.TrimSpace(afterTenantID), limit)
	if err != nil {
		return nil, fmt.Errorf("filestore: list usage: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.Usage, 0, limit)
	for rows.Next() {
		var usage domain.Usage
		if err := rows.Scan(&usage.TenantID, &usage.UsedBytes, &usage.FileCount, &usage.UpdatedAt); err != nil {
			return nil, fmt.Errorf("filestore: scan usage: %w", err)
		}
		out = append(out, usage)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("filestore: iterate usage: %w", err)
	}
	return out, nil
}

// maxInt64 返回较大值（用于把负差额保留为合法 SQL 表达式）。
func maxInt64(value, floor int64) int64 {
	if value < floor {
		return floor
	}
	return value
}
