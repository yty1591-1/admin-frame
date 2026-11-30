package domain

import (
	"fmt"
	"strings"
)

// Category 是文件业务分类（docs/design/filestore/filestore.md §4.4）。
//
// 类别不是自由文本：它决定单文件上限、扩展名白名单与前端展示分组，
// 因此必须是封闭枚举。新增类别必须同时改这里、配置默认白名单
// （filestore.allowed_categories）、docs/design/filestore/filestore.md §4.4 与迁移注释。
type Category string

// 类别取值。
const (
	// CategoryAvatar 头像、图标；上限 2 MiB，仅位图。
	CategoryAvatar Category = "avatar"
	// CategoryAttachment 业务附件；上限 32 MiB。
	CategoryAttachment Category = "attachment"
	// CategoryContract 合同、协议；上限 64 MiB。
	CategoryContract Category = "contract"
	// CategoryReceipt 票据、凭证；上限 16 MiB。
	CategoryReceipt Category = "receipt"
	// CategoryExport 导出产物（写侧仅系统调用）；上限对齐全局硬上限。
	CategoryExport Category = "export"
)

// Categories 返回全部已知类别（顺序固定，供测试与文档对账）。
func Categories() []Category {
	return []Category{CategoryAvatar, CategoryAttachment, CategoryContract, CategoryReceipt, CategoryExport}
}

// ParseCategory 解析并校验类别字符串。
//
// 大小写敏感：类别是内部枚举，做大小写折叠会让「Avatar」这类拼写错误
// 静默落到错误的分支；显式拒绝更有助于前端早发现。
func ParseCategory(value string) (Category, error) {
	category := Category(strings.TrimSpace(value))
	if !category.Valid() {
		return "", fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, value)
	}
	return category, nil
}

// Valid 报告类别是否为已知枚举。
func (c Category) Valid() bool {
	for _, known := range Categories() {
		if c == known {
			return true
		}
	}
	return false
}

// String 返回类别字面量。
func (c Category) String() string { return string(c) }
