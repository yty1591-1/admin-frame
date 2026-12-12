package configcenterruntime

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
)

// accountDisplayNamer 按账号主键读取展示名。只查 display_name，不读取登录主体。
type accountDisplayNamer struct {
	db *sql.DB
}

// DisplayName 返回账号昵称。主体不是数字账号 ID，或账号不存在时返回空串。
func (n accountDisplayNamer) DisplayName(ctx context.Context, subjectID string) (string, error) {
	if n.db == nil {
		return "", nil
	}
	id, err := strconv.ParseInt(strings.TrimSpace(subjectID), 10, 64)
	if err != nil || id <= 0 {
		return "", nil
	}
	var name string
	err = n.db.QueryRowContext(ctx,
		`SELECT display_name FROM identity_account WHERE id = ?`, id).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(name), nil
}
