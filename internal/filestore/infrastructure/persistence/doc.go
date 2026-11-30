// Package persistence 是文件中心的 MySQL 仓储实现。
//
// 铁律（docs/design/filestore/filestore.md §8.2 第三层）：每条 SQL 都强制带 tenant_id 条件，
// 空租户值 fail closed（直接返回 ErrNotFound / ErrInvalidArgument），绝不
// 退化成「查全部」。跨租户读取返回 ErrNotFound 而不是 ErrForbidden，
// 对外统一 40400，避免持有读权限的账号枚举他人文件（SEC-05）。
package persistence

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/admin-frame/admin-frame/pkg/db"
)

// execer / queryer 抽象 *sql.DB 与 *sql.Tx，便于仓储在事务内外复用
// （与 internal/tenant/infrastructure/persistence 同口径）。
type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// queryScope 优先复用 context 中的事务（pkg/db.TxFromContext）。
func queryScope(ctx context.Context, sqlDB *sql.DB) queryer {
	if tx, ok := db.TxFromContext(ctx); ok {
		return tx
	}
	return sqlDB
}

// execScope 返回写执行的句柄。
func execScope(ctx context.Context, sqlDB *sql.DB) execer {
	if tx, ok := db.TxFromContext(ctx); ok {
		return tx
	}
	return sqlDB
}

// isDuplicateEntry 判定唯一键冲突（MySQL 1062）。
//
// 只按错误码判定，并保留字符串兜底：驱动升级后错误类型不变，但
// 「中间件包裹错误」的场景下 errors.As 可能失效。
func isDuplicateEntry(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	return strings.Contains(err.Error(), "Error 1062") || strings.Contains(err.Error(), "Duplicate entry")
}

// escapeLike 转义 LIKE 通配符，避免用户输入的 % / _ 改变匹配语义。
func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}

// nullTimeArg 把零值时间转为 NULL 参数（expires_at / deleted_at 为可空列）。
func nullTimeArg(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}

// timeFromNull 把 NULL 扫描结果转回零值时间。
func timeFromNull(value sql.NullTime) time.Time {
	if !value.Valid {
		return time.Time{}
	}
	return value.Time.UTC()
}
