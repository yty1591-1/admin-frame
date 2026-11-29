package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// DownloadDependencies 是下载用例的依赖集合。
//
// 刻意不需要 UsageRepository：下载不改变用量，多注入一个仓储只会给
// 「下载路径顺手改配额」留口子。
type DownloadDependencies struct {
	Objects domain.ObjectRepository
	Blobs   domain.BlobStore
	Clock   domain.Clock
	Audit   audit.Emitter
	IDs     IDGenerator
	// Metrics 可选；nil 时跳过打点。
	Metrics MetricsReporter
}

// DownloadService 处理元数据读取与下载地址签发。
type DownloadService struct {
	objects domain.ObjectRepository
	blobs   domain.BlobStore
	clock   domain.Clock
	audit   *auditEmitter
	metrics MetricsReporter
	cfg     config.Config
	bucket  string
}

// NewDownloadService 构造下载用例。
func NewDownloadService(deps DownloadDependencies, opts UploadOptions) (*DownloadService, error) {
	switch {
	case deps.Objects == nil:
		return nil, apperr.Internal("filestore download service requires an object repository", nil)
	case deps.Blobs == nil:
		return nil, apperr.Internal("filestore download service requires a blob store", nil)
	case deps.Clock == nil:
		return nil, apperr.Internal("filestore download service requires a clock", nil)
	case deps.IDs == nil:
		return nil, apperr.Internal("filestore download service requires an id generator", nil)
	}
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		bucket = "default"
	}
	return &DownloadService{
		objects: deps.Objects,
		blobs:   deps.Blobs,
		clock:   deps.Clock,
		audit:   &auditEmitter{emitter: deps.Audit, ids: deps.IDs, service: opts.Service, clock: deps.Clock},
		metrics: deps.Metrics,
		cfg:     opts.Config,
		bucket:  bucket,
	}, nil
}

// DownloadURL 是一份短 TTL 下载地址。
type DownloadURL struct {
	// URL 签名地址；不得进日志与审计（SEC-05）。
	URL string
	// ExpiresAt 到期时间；前端缓存 URL 时必须同时读它。
	ExpiresAt time.Time
	// Filename 消毒后的文件名，供 Content-Disposition 使用。
	Filename string
	// ContentType 服务端判定的 MIME。
	ContentType string
	// SizeBytes 实际字节数。
	SizeBytes int64
}

// OpenURL 签发下载地址（§5.2）。
//
// 顺序铁律：**先审计后签 URL**。签名一旦下发就无法回收，若先签后审，
// 审计失败时客户端已经拿到可用地址，「审计失败即拒绝」就成了空话。
func (s *DownloadService) OpenURL(ctx context.Context, p Principal, fileID string) (DownloadURL, error) {
	principal, err := p.normalized()
	if err != nil {
		return DownloadURL{}, err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return DownloadURL{}, err
	}
	object, err := s.load(ctx, principal, fileID)
	if err != nil {
		reportDownload(s.metrics, "error")
		return DownloadURL{}, err
	}

	// 审计在签名之前：file.download 只记 file_id 与 category，不记 URL。
	if err := s.audit.emit(ctx, audit.ActionFileDownload, principal, object.FileID, map[string]string{
		"file_id":  object.FileID,
		"category": object.Category.String(),
	}); err != nil {
		reportDownload(s.metrics, "error")
		return DownloadURL{}, err
	}

	ttl := s.cfg.DownloadTTL
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	url, expiresAt, err := s.blobs.PresignGet(ctx, s.bucket, object.ObjectKey, ttl)
	if err != nil {
		reportDownload(s.metrics, "error")
		reportPresign(s.metrics, "get", "error")
		return DownloadURL{}, translate(err)
	}
	reportDownload(s.metrics, "ok")
	reportPresign(s.metrics, "get", "ok")
	return DownloadURL{
		URL:         url,
		ExpiresAt:   expiresAt.UTC(),
		Filename:    object.Filename,
		ContentType: object.ContentType,
		SizeBytes:   object.SizeBytes,
	}, nil
}

// Get 读取文件元数据（含回收站中的 deleted；不含 purged 等终态）。
func (s *DownloadService) Get(ctx context.Context, p Principal, fileID string) (domain.FileObject, error) {
	principal, err := p.normalized()
	if err != nil {
		return domain.FileObject{}, err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return domain.FileObject{}, err
	}
	return s.loadVisible(ctx, principal, fileID)
}

// load 读取对象并落实「租户 + 数据范围 + 可下载」三重判定（签发 URL 专用）。
//
// 三者任一不满足都返回 ErrNotFound（对外 40400）：区分「不存在」「不属于你」
// 「状态不可下载」会让持有读权限的账号能枚举他人文件与扫描状态（决议 3）。
func (s *DownloadService) load(ctx context.Context, p Principal, fileID string) (domain.FileObject, error) {
	object, err := s.loadVisible(ctx, p, fileID)
	if err != nil {
		return domain.FileObject{}, err
	}
	if err := object.EnsureDownloadable(p.TenantID); err != nil {
		return domain.FileObject{}, translate(err)
	}
	return object, nil
}

// loadVisible 读取对业务可见的对象（active / deleted）；不要求可下载。
func (s *DownloadService) loadVisible(ctx context.Context, p Principal, fileID string) (domain.FileObject, error) {
	id := strings.TrimSpace(fileID)
	if id == "" {
		return domain.FileObject{}, apperr.BadRequest("file id is required")
	}
	object, err := s.objects.GetByFileID(ctx, p.TenantID, id)
	if err != nil {
		return domain.FileObject{}, translate(err)
	}
	// self 范围：非 A 端主体只能读自己上传的文件。
	if !p.Admin() && !s.ownsOrShared(p, object) {
		return domain.FileObject{}, apperr.NotFound("file not found")
	}
	if !object.Visible() {
		return domain.FileObject{}, apperr.NotFound("file not found")
	}
	return object, nil
}

// ownsOrShared 判定 self 范围是否命中。
//
// v1 的「共享」语义只有一种：A 端运营上传的平台级文件（tenant_id=platform
// 或 owner=system）对同租户可见。其余情况必须 owner 相等——这条规则写死
// 在用例层而不是靠配置，是因为放宽它等于放弃 TEST-03 的 self 用例。
func (s *DownloadService) ownsOrShared(p Principal, object domain.FileObject) bool {
	if object.OwnerID == p.OwnerID {
		return true
	}
	return object.OwnerID == "system" || object.TenantID == "platform"
}

// String 返回端别字面量（便于日志与指标）。
func (d DownloadURL) String() string {
	return fmt.Sprintf("%s (%d bytes, expires %s)", d.Filename, d.SizeBytes, d.ExpiresAt.Format(time.RFC3339))
}
