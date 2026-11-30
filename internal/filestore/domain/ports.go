package domain

import (
	"context"
	"io"
	"time"
)

// 端口定义（docs/design/filestore/filestore.md §2.1）。
//
// 本包只声明接口，实现落在 infrastructure/（MySQL 仓储、pkg/storage 适配）。
// app 层只依赖这里的接口，因此可以在没有 MySQL 与对象存储的情况下测试
// 全部用例逻辑（TEST-02），也保证 transport 不会拖入基础设施依赖。

// Clock 是时钟端口。所有业务时间都从这里取，测试可注入固定时钟。
type Clock interface {
	Now() time.Time
}

// ObjectFilter 是文件列表的过滤条件。
type ObjectFilter struct {
	// TenantID 归属租户（必填，空值由 app 层拒绝）。
	TenantID string
	// OwnerID 非空时只返回该主体上传的对象（self 数据范围）。
	OwnerID string
	// Category 非空时按类别过滤。
	Category Category
	// Status 非空时按状态过滤；空值默认只返回 active。
	Status Status
	// Keyword 对 filename 做大小写不敏感包含匹配。
	Keyword string
	// Limit 每页条数（app 层保证 ≤ 100）。
	Limit int
	// Offset 偏移（0-based）。
	Offset int
}

// ObjectPage 是分页结果。
type ObjectPage struct {
	// Items 当前页对象。
	Items []FileObject
	// Total 满足过滤条件的总条数（不受分页限制）。
	Total int
}

// ObjectRepository 是文件对象仓储。
//
// 所有方法都必须带 tenant 过滤：跨租户读取不是「查全量再过滤」，
// 而是查询条件本身就不允许越界（docs/design/filestore/filestore.md §8.2 第三层）。
type ObjectRepository interface {
	// Create 写入新对象；file_id 或 (bucket, object_key) 冲突返回 ErrConflict。
	Create(ctx context.Context, object FileObject) error
	// Update 按 file_id + tenant_id 更新状态与时间戳；不存在返回 ErrNotFound。
	Update(ctx context.Context, object FileObject) error
	// GetByFileID 按对外标识读取；不存在或租户不符返回 ErrNotFound。
	GetByFileID(ctx context.Context, tenantID, fileID string) (FileObject, error)
	// List 分页查询。
	List(ctx context.Context, filter ObjectFilter) (ObjectPage, error)
	// ListByTenant 按 (tenant_id, id) 游标分页，供租户级联处置遍历。
	ListByTenant(ctx context.Context, tenantID string, afterID int64, limit int) ([]FileObject, error)
	// ListTrashExpired 列出回收站到期对象（status=deleted 且 expires_at < before）。
	ListTrashExpired(ctx context.Context, before time.Time, limit int) ([]FileObject, error)
	// CountByStatus 统计某租户某状态的对象数（A 端 usage 报表用，不含 file_id）。
	CountByStatus(ctx context.Context, tenantID string, status Status) (int64, error)
}

// TicketRepository 是直传票据仓储（短生命周期，由 sweep 清理）。
type TicketRepository interface {
	// Create 写入 pending 票据。
	Create(ctx context.Context, ticket UploadTicket) error
	// GetByTicketID 按票据标识读取；不存在或租户不符返回 ErrNotFound。
	GetByTicketID(ctx context.Context, tenantID, ticketID string) (UploadTicket, error)
	// Update 更新票据状态。
	Update(ctx context.Context, ticket UploadTicket) error
	// ListExpired 列出待清理的过期票据（status=pending 且 expires_at < now）。
	ListExpired(ctx context.Context, now time.Time, limit int) ([]UploadTicket, error)
	// CountPending 统计待完成票据数（指标 filestore_pending_tickets）。
	CountPending(ctx context.Context) (int64, error)
}

// UsageRepository 是租户用量仓储。
//
// Reserve / Adjust 必须是单条原子 SQL：并发签票据时「读-改-写」会集体
// 穿透限额（docs/design/filestore/filestore.md §6.2）。内存实现用互斥锁表达同样的原子性。
type UsageRepository interface {
	// Get 读取用量；行不存在时返回零值用量而非错误（新租户尚未上传）。
	Get(ctx context.Context, tenantID string) (Usage, error)
	// Reserve 原子累加 declared 并在同一事务内回读判定是否超限。
	//
	// limit 为 QuotaUnlimited 时跳过判定。超限必须**回滚**累加后返回
	// ErrQuotaExceeded，返回的 used 为回滚前的实际用量（供审计与指标）。
	Reserve(ctx context.Context, tenantID string, declared, limit int64, now time.Time) (Usage, error)
	// Adjust 原子应用字节与计数差额（complete 校正用）。
	Adjust(ctx context.Context, tenantID string, byteDelta, countDelta int64, now time.Time) error
	// Release 原子释放整个对象的字节与计数（purge / rejected / expired）。
	Release(ctx context.Context, tenantID string, sizeBytes int64, now time.Time) error
	// List 按 tenant_id 游标分页，供 A 端容量报表。
	List(ctx context.Context, afterTenantID string, limit int) ([]Usage, error)
}

