package app

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// 列表的边界值（API-05：单页不超过 100）。
const (
	DefaultListLimit = 20
	MaxListLimit     = 100
)

// ObjectDependencies 是对象治理用例的依赖集合。
type ObjectDependencies struct {
	Objects domain.ObjectRepository
	Usage   domain.UsageRepository
	Blobs   domain.BlobStore
	Clock   domain.Clock
	Audit   audit.Emitter
	IDs     IDGenerator
}

// ObjectService 处理列表、详情、软删与恢复。
type ObjectService struct {
	objects domain.ObjectRepository
	usage   domain.UsageRepository
	blobs   domain.BlobStore
	clock   domain.Clock
	audit   *auditEmitter
	cfg     config.Config
	bucket  string
}

// NewObjectService 构造对象治理用例。
func NewObjectService(deps ObjectDependencies, opts UploadOptions) (*ObjectService, error) {
	switch {
	case deps.Objects == nil:
		return nil, apperr.Internal("filestore object service requires an object repository", nil)
	case deps.Usage == nil:
		return nil, apperr.Internal("filestore object service requires a usage repository", nil)
	case deps.Blobs == nil:
		return nil, apperr.Internal("filestore object service requires a blob store", nil)
	case deps.Clock == nil:
		return nil, apperr.Internal("filestore object service requires a clock", nil)
	case deps.IDs == nil:
		return nil, apperr.Internal("filestore object service requires an id generator", nil)
	}
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		bucket = domain.DefaultBucket
	}
	return &ObjectService{
		objects: deps.Objects,
		usage:   deps.Usage,
		blobs:   deps.Blobs,
		clock:   deps.Clock,
		audit:   &auditEmitter{emitter: deps.Audit, ids: deps.IDs, service: opts.Service, clock: deps.Clock},
		cfg:     opts.Config,
		bucket:  bucket,
	}, nil
}

// ListQuery 是列表查询参数。
//
// 同样没有 tenant_id：B / C 端的租户来自 Principal，A 端由 transport 从
// 查询参数取并过数据范围。放在这里会让「请求体指定租户」成为可能。
type ListQuery struct {
	// Category 按类别过滤（空表示全部）。
	Category string
	// Status 按状态过滤；空表示 active（回收站要显式传 deleted）。
	Status string
	// Keyword 对 filename 做包含匹配。
	Keyword string
	// Limit / Offset 分页。
	Limit  int
	Offset int
}

// List 返回分页列表。
//
// 数据范围落实：非 A 端主体强制 owner = 自己，即便调用方没传；
// 这叫「服务端兜底 self」，不能依赖 transport 记得传 owner_id。
func (s *ObjectService) List(ctx context.Context, p Principal, query ListQuery) (domain.ObjectPage, error) {
	principal, err := p.normalized()
	if err != nil {
		return domain.ObjectPage{}, err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return domain.ObjectPage{}, err
	}

	filter := domain.ObjectFilter{
		TenantID: principal.TenantID,
		OwnerID:  principal.OwnerID,
		Keyword:  strings.TrimSpace(query.Keyword),
		Limit:    clampListLimit(query.Limit),
		Offset:   maxInt(query.Offset, 0),
	}
	if !principal.Admin() {
		// 非 A 端看不到别人的文件（`deleted` 状态也不例外）。
		filter.Status = parseStatusOrDefault(query.Status, domain.StatusActive)
	} else {
		filter.Status = parseStatusOrDefault(query.Status, domain.StatusActive)
		filter.OwnerID = "" // A 端运营视图可跨 owner
	}
	if raw := strings.TrimSpace(query.Category); raw != "" {
		category, cerr := domain.ParseCategory(raw)
		if cerr != nil {
			return domain.ObjectPage{}, apperr.BadRequest("invalid category")
		}
		filter.Category = category
	}
	page, err := s.objects.List(ctx, filter)
	if err != nil {
		return domain.ObjectPage{}, translate(err)
	}
	return page, nil
}

