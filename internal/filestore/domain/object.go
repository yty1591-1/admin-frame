package domain

import (
	"fmt"
	"strings"
	"time"
)

// FileObject 是文件元数据聚合（docs/design/filestore/filestore.md §3.1）。
//
// 只描述「这个对象属于谁、叫什么、多大、能不能给」；正文在对象存储里，
// 本聚合不持有任何字节。所有时间字段统一 UTC。
type FileObject struct {
	// ID 主键（雪花 ID），仅内部使用。
	ID int64
	// FileID 对外文件标识（ULID）；唯一对外暴露的 ID，不暴露对象键。
	FileID string
	// TenantID 归属租户；A 端平台级文件为 platform。
	TenantID string
	// OwnerID 上传主体；用于数据范围 self 判定。
	OwnerID string
	// Bucket 命名桶名，或 default。
	Bucket string
	// ObjectKey 完整对象键（含租户前缀），仅内部使用。
	ObjectKey string
	// Filename 消毒后的原始文件名，仅用于展示与下载头。
	Filename string
	// ContentType 服务端判定的 MIME（不采信客户端声明）。
	ContentType string
	// SizeBytes 实际字节数（Stat 结果）。
	SizeBytes int64
	// SHA256 内容摘要小写十六进制；M1 用于完整性校验，M6 用于秒传。
	SHA256 string
	// Category 业务分类。
	Category Category
	// Status 生命周期状态。
	Status Status
	// RefCount 引用计数；M1 恒为 1（M6 秒传启用后 > 1）。
	RefCount int
	// ExpiresAt 回收站到期时间；active 状态为零值。
	ExpiresAt time.Time
	// DeletedAt 软删时间；非 deleted 状态为零值。
	DeletedAt time.Time
	// CreatedAt / UpdatedAt 记录时间。
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewFileObject 构造 active 状态的文件对象（complete 成功时调用）。
//
// 关键约束：SizeBytes 只能来自服务端 Stat，SHA256 只能来自服务端流式
// 计算，两者都不接受客户端输入——客户端声明的值仅用于配额预占。
func NewFileObject(in FileObject, now time.Time) (FileObject, error) {
	out := in
	out.FileID = strings.TrimSpace(in.FileID)
	out.TenantID = strings.TrimSpace(in.TenantID)
	out.OwnerID = strings.TrimSpace(in.OwnerID)
	out.Bucket = strings.TrimSpace(in.Bucket)
	out.ObjectKey = strings.TrimSpace(in.ObjectKey)
	out.Filename = SanitizeFilename(in.Filename)
	out.SHA256 = strings.ToLower(strings.TrimSpace(in.SHA256))

	if out.FileID == "" {
		return FileObject{}, fmt.Errorf("%w: file id is required", ErrInvalidArgument)
	}
	if out.TenantID == "" {
		return FileObject{}, fmt.Errorf("%w: tenant id is required", ErrInvalidArgument)
	}
	if out.OwnerID == "" {
		return FileObject{}, fmt.Errorf("%w: owner id is required", ErrInvalidArgument)
	}
	if out.Bucket == "" {
		out.Bucket = DefaultBucket
	}
	if !out.Category.Valid() {
		return FileObject{}, fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, out.Category)
	}
	if err := ValidateObjectKey(out.ObjectKey, out.Category, out.TenantID); err != nil {
		return FileObject{}, err
	}
	if out.SizeBytes <= 0 {
		return FileObject{}, fmt.Errorf("%w: size must be positive", ErrSizeRejected)
	}
	if err := validateSHA256(out.SHA256); err != nil {
		return FileObject{}, err
	}
	if out.ContentType == "" {
		out.ContentType = ContentTypeForExtension(Extension(out.Filename))
	}
	if out.RefCount <= 0 {
		out.RefCount = 1
	}
	out.Status = StatusActive
	out.ExpiresAt = time.Time{}
	out.DeletedAt = time.Time{}
	utc := now.UTC()
	out.CreatedAt = utc
	out.UpdatedAt = utc
	return out, nil
}

// DefaultBucket 是未命名桶时的桶名。
const DefaultBucket = "default"

// validateSHA256 校验摘要为 64 位小写十六进制。
func validateSHA256(digest string) error {
	if len(digest) != 64 {
		return fmt.Errorf("%w: sha256 must be 64 hex characters", ErrInvalidArgument)
	}
	for _, r := range digest {
		switch {
		case r >= '0' && r <= '9':
		case r >= 'a' && r <= 'f':
		default:
			return fmt.Errorf("%w: sha256 must be lowercase hex", ErrInvalidArgument)
		}
	}
	return nil
}

// Validate 校验聚合自洽性（仓储写入前与读取后复核）。
func (o FileObject) Validate() error {
	if o.ID <= 0 {
		return fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	if o.FileID == "" || o.TenantID == "" || o.OwnerID == "" {
		return fmt.Errorf("%w: identity fields are required", ErrInvalidArgument)
	}
	if o.Bucket == "" {
		return fmt.Errorf("%w: bucket is required", ErrInvalidArgument)
	}
	if !o.Category.Valid() {
		return fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, o.Category)
	}
	if !o.Status.Valid() {
		return fmt.Errorf("%w: unknown status %q", ErrInvalidArgument, o.Status)
	}
	if err := ValidateObjectKey(o.ObjectKey, o.Category, o.TenantID); err != nil {
		return err
	}
	if o.SizeBytes < 0 {
		return fmt.Errorf("%w: size must not be negative", ErrInvalidArgument)
	}
	if o.RefCount <= 0 {
		return fmt.Errorf("%w: ref count must be positive", ErrInvalidArgument)
	}
	if o.CreatedAt.IsZero() || o.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: timestamps are required", ErrInvalidArgument)
	}
	return nil
}

