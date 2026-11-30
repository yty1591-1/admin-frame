package domain

import (
	"fmt"
	"strings"

	storagepkg "github.com/admin-frame/admin-frame/pkg/storage"
)

// 对象键规范（docs/design/filestore/filestore.md §4.1）：
//
//	{env}/{category}/{tenant_id}/{yyyy}/{mm}/{file_id}.{ext}
//
// env 段由 storage.WithPrefix 统一注入，本域不重复拼接。键的每一段都由
// 服务端生成，客户端**不得**提供任何键片段：前端传什么键就签什么键，
// 等于没有越权防护（ADR-0020 背景第 1 条）。

// KeyParts 是构造对象键的全部输入。
type KeyParts struct {
	// Category 业务类别（决定键内分组）。
	Category Category
	// TenantID 归属租户，必须来自 Principal，绝不采信请求体。
	TenantID string
	// FileID 服务端生成的 ULID（不可枚举、天然去重）。
	FileID string
	// Extension 小写扩展名（含点）；空串表示无扩展名。
	Extension string
	// CreatedAt 服务端时钟；决定 yyyy / mm 段。
	YearMonth string
}

// KeyPrefix 返回某租户在某个类别下的键前缀（{category}/{tenant_id}/）。
//
// sweep 与运维对账按前缀列举；返回前缀不含 env 段，因为 env 由
// PrefixStore 在物理访问时注入。
func KeyPrefix(category Category, tenantID string) (string, error) {
	if !category.Valid() {
		return "", fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, category)
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return "", fmt.Errorf("%w: tenant id is required", ErrInvalidArgument)
	}
	return string(category) + "/" + tenant + "/", nil
}

// BuildObjectKey 构造完整对象键（不含 env 前缀）。
//
// 所有段都经 storage.Join 校验：它拒绝 "/"、"\"、".." 与控制字符，
// 是本域最后一道兜底（客户端文件名不入键，因此正常情况下不会触发）。
func BuildObjectKey(parts KeyParts) (string, error) {
	if !parts.Category.Valid() {
		return "", fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, parts.Category)
	}
	tenant := strings.TrimSpace(parts.TenantID)
	if tenant == "" {
		return "", fmt.Errorf("%w: tenant id is required", ErrInvalidArgument)
	}
	fileID := strings.TrimSpace(parts.FileID)
	if fileID == "" {
		return "", fmt.Errorf("%w: file id is required", ErrInvalidArgument)
	}
	yearMonth := strings.TrimSpace(parts.YearMonth)
	if len(yearMonth) != len("2006/01") || yearMonth[4] != '/' {
		return "", fmt.Errorf("%w: year-month must be formatted as yyyy/mm, got %q",
			ErrInvalidArgument, parts.YearMonth)
	}
	name := fileID
	if ext := strings.ToLower(strings.TrimSpace(parts.Extension)); ext != "" {
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		if len(ext) > MaxExtensionLength {
			return "", fmt.Errorf("%w: extension %q is too long", ErrInvalidArgument, ext)
		}
		name += ext
	}
	key, err := storagepkg.Join(
		string(parts.Category),
		tenant,
		yearMonth[:4],
		yearMonth[5:],
		name,
	)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	return key, nil
}

// ValidateObjectKey 校验键合法且不含客户端可注入片段。
//
// 除 storage.ValidateKey 的结构校验外，额外要求键以 {category}/{tenant}/
// 开头：仓储读到一行时用它复核「键与元数据一致」，避免数据被篡改后
// 仍然按合法对象下载（纵深防御）。
func ValidateObjectKey(key string, category Category, tenantID string) error {
	if err := storagepkg.ValidateKey(key); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidArgument, err)
	}
	prefix := string(category) + "/" + strings.TrimSpace(tenantID) + "/"
	if !strings.HasPrefix(key, prefix) {
		return fmt.Errorf("%w: object key does not belong to %s/%s",
			ErrInvalidArgument, category, tenantID)
	}
	return nil
}
