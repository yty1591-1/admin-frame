package storage

import (
	"context"
	"time"
)

// MinMultipartPartBytes S3 协议对分片大小的硬下限（最后一片除外）。
//
// 该值由协议规定，不是配置项：小于它会被服务端直接拒绝（EntityTooSmall）。
// 放在契约层是为了让上层（如 filestore 的配置校验）能引用同一常量，
// 避免各处硬编码 5242880。
const MinMultipartPartBytes int64 = 5 << 20

// MaxMultipartParts S3 协议对单次分片上传的分片数量上限。
const MaxMultipartParts int32 = 10000

// PostPolicyOptions 是签发 POST Policy 表单的参数。
//
// POST Policy 与 PreSigned PUT 的关键差别：Policy 能把 content-length-range
// 写进签名，使「超出大小」在**传输前**被对象存储拒绝；PresignPut 无法做到，
// 只能事后 Stat 复核。需要硬限大小的上传一律用 POST Policy。
type PostPolicyOptions struct {
	// ContentType 锁定表单的 Content-Type；空则用 application/octet-stream。
	// 该值会作为 policy condition 参与签名，客户端必须原样提交。
	ContentType string

	// MinBytes / MaxBytes 组成 content-length-range。
	// 两者都 > 0 时生效；MaxBytes <= 0 表示不限制（不推荐，等于放弃硬限）。
	MinBytes int64
	MaxBytes int64

	// Metadata 透传为对象自定义元数据。各厂商字段前缀不同（S3 为 x-amz-meta-），
	// 由驱动负责转换；键须为小写字母、数字与连字符。
	Metadata map[string]string

	// Expiry 策略有效期；<= 0 时用驱动默认值。
	Expiry time.Duration
}

// PostPolicy 是可直接用于 multipart/form-data 直传的物料。
//
// 用法固定为两步，不得再做二次加工：
//
//	fd := new FormData()
//	for k, v := range policy.Fields { fd.append(k, v) }
//	fd.append("file", blob)          // file 必须是最后一个字段
//	fetch(policy.URL, {method: "POST", body: fd})
//
// 为什么 Fields 是 map[string]string 而不是结构化字段：各厂商的表单字段名
// 与数量不同（S3 用 X-Amz-Credential，OSS 用 OSSAccessKeyId，COS 用
// q-sign-algorithm 系列），业务侧不应感知差异，因此契约只保证「原样回填」。
type PostPolicy struct {
	// URL 表单提交目标（不带 query）。
	URL string
	// Fields 全部表单字段，已含 policy / signature / key 等。
	// 值为**未 URL 编码**的原始串，调用方不得再编码。
	Fields map[string]string
	// FileField 承载文件的字段名，各厂商均为 "file"；保留字段以便将来兼容。
	FileField string
	// ExpiresAt 策略失效时间（UTC）。
	ExpiresAt time.Time
}

// PostPolicySigner 签发 POST Policy 表单；云驱动实现，memory / local 不支持。
type PostPolicySigner interface {
	SignPostPolicy(ctx context.Context, key string, opts PostPolicyOptions) (PostPolicy, error)
}

// AsPostPolicy 若 Store 支持 POST Policy 则返回（含 PrefixStore 穿透探测）。
//
// 与 AsPresigner 同构：PrefixStore 自身实现该方法（转发并改写键前缀），
// 但若内层不支持则整体视为不支持，避免「包装后假装支持」。
func AsPostPolicy(s Store) (PostPolicySigner, bool) {
	if s == nil {
		return nil, false
	}
	if p, ok := s.(*PrefixStore); ok {
		if _, ok := AsPostPolicy(p.inner); !ok {
			return nil, false
		}
		return p, true
	}
	pp, ok := s.(PostPolicySigner)
	return pp, ok
}

// PartPresigner 为单个分片签发直传 URL。
//
// 与 MultipartUploader.UploadPart 的区别：不接收 body，只返回 URL，
// 由客户端直传分片，字节不经过后端进程。
type PartPresigner interface {
	PresignUploadPart(ctx context.Context, key, uploadID string, partNumber int32, expiry time.Duration) (url string, err error)
}

// AsPartPresigner 若 Store 支持分片直传签名则返回（含 PrefixStore 穿透探测）。
func AsPartPresigner(s Store) (PartPresigner, bool) {
	if s == nil {
		return nil, false
	}
	if p, ok := s.(*PrefixStore); ok {
		if _, ok := AsPartPresigner(p.inner); !ok {
			return nil, false
		}
		return p, true
	}
	pp, ok := s.(PartPresigner)
	return pp, ok
}

// UploadedPart 是已上传分片的事实数据。
type UploadedPart struct {
	PartNumber int32
	// Size 该分片实际字节数；服务端上报，用于合并前的大小校验。
	Size int64
	ETag string
}

// PartLister 列出已上传分片。
//
// 存在的理由是 MultipartUploader 缺少它：complete 之前必须先知道各片真实大小，
// 才能判断总大小是否超限。否则只能先 Complete（对象成型、可寻址）再 Stat 后删，
// 期间超限对象短暂存在，是安全与配额的漏洞。
type PartLister interface {
	// ListParts 返回全部分片，按 PartNumber 升序，内部负责翻页取全量。
	ListParts(ctx context.Context, key, uploadID string) ([]UploadedPart, error)
}

// AsPartLister 若 Store 支持列举分片则返回（含 PrefixStore 穿透探测）。
func AsPartLister(s Store) (PartLister, bool) {
	if s == nil {
		return nil, false
	}
	if p, ok := s.(*PrefixStore); ok {
		if _, ok := AsPartLister(p.inner); !ok {
			return nil, false
		}
		return p, true
	}
	pl, ok := s.(PartLister)
	return pl, ok
}

// Copier 服务端复制对象（不经过调用方）。
//
// 用途：临时桶转正、跨桶迁移。与 Get+Put 的区别是不消耗调用方带宽，
// 且由对象存储内部完成，大对象不会被读入内存。
type Copier interface {
	Copy(ctx context.Context, srcKey, dstKey string, opts CopyOptions) (ObjectInfo, error)
}

// CopyOptions 复制选项。
type CopyOptions struct {
	// ContentType 覆盖目标对象的 Content-Type；空则沿用源对象。
	ContentType string
	// Metadata 覆盖目标元数据；nil 则沿用源对象。
	Metadata map[string]string
	// Replace 为 true 时用上面的字段整体替换源对象的元数据；
	// 为 false 时（默认）在源元数据基础上合并。
	Replace bool
}

// AsCopier 若 Store 支持服务端复制则返回（含 PrefixStore 穿透探测）。
func AsCopier(s Store) (Copier, bool) {
	if s == nil {
		return nil, false
	}
	if p, ok := s.(*PrefixStore); ok {
		if _, ok := AsCopier(p.inner); !ok {
			return nil, false
		}
		return p, true
	}
	c, ok := s.(Copier)
	return c, ok
}