// Visible 报告对象是否对业务可见（列表与详情可用）。
//
// quarantined / rejected / pending / purged / expired 一律不可见：
// 对外统一 40400，不泄漏文件存在性与扫描状态（ADR-0020 决议 3）。
func (o FileObject) Visible() bool {
	return o.Status == StatusActive || o.Status == StatusDeleted
}

// VisibleTo 报告指定主体能否看到该对象。
//
// 租户必须匹配（隔离边界）；self 范围由 app 层用 OwnerID 额外判定，
// 这里只做租户级判定，避免领域层依赖 authz 快照。
func (o FileObject) VisibleTo(tenantID string) bool {
	if !o.Visible() {
		return false
	}
	return o.TenantID == strings.TrimSpace(tenantID)
}

// SoftDelete 迁移到回收站；保留天数为 0 时直接到 purged（不留回收站）。
//
// 返回新的状态由调用方决定是否立刻物理删除：领域层只表达「该到哪个状态」，
// 真正的 Delete 由 app 通过 BlobStore 完成（领域层不做 IO）。
//
// trash_retention_days=0 走 `active → deleted → purged` 两步迁移：直接
// `active → purged` 不在状态机内，绕过它会削弱「所有物理删除都经过回收站
// 审计」的约束。两步迁移同样保证「删除即释放」。
func (o *FileObject) SoftDelete(now time.Time, retentionDays int) error {
	if o == nil {
		return fmt.Errorf("%w: nil file object", ErrInvalidArgument)
	}
	utc := now.UTC()
	status, err := o.Status.TransitionTo(StatusDeleted)
	if err != nil {
		return err
	}
	o.Status = status
	o.DeletedAt = utc
	o.UpdatedAt = utc

	if retentionDays <= 0 {
		purged, err := o.Status.TransitionTo(StatusPurged)
		if err != nil {
			return err
		}
		o.Status = purged
		o.ExpiresAt = time.Time{}
		return nil
	}
	o.ExpiresAt = utc.AddDate(0, 0, retentionDays)
	return nil
}

// Restore 从回收站恢复为 active。
func (o *FileObject) Restore(now time.Time) error {
	if o == nil {
		return fmt.Errorf("%w: nil file object", ErrInvalidArgument)
	}
	status, err := o.Status.TransitionTo(StatusActive)
	if err != nil {
		return err
	}
	o.Status = status
	o.DeletedAt = time.Time{}
	o.ExpiresAt = time.Time{}
	o.UpdatedAt = now.UTC()
	return nil
}

// Purge 迁移到 purged（回收站到期或租户级联处置）。
func (o *FileObject) Purge(now time.Time) error {
	if o == nil {
		return fmt.Errorf("%w: nil file object", ErrInvalidArgument)
	}
	status, err := o.Status.TransitionTo(StatusPurged)
	if err != nil {
		return err
	}
	o.Status = status
	o.ExpiresAt = time.Time{}
	o.UpdatedAt = now.UTC()
	return nil
}

// PurgeForCompliance 把任意非终态直接置 purged（法规删除专用）。
//
// 常规状态机禁止跳转，但 D-05 / ENT-15 的租户终止处置必须能跨越中间态：
// 被隔离待扫（quarantined）或被软删（deleted）的对象如果只能沿正常路径
// 迁移，租户会在 file_object 边界上永远卡住，数据反而留得更久。
//
// 本方法只由租户级联处置与运维强制清理调用，不暴露给用户端点；
// 审计上以 attrs.reason=tenant_purge 区分，便于合规复盘。
func (o *FileObject) PurgeForCompliance(now time.Time) error {
	if o == nil {
		return fmt.Errorf("%w: nil file object", ErrInvalidArgument)
	}
	if !o.Status.Valid() {
		return fmt.Errorf("%w: unknown file status %q", ErrInvalidArgument, o.Status)
	}
	if o.Status == StatusPurged {
		return nil
	}
	o.Status = StatusPurged
	o.ExpiresAt = time.Time{}
	o.DeletedAt = now.UTC()
	o.UpdatedAt = now.UTC()
	return nil
}

// MarkRejected 把扫描未通过的对象置为 rejected（M4）。
func (o *FileObject) MarkRejected(now time.Time) error {
	if o == nil {
		return fmt.Errorf("%w: nil file object", ErrInvalidArgument)
	}
	status, err := o.Status.TransitionTo(StatusRejected)
	if err != nil {
		return err
	}
	o.Status = status
	o.ExpiresAt = time.Time{}
	o.UpdatedAt = now.UTC()
	return nil
}

// Quarantine 把对象置为隔离待扫（M4）。
func (o *FileObject) Quarantine(now time.Time) error {
	if o == nil {
		return fmt.Errorf("%w: nil file object", ErrInvalidArgument)
	}
	status, err := o.Status.TransitionTo(StatusQuarantined)
	if err != nil {
		return err
	}
	o.Status = status
	o.UpdatedAt = now.UTC()
	return nil
}

// EnsureDownloadable 校验对象可签发下载地址。
//
// 不区分「不存在」「不属于你」「状态不可下载」：三者都返回 ErrNotFound，
// 由 transport 统一映射 40400（ADR-0020 决议 3）。
func (o FileObject) EnsureDownloadable(tenantID string) error {
	if !o.VisibleTo(tenantID) || !o.Status.Downloadable() {
		return fmt.Errorf("%w: file %s is not accessible", ErrNotFound, o.FileID)
	}
	return nil
}
