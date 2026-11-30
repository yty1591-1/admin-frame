package domain

import (
	"fmt"
	"strings"
	"time"
)

// TicketStatus 是直传票据的生命周期（docs/design/filestore/filestore.md §3.3）。
//
// 与文件对象的 Status 刻意分开：票据是短生命周期（分钟级）的临时数据，
// 状态集合与对象完全不同（completed 不等于 active），混用会让
// 「票据已完成但对象未登记」这类窗口无法表达。
type TicketStatus string

// 票据状态取值。
const (
	// TicketPending 已签票据，等待客户端直传与 complete。
	TicketPending TicketStatus = "pending"
	// TicketCompleted complete 成功，对象已登记。
	TicketCompleted TicketStatus = "completed"
	// TicketExpired 票据超时，预占已释放。
	TicketExpired TicketStatus = "expired"
	// TicketAborted 客户端主动放弃，预占已释放。
	TicketAborted TicketStatus = "aborted"
)

// Valid 报告票据状态是否为已知枚举。
func (s TicketStatus) Valid() bool {
	switch s {
	case TicketPending, TicketCompleted, TicketExpired, TicketAborted:
		return true
	default:
		return false
	}
}

// CanTransitionTo 报告票据状态迁移是否合法。
//
// completed / expired / aborted 都是终态：重复 complete 由 app 层
// 按「幂等返回已登记对象」处理，而不是允许状态回退。
func (s TicketStatus) CanTransitionTo(next TicketStatus) bool {
	switch s {
	case TicketPending:
		return next == TicketCompleted || next == TicketExpired || next == TicketAborted
	default:
		return false
	}
}

// TransitionTo 执行票据状态迁移；非法迁移返回 ErrConflict。
func (s TicketStatus) TransitionTo(next TicketStatus) (TicketStatus, error) {
	if !s.CanTransitionTo(next) {
		return s, fmt.Errorf("%w: cannot move ticket from %s to %s", ErrConflict, s, next)
	}
	return next, nil
}

// String 返回票据状态字面量。
func (s TicketStatus) String() string { return string(s) }

// ParseTicketStatus 解析票据状态字符串（仓储读取用）。
func ParseTicketStatus(value string) (TicketStatus, error) {
	status := TicketStatus(strings.TrimSpace(value))
	if !status.Valid() {
		return "", fmt.Errorf("%w: unknown ticket status %q", ErrInvalidArgument, value)
	}
	return status, nil
}

// UploadTicket 是直传会话聚合（docs/design/filestore/filestore.md §3.3）。
//
// 票据与对象分表：票据高频写入、可被 sweep 批量清理；对象长生命周期、
// 需要业务索引。合表会让 file_object 承担大量无意义的历史行。
type UploadTicket struct {
	// ID 主键（雪花 ID）。
	ID int64
	// TicketID 票据标识（ULID）。
	TicketID string
	// TenantID / OwnerID 归属。
	TenantID string
	OwnerID  string
	// Bucket / ObjectKey 预生成的写入目标。
	Bucket    string
	ObjectKey string
	// FileID 预生成的对象标识；complete 时写入 file_object.file_id。
	FileID string
	// Filename 消毒后的声明文件名。
	Filename string
	// ContentType 服务端按扩展名判定的 MIME。
	ContentType string
	// Category 业务分类。
	Category Category
	// DeclaredSize 客户端声明大小；配额预占依据；决定 Mode。
	DeclaredSize int64
	// Mode 传输路径。
	Mode Mode
	// UploadID 仅 multipart：CreateMultipart 返回的会话 ID。
	UploadID string
	// PartCount 仅 multipart：预分配分片数。
	PartCount int
	// Status 票据状态。
	Status TicketStatus
	// ExpiresAt 票据过期时间（ticket_ttl / multipart_ttl）。
	ExpiresAt time.Time
	// CreatedAt / UpdatedAt 记录时间。
	CreatedAt time.Time
	UpdatedAt time.Time
}

