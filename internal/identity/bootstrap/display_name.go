package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/identity/domain"
)

// defaultRootDisplayName 根账号缺省展示名。
// 供配置台审计 actor_name 快照；不是登录主体，可明文冗余。
const defaultRootDisplayName = "根管理员"

// resolveRootDisplayName 裁剪并回退默认展示名。
func resolveRootDisplayName(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return defaultRootDisplayName
	}
	if utf8.RuneCountInString(trimmed) <= domain.MaxDisplayNameLen {
		return trimmed
	}
	return string([]rune(trimmed)[:domain.MaxDisplayNameLen])
}

// EnsureRootDisplayName 在根账号展示名为空时幂等补齐。
// 已有非空昵称不覆盖；name 为空时使用默认「根管理员」。
// 返回 updated 表示本次是否写库。
func EnsureRootDisplayName(ctx context.Context, sqlDB *sql.DB, name string) (bool, error) {
	if sqlDB == nil {
		return false, errors.New("bootstrap: nil *sql.DB")
	}
	display := resolveRootDisplayName(name)
	now := time.Now().UTC()
	res, err := sqlDB.ExecContext(ctx, `UPDATE identity_account
		SET display_name = ?, updated_at = ?
		WHERE is_root = 1 AND deleted_at IS NULL
		  AND (display_name IS NULL OR TRIM(display_name) = '')`,
		display, now)
	if err != nil {
		return false, fmt.Errorf("bootstrap: fill root display_name: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("bootstrap: root display_name rows: %w", err)
	}
	return affected > 0, nil
}