// BlobInfo 是对象存储返回的元数据（不含正文）。
type BlobInfo struct {
	// Size 实际字节数（Stat 结果，唯一可信来源）。
	Size int64
	// ContentType 存储侧 Content-Type。
	ContentType string
	// ETag 实体标签（分片 complete 后用于定位）。
	ETag string
}

// PostPolicyRequest 是签发 POST Policy 表单的参数。
type PostPolicyRequest struct {
	// Bucket 命名桶。
	Bucket string
	// Key 对象键。
	Key string
	// ContentType 锁定的 MIME；作为 policy condition 参与签名。
	ContentType string
	// MinBytes / MaxBytes 组成 content-length-range（传输前硬限）。
	MinBytes int64
	MaxBytes int64
	// Expiry 策略有效期。
	Expiry time.Duration
}

// PostPolicyForm 是可直接塞进 FormData 的表单物料。
//
// Fields 的键名与数量各厂商不同（S3 用 x-amz-*，OSS 用 OSSAccessKeyId，
// COS 用 q-* 系列），业务侧只做「原样回填」，不感知差异。
type PostPolicyForm struct {
	// URL 表单提交目标（不带 query）。
	URL string
	// Fields 全部表单字段（值未 URL 编码）。
	Fields map[string]string
	// ExpiresAt 策略失效时间。
	ExpiresAt time.Time
}

// UploadedPart 是已上传分片的事实数据。
type UploadedPart struct {
	PartNumber int32
	Size       int64
	ETag       string
}

// BlobStore 是对象存储端口（适配 pkg/storage.Store）。
//
// 只暴露本域需要的能力：本域不做 bucket 生命周期管理，也不做服务端
// 复制（M2 才有「临时桶转正」需求），因此不在这里预留。
type BlobStore interface {
	// Stat 读取对象元数据；不存在返回 ErrNotFound。
	Stat(ctx context.Context, bucket, key string) (BlobInfo, error)
	// OpenHead 读取对象头部最多 n 字节，用于魔数校验。
	OpenHead(ctx context.Context, bucket, key string, n int) ([]byte, error)
	// Open 打开对象全文流，供 complete 阶段流式计算 SHA-256。
	//
	// 独立于 OpenHead 是因为两者失败语义不同：魔数只读 8 字节，读不到就是
	// 对象缺失；而摘要必须读全量，中断要能区分「对象缺失」与「传输错误」
	// （后者可重试，前者要释放预占）。
	Open(ctx context.Context, bucket, key string) (io.ReadCloser, BlobInfo, error)
	// Delete 删除对象；对象不存在视为成功（幂等）。
	Delete(ctx context.Context, bucket, key string) error
	// PresignGet 签发下载地址，返回 URL 与到期时间。
	PresignGet(ctx context.Context, bucket, key string, ttl time.Duration) (string, time.Time, error)
	// SignPostPolicy 签发单次直传表单；驱动不支持时返回 ErrStorageUnavailable。
	SignPostPolicy(ctx context.Context, req PostPolicyRequest) (PostPolicyForm, error)
	// CreateMultipart 创建分片会话。
	CreateMultipart(ctx context.Context, bucket, key, contentType string) (uploadID string, err error)
	// PresignUploadPart 为单个分片签发直传 URL。
	PresignUploadPart(ctx context.Context, bucket, key, uploadID string, partNumber int32, ttl time.Duration) (string, error)
	// ListParts 列出全部分片的实际大小（合并前硬校验的依据）。
	ListParts(ctx context.Context, bucket, key, uploadID string) ([]UploadedPart, error)
	// CompleteMultipart 合并分片。
	CompleteMultipart(ctx context.Context, bucket, key, uploadID string, parts []CompletedPart) (BlobInfo, error)
	// AbortMultipart 终止分片会话（幂等）。
	AbortMultipart(ctx context.Context, bucket, key, uploadID string) error
}

// CompletedPart 是合并分片的输入。
type CompletedPart struct {
	PartNumber int32
	ETag       string
}

// QuotaPort 是配额上限读取端口（由租户域的 QuotaEnforcer 实现）。
//
// 只读上限，不推进用量：用量推进必须走 UsageRepository 的事务路径，
// 不能走 QuotaEnforcer 的 fail-open 缓存——否则 Redis 故障会让配额失效。
type QuotaPort interface {
	// Limit 返回租户在某资源上的上限；未配置时返回 QuotaUnlimited。
	Limit(ctx context.Context, tenantID, resource string) int64
}

// PurgeReason 是物理删除的原因（审计 attrs.reason）。
type PurgeReason string

// 物理删除原因取值。
const (
	// PurgeReasonSweep sweep 任务清理（票据超时 / 回收站到期）。
	PurgeReasonSweep PurgeReason = "sweep"
	// PurgeReasonTenantPurge 租户级联处置（D-05 / ENT-15）。
	PurgeReasonTenantPurge PurgeReason = "tenant_purge"
	// PurgeReasonRejected 内容扫描拒绝（M4）。
	PurgeReasonRejected PurgeReason = "rejected"
)

// String 返回原因字面量。
func (r PurgeReason) String() string { return string(r) }

// SystemClock 是默认时钟实现。
type SystemClock struct{}

// Now 返回当前 UTC 时间。
func (SystemClock) Now() time.Time { return time.Now().UTC() }