// NewUploadTicket 构造 pending 票据。
func NewUploadTicket(in UploadTicket, now time.Time) (UploadTicket, error) {
	out := in
	out.TicketID = strings.TrimSpace(in.TicketID)
	out.FileID = strings.TrimSpace(in.FileID)
	out.TenantID = strings.TrimSpace(in.TenantID)
	out.OwnerID = strings.TrimSpace(in.OwnerID)
	out.Bucket = strings.TrimSpace(in.Bucket)
	out.ObjectKey = strings.TrimSpace(in.ObjectKey)
	out.Filename = SanitizeFilename(in.Filename)

	if out.TicketID == "" || out.FileID == "" {
		return UploadTicket{}, fmt.Errorf("%w: ticket id and file id are required", ErrInvalidArgument)
	}
	if out.TenantID == "" || out.OwnerID == "" {
		return UploadTicket{}, fmt.Errorf("%w: tenant id and owner id are required", ErrInvalidArgument)
	}
	if out.Bucket == "" {
		out.Bucket = DefaultBucket
	}
	if !out.Category.Valid() {
		return UploadTicket{}, fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, out.Category)
	}
	if err := ValidateObjectKey(out.ObjectKey, out.Category, out.TenantID); err != nil {
		return UploadTicket{}, err
	}
	if out.DeclaredSize <= 0 {
		return UploadTicket{}, fmt.Errorf("%w: declared size must be positive", ErrSizeRejected)
	}
	if !out.Mode.Valid() {
		return UploadTicket{}, fmt.Errorf("%w: unknown upload mode %q", ErrInvalidArgument, out.Mode)
	}
	if out.Mode == ModeMultipart {
		if out.UploadID == "" {
			return UploadTicket{}, fmt.Errorf("%w: multipart ticket requires upload id", ErrInvalidArgument)
		}
		if out.PartCount <= 0 {
			return UploadTicket{}, fmt.Errorf("%w: multipart ticket requires a positive part count", ErrInvalidArgument)
		}
	}
	if out.ExpiresAt.IsZero() {
		return UploadTicket{}, fmt.Errorf("%w: expiry is required", ErrInvalidArgument)
	}
	out.Status = TicketPending
	utc := now.UTC()
	out.CreatedAt = utc
	out.UpdatedAt = utc
	out.ExpiresAt = out.ExpiresAt.UTC()
	return out, nil
}

// Validate 校验票据自洽性。
func (t UploadTicket) Validate() error {
	if t.ID <= 0 {
		return fmt.Errorf("%w: id is required", ErrInvalidArgument)
	}
	if t.TicketID == "" || t.FileID == "" || t.TenantID == "" || t.OwnerID == "" {
		return fmt.Errorf("%w: identity fields are required", ErrInvalidArgument)
	}
	if !t.Category.Valid() {
		return fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, t.Category)
	}
	if !t.Mode.Valid() {
		return fmt.Errorf("%w: unknown upload mode %q", ErrInvalidArgument, t.Mode)
	}
	if !t.Status.Valid() {
		return fmt.Errorf("%w: unknown ticket status %q", ErrInvalidArgument, t.Status)
	}
	if err := ValidateObjectKey(t.ObjectKey, t.Category, t.TenantID); err != nil {
		return err
	}
	if t.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: expiry is required", ErrInvalidArgument)
	}
	return nil
}

// Expired 报告票据是否已过有效期。
func (t UploadTicket) Expired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && !now.UTC().Before(t.ExpiresAt)
}

// Usable 报告票据能否用于 complete：必须 pending 且未过期。
//
// 过期但未 sweep 的票据仍会被拒绝：等 sweep 释放预占意味着「预占已被
// 释放后又推进用量」，账会错。
func (t UploadTicket) Usable(now time.Time) bool {
	return t.Status == TicketPending && !t.Expired(now)
}

// EnsureOwnedBy 校验票据归属；不匹配返回 ErrNotFound（统一 40400）。
func (t UploadTicket) EnsureOwnedBy(tenantID string) error {
	if t.TenantID != strings.TrimSpace(tenantID) {
		return fmt.Errorf("%w: ticket %s is not accessible", ErrNotFound, t.TicketID)
	}
	return nil
}

// Complete 迁移到 completed。
func (t *UploadTicket) Complete(now time.Time) error {
	if t == nil {
		return fmt.Errorf("%w: nil ticket", ErrInvalidArgument)
	}
	status, err := t.Status.TransitionTo(TicketCompleted)
	if err != nil {
		return err
	}
	t.Status = status
	t.UpdatedAt = now.UTC()
	return nil
}

// Abort 迁移到 aborted（客户端主动放弃）。
func (t *UploadTicket) Abort(now time.Time) error {
	if t == nil {
		return fmt.Errorf("%w: nil ticket", ErrInvalidArgument)
	}
	status, err := t.Status.TransitionTo(TicketAborted)
	if err != nil {
		return err
	}
	t.Status = status
	t.UpdatedAt = now.UTC()
	return nil
}

// Expire 迁移到 expired（sweep 超时清理）。
func (t *UploadTicket) Expire(now time.Time) error {
	if t == nil {
		return fmt.Errorf("%w: nil ticket", ErrInvalidArgument)
	}
	status, err := t.Status.TransitionTo(TicketExpired)
	if err != nil {
		return err
	}
	t.Status = status
	t.UpdatedAt = now.UTC()
	return nil
}