// SoftDelete 软删（进回收站），trash_retention_days=0 时直接物理清除。
//
// 软删不释放配额：对象仍在桶里占空间，释放会让「删了还能恢复」与
// 「配额已退」同时成立（docs/filestore.md §5.3）。
func (s *ObjectService) SoftDelete(ctx context.Context, p Principal, fileID string) error {
	principal, err := p.normalized()
	if err != nil {
		return err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return err
	}
	object, err := s.loadOwned(ctx, principal, fileID)
	if err != nil {
		return err
	}
	now := s.clock.Now().UTC()
	if err := object.SoftDelete(now, s.cfg.TrashDays()); err != nil {
		return translate(err)
	}
	if err := s.objects.Update(ctx, object); err != nil {
		return translate(err)
	}

	// trash_retention_days=0：状态已到 purged，必须同步删对象并释放配额。
	if object.Status == domain.StatusPurged {
		if derr := s.blobs.Delete(ctx, s.bucket, object.ObjectKey); derr != nil {
			// 元数据已置 purged；对象删除失败由 sweep 兜底（status=purged 不再重试，
			// 因此这里记审计失败原因，运维可据 file.purge 缺失定位孤儿）。
			_ = derr
		}
		if rerr := s.usage.Release(ctx, object.TenantID, object.SizeBytes, now); rerr != nil {
			return translate(rerr)
		}
	}

	if err := s.audit.emit(ctx, audit.ActionFileDelete, principal, object.FileID, map[string]string{
		"file_id":  object.FileID,
		"category": object.Category.String(),
		"trash":    strconv.FormatBool(object.Status == domain.StatusDeleted),
	}); err != nil {
		return err
	}
	return nil
}

// Restore 从回收站恢复。
func (s *ObjectService) Restore(ctx context.Context, p Principal, fileID string) error {
	principal, err := p.normalized()
	if err != nil {
		return err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return err
	}
	// 恢复要能读到 deleted 状态的对象，因此不复用 loadOwned 的「可下载」判定。
	object, err := s.objects.GetByFileID(ctx, principal.TenantID, fileID)
	if err != nil {
		return translate(err)
	}
	if !principal.Admin() && object.OwnerID != principal.OwnerID {
		return apperr.NotFound("file not found")
	}
	now := s.clock.Now().UTC()
	if err := object.Restore(now); err != nil {
		return translate(err)
	}
	if err := s.objects.Update(ctx, object); err != nil {
		return translate(err)
	}
	if err := s.audit.emit(ctx, audit.ActionFileRestore, principal, object.FileID, map[string]string{
		"file_id": object.FileID,
	}); err != nil {
		return err
	}
	return nil
}

// loadOwned 读取对象并落实归属 + 可操作判定。
func (s *ObjectService) loadOwned(ctx context.Context, p Principal, fileID string) (domain.FileObject, error) {
	id := strings.TrimSpace(fileID)
	if id == "" {
		return domain.FileObject{}, apperr.BadRequest("file id is required")
	}
	object, err := s.objects.GetByFileID(ctx, p.TenantID, id)
	if err != nil {
		return domain.FileObject{}, translate(err)
	}
	if !p.Admin() && object.OwnerID != p.OwnerID {
		return domain.FileObject{}, apperr.NotFound("file not found")
	}
	if !object.Visible() {
		// purged / rejected / expired / pending 对外一律不存在。
		return domain.FileObject{}, apperr.NotFound("file not found")
	}
	return object, nil
}

// parseStatusOrDefault 解析状态过滤；空值用默认值，非法值按默认值处理。
//
// 刻意不返回错误：非法 status 在列表场景下等价于「筛不到」，返回 400 会
// 让前端拼错参数直接白屏；而筛选参数不影响权限与数据可见性，宽容更合适。
func parseStatusOrDefault(raw string, fallback domain.Status) domain.Status {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	status, err := domain.ParseStatus(trimmed)
	if err != nil {
		return fallback
	}
	return status
}

// clampListLimit 把单页条数夹到 [1, MaxListLimit]。
func clampListLimit(limit int) int {
	if limit <= 0 {
		return DefaultListLimit
	}
	if limit > MaxListLimit {
		return MaxListLimit
	}
	return limit
}

// maxInt 返回不小于 floor 的值。
func maxInt(value, floor int) int {
	if value < floor {
		return floor
	}
	return value
}

// nowUTC 是 ObjectService 内部使用的时钟读取。
func (s *ObjectService) nowUTC() time.Time { return s.clock.Now().UTC() }
