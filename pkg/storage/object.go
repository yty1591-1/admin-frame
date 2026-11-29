package storage

import (
	"context"
	"io"
	"time"
)

// ObjectInfo 对象元数据（不含正文）。
type ObjectInfo struct {
	Key          string
	Size         int64
	ContentType  string
	ETag         string
	Metadata     map[string]string
	LastModified time.Time
}

// PutOptions 写入选项。
type PutOptions struct {
	ContentType string
	Metadata    map[string]string
	// MaxBytes 覆盖 Store 默认大小上限；0 表示用 Store 配置；<0 表示不限制（慎用）。
	MaxBytes int64
}

// ListOptions 列举选项。
type ListOptions struct {
	Prefix string
	// Limit 最大返回条数；≤0 表示默认 1000。
	Limit int
	// ContinuationToken 上一页 NextToken。
	ContinuationToken string
	// Delimiter 分组分隔符（通常 "/"）；非空时同层「目录」折叠为 CommonPrefixes，
	// 不再返回其下的对象。用于前端目录式浏览。
	Delimiter string
}

// ListResult 列举结果。
type ListResult struct {
	Items     []ObjectInfo
	NextToken string
	// CommonPrefixes 被 Delimiter 折叠的「目录」前缀（以 Delimiter 结尾）。
	CommonPrefixes []string
	IsTruncated    bool
}

// Store 对象存储核心接口。
type Store interface {
	Put(ctx context.Context, key string, body io.Reader, opts PutOptions) (ObjectInfo, error)
	Get(ctx context.Context, key string) (io.ReadCloser, ObjectInfo, error)
	Delete(ctx context.Context, key string) error
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	Exists(ctx context.Context, key string) (bool, error)
	List(ctx context.Context, opts ListOptions) (ListResult, error)
	Close() error
}

// Presigner 预签名 URL（浏览器直传/下载）；云驱动实现。
type Presigner interface {
	PresignPut(ctx context.Context, key string, expiry time.Duration, opts PutOptions) (string, error)
	PresignGet(ctx context.Context, key string, expiry time.Duration) (string, error)
}

// AsPresigner 若 Store 支持预签名则返回（含 PrefixStore 穿透探测）。
func AsPresigner(s Store) (Presigner, bool) {
	if s == nil {
		return nil, false
	}
	if p, ok := s.(*PrefixStore); ok {
		if _, ok := AsPresigner(p.inner); !ok {
			return nil, false
		}
		return p, true
	}
	p, ok := s.(Presigner)
	return p, ok
}
