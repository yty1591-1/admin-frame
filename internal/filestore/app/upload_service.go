package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	storagepkg "github.com/admin-frame/admin-frame/pkg/storage"
)

// UploadDependencies 是上传用例的依赖集合。
type UploadDependencies struct {
	Objects domain.ObjectRepository
	Tickets domain.TicketRepository
	Usage   domain.UsageRepository
	Blobs   domain.BlobStore
	Quota   domain.QuotaPort
	Clock   domain.Clock
	Audit   audit.Emitter
	IDs     IDGenerator
	// Metrics 可选；nil 时跳过打点（单测 / 最小形态）。
	Metrics MetricsReporter
}

// UploadService 处理票据签发、确认上传与放弃。
type UploadService struct {
	objects   domain.ObjectRepository
	tickets   domain.TicketRepository
	usage     domain.UsageRepository
	blobs     domain.BlobStore
	quota     domain.QuotaPort
	clock     domain.Clock
	audit     *auditEmitter
	ids       IDGenerator
	metrics   MetricsReporter
	cfg       config.Config
	bucket    string
	service   string
	newFileID func(time.Time) (string, error)
}

// UploadOptions 是构造参数。
type UploadOptions struct {
	// Config 域配置（决定大小上限、TTL、类别白名单）。
	Config config.Config
	// Bucket 生效的桶名（装配期已由 config.EffectiveBucket 解析）。
	Bucket string
	// Service 服务名，写入审计事件。
	Service string
}

// NewUploadService 构造上传用例；依赖缺一即拒绝（装配期 fail-fast）。
func NewUploadService(deps UploadDependencies, opts UploadOptions) (*UploadService, error) {
	switch {
	case deps.Objects == nil:
		return nil, apperr.Internal("filestore upload service requires an object repository", nil)
	case deps.Tickets == nil:
		return nil, apperr.Internal("filestore upload service requires a ticket repository", nil)
	case deps.Usage == nil:
		return nil, apperr.Internal("filestore upload service requires a usage repository", nil)
	case deps.Blobs == nil:
		return nil, apperr.Internal("filestore upload service requires a blob store", nil)
	case deps.Clock == nil:
		return nil, apperr.Internal("filestore upload service requires a clock", nil)
	case deps.IDs == nil:
		return nil, apperr.Internal("filestore upload service requires an id generator", nil)
	}
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		bucket = domain.DefaultBucket
	}
	return &UploadService{
		objects:   deps.Objects,
		tickets:   deps.Tickets,
		usage:     deps.Usage,
		blobs:     deps.Blobs,
		quota:     deps.Quota,
		metrics:   deps.Metrics,
		clock:     deps.Clock,
		audit:     &auditEmitter{emitter: deps.Audit, ids: deps.IDs, service: opts.Service, clock: deps.Clock},
		ids:       deps.IDs,
		cfg:       opts.Config,
		bucket:    bucket,
		service:   opts.Service,
		newFileID: newULID,
	}, nil
}

// CreateTicketRequest 是申请直传票据的输入。
//
// 刻意的字段设计：没有 tenant_id / bucket / object_key —— 三者都由服务端
// 决定。请求体里出现它们只能是客户端越权尝试（docs/design/filestore/filestore.md §4.1）。
type CreateTicketRequest struct {
	// Category 业务类别。
	Category string
	// Filename 客户端声明的文件名（仅用于取扩展名与展示，绝不入键）。
	Filename string
	// SizeBytes 客户端声明的字节数。
	SizeBytes int64
	// ContentType 客户端声明的 MIME；仅透传给 POST Policy 作条件锁定，
	// 最终 MIME 由服务端按扩展名判定。保留该字段是为了让厂商签名
	// 「Content-Type 必须等于 X」的条件与前端实际上传值一致。
	ContentType string
}

// TicketResult 是票据签发结果。
//
// Single / Multipart 二选一（由 mode 决定），单次路径带 POST Policy 表单，
// 分片路径带 upload_id 与逐片 URL。
type TicketResult struct {
	TicketID  string
	FileID    string
	Mode      domain.Mode
	ExpiresAt time.Time
	Category  domain.Category
	// Form 仅 mode=single：POST Policy 表单物料。
	Form *domain.PostPolicyForm
	// UploadID / PartSize / PartCount / PartURLs 仅 mode=multipart。
	UploadID  string
	PartSize  int64
	PartCount int
	PartURLs  []string
}

// CreateTicket 签发直传票据（docs/design/filestore/filestore.md §5.1 第 ① 步）。
//
// 顺序不可调换：校验 → 配额预占 → 签名 → 落票据。若先落票据再预占，
// 配额拒绝时会留下无法使用的票据行；若先签名再预占，超限请求会白签
// 一份可用表单（Policy 有效期内客户端仍可上传，绕过配额）。
func (s *UploadService) CreateTicket(ctx context.Context, p Principal, req CreateTicketRequest) (TicketResult, error) {
	principal, err := p.normalized()
	if err != nil {
		return TicketResult{}, err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return TicketResult{}, err
	}
	now := s.clock.Now().UTC()

	category, filename, ext, err := s.validateRequest(req)
	if err != nil {
		s.emitRejected(ctx, principal, auditReasonFor(err), "", 0)
		return TicketResult{}, translate(err)
	}

	mode, err := s.selectMode(req.SizeBytes)
	if err != nil {
		s.emitRejected(ctx, principal, "size", "", req.SizeBytes)
		return TicketResult{}, translate(err)
	}

	// 配额预占：先占后签，超限直接拒绝且不产生票据。
	limit := s.quotaLimit(ctx, principal.TenantID)
	if usage, rerr := s.usage.Reserve(ctx, principal.TenantID, req.SizeBytes, limit, now); rerr != nil {
		if !errors.Is(rerr, domain.ErrQuotaExceeded) {
			return TicketResult{}, translate(rerr)
		}
		s.emitQuotaRejected(ctx, principal, req.SizeBytes, usage.UsedBytes)
		reportQuotaRejected(s.metrics)
		// 关闭配额强制时只统计不拒绝（灰度 / 排障）：保留累加，继续签票。
		if s.cfg.QuotaIsEnforced() {
			return TicketResult{}, translate(rerr)
		}
		// 关闭强制时 Reserve 会回滚累加，这里补记用量——「只统计不拒绝」
		// 的前提是统计准确，否则灰度期间看不到真实趋势。
		if aerr := s.usage.Adjust(ctx, principal.TenantID, req.SizeBytes, 0, now); aerr != nil {
			return TicketResult{}, translate(aerr)
		}
	}
	fileID, err := s.newFileID(now)
	if err != nil {
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, apperr.Internal("generate file id failed", err)
	}
	ticketID, err := s.newFileID(now)
	if err != nil {
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, apperr.Internal("generate ticket id failed", err)
	}
	objectKey, err := domain.BuildObjectKey(domain.KeyParts{
		Category:  category,
		TenantID:  principal.TenantID,
		FileID:    fileID,
		Extension: ext,
		YearMonth: now.Format("2006/01"),
	})
	if err != nil {
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, translate(err)
	}

	result := TicketResult{
		TicketID:  ticketID,
		FileID:    fileID,
		Mode:      mode,
		Category:  category,
		ExpiresAt: now.Add(s.ttlFor(mode)),
	}

	ticket := domain.UploadTicket{
		ID:           0,
		TicketID:     ticketID,
		FileID:       fileID,
		TenantID:     principal.TenantID,
		OwnerID:      principal.OwnerID,
		Bucket:       s.bucket,
		ObjectKey:    objectKey,
		Filename:     filename,
		ContentType:  domain.ContentTypeForExtension(ext),
		Category:     category,
		DeclaredSize: req.SizeBytes,
		Mode:         mode,
		ExpiresAt:    result.ExpiresAt,
	}

	switch mode {
	case domain.ModeSingle:
		form, ferr := s.signSingle(ctx, objectKey, ticket.ContentType, req.SizeBytes, category)
		if ferr != nil {
			s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
			return TicketResult{}, ferr
		}
		result.Form = &form
	case domain.ModeMultipart:
		uploadID, partCount, urls, merr := s.signMultipart(ctx, objectKey, ticket.ContentType, req.SizeBytes, result.ExpiresAt)
		if merr != nil {
			s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
			return TicketResult{}, merr
		}
		ticket.UploadID = uploadID
		ticket.PartCount = partCount
		result.UploadID = uploadID
		result.PartCount = partCount
		result.PartSize = s.cfg.PartSizeBytes
		result.PartURLs = urls
	default:
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, apperr.BadRequest("unsupported upload mode")
	}

	persisted, err := domain.NewUploadTicket(ticket, now)
	if err != nil {
		// 签名已成功，必须终止分片会话避免留下无主会话。
		if mode == domain.ModeMultipart {
			_ = s.blobs.AbortMultipart(ctx, s.bucket, objectKey, ticket.UploadID)
		}
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, translate(err)
	}
	// 主键由 ID 生成器分配：仓储的 Validate 要求 ID > 0，且 MySQL 主键
	// 需要显式写入（表没有 AUTO_INCREMENT）。
	if persisted.ID, err = s.ids.Next(); err != nil {
		if mode == domain.ModeMultipart {
			_ = s.blobs.AbortMultipart(ctx, s.bucket, objectKey, ticket.UploadID)
		}
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, apperr.Internal("generate ticket id failed", err)
	}
	if err := s.tickets.Create(ctx, persisted); err != nil {
		if mode == domain.ModeMultipart {
			_ = s.blobs.AbortMultipart(ctx, s.bucket, objectKey, ticket.UploadID)
		}
		s.releaseReservation(ctx, principal.TenantID, req.SizeBytes, now)
		return TicketResult{}, translate(err)
	}
	switch mode {
	case domain.ModeSingle:
		reportPresign(s.metrics, "policy_put", "ok")
	case domain.ModeMultipart:
		reportPresign(s.metrics, "part_put", "ok")
		reportMultipart(s.metrics, "created", category.String())
	}
	return result, nil
}

// validateRequest 校验类别、扩展名与声明大小，返回归一后的类别 / 文件名 / 扩展名。
//
//nolint:gocritic // unnamedResult: 三元组由调用点解构；命名返回会触发 sloppyReassign
func (s *UploadService) validateRequest(req CreateTicketRequest) (domain.Category, string, string, error) {
	category, err := domain.ParseCategory(req.Category)
	if err != nil {
		return "", "", "", err
	}
	if err := categoryAllowed(s.cfg, category); err != nil {
		return "", "", "", err
	}
	filename := domain.SanitizeFilename(req.Filename)
	ext := domain.Extension(filename)
	if ext == "" {
		return "", "", "", fmt.Errorf("%w: filename must contain an extension", domain.ErrInvalidArgument)
	}
	if err := domain.ValidateCategoryExtension(category, ext); err != nil {
		return "", "", "", err
	}
	if err := domain.ValidateDeclaredSize(category, req.SizeBytes, s.cfg.MaxFileBytes); err != nil {
		return "", "", "", err
	}
	return category, filename, ext, nil
}

// selectMode 按声明大小选择传输路径（§4.5）。
func (s *UploadService) selectMode(size int64) (domain.Mode, error) {
	singlePut := s.cfg.SinglePutMaxBytesValue()
	switch {
	case singlePut > 0 && size <= singlePut:
		return domain.ModeSingle, nil
	case size > s.cfg.MaxFileBytes:
		// 已由 ValidateDeclaredSize 拦住，这里兜底避免负数配置下的漏判。
		return "", fmt.Errorf("%w: declared size exceeds the maximum", domain.ErrSizeRejected)
	default:
		// single_put_max_bytes=0 表示禁用单次路径，全部走分片。
		return domain.ModeMultipart, nil
	}
}

// ttlFor 返回该传输路径的票据有效期。
func (s *UploadService) ttlFor(mode domain.Mode) time.Duration {
	if mode == domain.ModeMultipart && s.cfg.MultipartTTL > 0 {
		return s.cfg.MultipartTTL
	}
	return s.cfg.TicketTTL
}

// signSingle 签发单次直传的 POST Policy 表单。
//
// MinBytes 用「声明大小」而不是 0：允许客户端传一个小文件却按大文件占配额，
// 会让 deleted 状态的配额账与实际对象体积长期偏离；MaxBytes 用类别生效上限，
// 让「声明 1 KiB 实际传 100 MiB」在传输前就被桶拒绝。
func (s *UploadService) signSingle(ctx context.Context, key, contentType string, declared int64, category domain.Category) (domain.PostPolicyForm, error) {
	limit, err := domain.EffectiveMaxBytes(category, s.cfg.MaxFileBytes)
	if err != nil {
		return domain.PostPolicyForm{}, translate(err)
	}
	form, err := s.blobs.SignPostPolicy(ctx, domain.PostPolicyRequest{
		Bucket:      s.bucket,
		Key:         key,
		ContentType: contentType,
		MinBytes:    declared,
		MaxBytes:    limit,
		Expiry:      s.cfg.TicketTTL,
	})
	if err != nil {
		return domain.PostPolicyForm{}, translate(err)
	}
	return form, nil
}

// signMultipart 创建分片会话并逐片签发直传 URL。
//
//nolint:gocritic // unnamedResult: 调用点按位置解构 uploadID/partCount/urls
func (s *UploadService) signMultipart(ctx context.Context, key, contentType string, declared int64, expiresAt time.Time) (string, int, []string, error) {
	uploadID, err := s.blobs.CreateMultipart(ctx, s.bucket, key, contentType)
	if err != nil {
		return "", 0, nil, translate(err)
	}
	partSize := s.cfg.PartSizeBytes
	if partSize <= 0 {
		_ = s.blobs.AbortMultipart(ctx, s.bucket, key, uploadID)
		return "", 0, nil, apperr.Internal("filestore part size is not configured", nil)
	}
	partCount := int((declared + partSize - 1) / partSize)
	if partCount <= 0 {
		_ = s.blobs.AbortMultipart(ctx, s.bucket, key, uploadID)
		return "", 0, nil, apperr.BadRequest("declared size is too small for multipart upload")
	}

	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		ttl = s.cfg.MultipartTTL
	}
	urls := make([]string, 0, partCount)
	for part := 1; part <= partCount; part++ {
		url, perr := s.blobs.PresignUploadPart(ctx, s.bucket, key, uploadID, int32(part), ttl)
		if perr != nil {
			// 部分分片签不出来时终止会话：否则客户端拿到残缺列表，
			// 只能在 complete 阶段失败，白耗流量。
			_ = s.blobs.AbortMultipart(ctx, s.bucket, key, uploadID)
			return "", 0, nil, translate(perr)
		}
		urls = append(urls, url)
	}
	return uploadID, partCount, urls, nil
}

// CompleteRequest 是确认上传的输入。
type CompleteRequest struct {
	TicketID string
	// Parts 仅 multipart：客户端回传的分片清单（ETag 来自上传响应头）。
	Parts []CompletedPartInput
}

// CompletedPartInput 是客户端回传的分片信息。
type CompletedPartInput struct {
	PartNumber int32
	ETag       string
}

// Complete 确认上传（§5.1 第 ③ 步）。
//
// 幂等语义：票据已是 completed 时返回已登记对象（200），而不是重复登记。
// 这是 C 端必需的行为——网络重试不应产生第二个文件对象。
func (s *UploadService) Complete(ctx context.Context, p Principal, req CompleteRequest) (domain.FileObject, error) {
	principal, err := p.normalized()
	if err != nil {
		return domain.FileObject{}, err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return domain.FileObject{}, err
	}
	now := s.clock.Now().UTC()

	ticket, err := s.tickets.GetByTicketID(ctx, principal.TenantID, strings.TrimSpace(req.TicketID))
	if err != nil {
		return domain.FileObject{}, translate(err)
	}
	if ticket.Status == domain.TicketCompleted {
		// 幂等返回已登记对象。
		object, gerr := s.objects.GetByFileID(ctx, principal.TenantID, ticket.FileID)
		if gerr != nil {
			return domain.FileObject{}, translate(gerr)
		}
		return object, nil
	}
	if !ticket.Usable(now) {
		return domain.FileObject{}, apperr.Conflict("upload ticket is no longer usable; request a new one")
	}

	// 分片路径：先 ListParts 校验，再合并（顺序不可调换，§5.1）。
	if ticket.Mode == domain.ModeMultipart {
		if err := s.verifyParts(ctx, ticket, req.Parts); err != nil {
			s.abortAndRelease(ctx, ticket, now)
			return domain.FileObject{}, err
		}
		if _, cerr := s.blobs.CompleteMultipart(ctx, s.bucket, ticket.ObjectKey, ticket.UploadID, toCompletedParts(req.Parts)); cerr != nil {
			// 合并失败：票据保持 pending 供客户端重试，不释放预占。
			return domain.FileObject{}, translate(cerr)
		}
	}

	// Stat 是唯一可信的事实来源：Policy 只能约束客户端声明的长度。
	info, err := s.blobs.Stat(ctx, s.bucket, ticket.ObjectKey)
	if err != nil {
		if errors.Is(err, domain.ErrObjectMissing) {
			s.abortAndRelease(ctx, ticket, now)
			return domain.FileObject{}, translate(err)
		}
		return domain.FileObject{}, translate(err)
	}

	limit, err := domain.EffectiveMaxBytes(ticket.Category, s.cfg.MaxFileBytes)
	if err != nil {
		s.abortAndRelease(ctx, ticket, now)
		return domain.FileObject{}, translate(err)
	}
	if info.Size <= 0 || info.Size > limit {
		s.emitRejected(ctx, principal, "size", ticket.FileID, info.Size)
		s.abortAndRelease(ctx, ticket, now)
		return domain.FileObject{}, apperr.BadRequest("uploaded object size is not allowed")
	}
	// 声明与实际偏差过大时同样拒绝：声明 1 KiB 实际上传 20 MiB 意味着
	// 客户端绕过了 Policy（或 Policy 未生效），属于应告警的异常。
	if ticket.DeclaredSize > 0 && info.Size > ticket.DeclaredSize {
		s.emitRejected(ctx, principal, "size", ticket.FileID, info.Size)
		s.abortAndRelease(ctx, ticket, now)
		return domain.FileObject{}, apperr.BadRequest("uploaded object is larger than declared")
	}

	if err := s.verifyMagic(ctx, ticket); err != nil {
		s.emitRejected(ctx, principal, "magic", ticket.FileID, info.Size)
		s.abortAndRelease(ctx, ticket, now)
		return domain.FileObject{}, err
	}

	digest, err := s.digest(ctx, ticket)
	if err != nil {
		s.abortAndRelease(ctx, ticket, now)
		return domain.FileObject{}, err
	}

	id, err := s.ids.Next()
	if err != nil {
		return domain.FileObject{}, apperr.Internal("generate object id failed", err)
	}
	object, err := domain.NewFileObject(domain.FileObject{
		ID:          id,
		FileID:      ticket.FileID,
		TenantID:    ticket.TenantID,
		OwnerID:     ticket.OwnerID,
		Bucket:      ticket.Bucket,
		ObjectKey:   ticket.ObjectKey,
		Filename:    ticket.Filename,
		ContentType: domain.ContentTypeForExtension(domain.Extension(ticket.Filename)),
		SizeBytes:   info.Size,
		SHA256:      digest,
		Category:    ticket.Category,
		RefCount:    1,
	}, now)
	if err != nil {
		s.abortAndRelease(ctx, ticket, now)
		return domain.FileObject{}, translate(err)
	}
	if err := s.objects.Create(ctx, object); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			// 并发 repeat complete：另一请求已登记，返回既有对象（幂等）。
			existing, gerr := s.objects.GetByFileID(ctx, principal.TenantID, ticket.FileID)
			if gerr == nil {
				return existing, nil
			}
		}
		return domain.FileObject{}, translate(err)
	}

	// 配额校正：actual - declared（可为负），并 +1 计数。
	if err := s.usage.Adjust(ctx, ticket.TenantID, domain.UsageDelta(ticket.DeclaredSize, info.Size), 1, now); err != nil {
		return domain.FileObject{}, translate(err)
	}

	if err := ticket.Complete(now); err != nil {
		return domain.FileObject{}, translate(err)
	}
	if err := s.tickets.Update(ctx, ticket); err != nil {
		return domain.FileObject{}, translate(err)
	}

	// AUD-03：上传是关键动作，审计失败即返回错误（对象已登记，客户端可重试 complete 幂等返回）。
	if err := s.audit.emit(ctx, audit.ActionFileUpload, principal, object.FileID, map[string]string{
		"file_id":      object.FileID,
		"category":     object.Category.String(),
		"size_bytes":   strconv.FormatInt(object.SizeBytes, 10),
		"content_type": object.ContentType,
		"sha256":       object.SHA256,
	}); err != nil {
		return domain.FileObject{}, err
	}
	reportUpload(s.metrics, "ok", object.Category.String())
	reportUploadBytes(s.metrics, object.Category.String(), object.SizeBytes)
	if ticket.Mode == domain.ModeMultipart {
		reportMultipart(s.metrics, "completed", object.Category.String())
	}
	return object, nil
}

// Abort 放弃上传（DELETE /files/tickets/{id}）。
func (s *UploadService) Abort(ctx context.Context, p Principal, ticketID string) error {
	principal, err := p.normalized()
	if err != nil {
		return err
	}
	if err := enforceScope(ctx, "file", principal.TenantID); err != nil {
		return err
	}
	now := s.clock.Now().UTC()
	ticket, err := s.tickets.GetByTicketID(ctx, principal.TenantID, strings.TrimSpace(ticketID))
	if err != nil {
		return translate(err)
	}
	// 已完成 / 已放弃的票据重复 abort 视为成功（幂等），不重复释放预占。
	if ticket.Status != domain.TicketPending {
		return nil
	}
	if err := ticket.Abort(now); err != nil {
		return translate(err)
	}
	if ticket.Mode == domain.ModeMultipart {
		if derr := s.blobs.AbortMultipart(ctx, s.bucket, ticket.ObjectKey, ticket.UploadID); derr != nil {
			// 会话清理失败不阻断释放：桶侧生命周期规则会兜底回收残留分片。
			_ = derr
		}
	} else {
		// 单次路径：客户端可能已经传完但没 complete，尽力删除对象。
		_ = s.blobs.Delete(ctx, s.bucket, ticket.ObjectKey)
	}
	if err := s.tickets.Update(ctx, ticket); err != nil {
		return translate(err)
	}
	if ticket.Mode == domain.ModeMultipart {
		reportMultipart(s.metrics, "aborted", ticket.Category.String())
	}
	s.releaseReservation(ctx, ticket.TenantID, ticket.DeclaredSize, now)
	return s.audit.emit(ctx, audit.ActionFileUploadAborted, principal, ticket.FileID, map[string]string{
		"mode":   ticket.Mode.String(),
		"reason": "client_aborted",
	})
}

// verifyParts 校验客户端回传的分片与桶内实际分片一致（合并前硬校验）。
//
// 校验项：片数相等、每片 ETag 一致、总大小不超上限、非末片大小落在
// [MinMultipartPartBytes, part_size]（FS-R04 / ADR-0020 决策 9）。少了任何
// 一项，客户端都能通过「少报片数和大小」把超限或不合法对象合并出来。
func (s *UploadService) verifyParts(ctx context.Context, ticket domain.UploadTicket, declared []CompletedPartInput) error {
	actual, err := s.blobs.ListParts(ctx, s.bucket, ticket.ObjectKey, ticket.UploadID)
	if err != nil {
		return translate(err)
	}
	if len(actual) != len(declared) {
		return apperr.BadRequest("uploaded part count does not match the ticket")
	}
	limit, err := domain.EffectiveMaxBytes(ticket.Category, s.cfg.MaxFileBytes)
	if err != nil {
		return translate(err)
	}
	partSize := s.cfg.PartSizeBytes
	if partSize <= 0 {
		partSize = config.DefaultPartSizeBytes
	}
	minPart := storagepkg.MinMultipartPartBytes
	actualByNumber := make(map[int32]domain.UploadedPart, len(actual))
	var total int64
	var maxPartNum int32
	for _, part := range actual {
		actualByNumber[part.PartNumber] = part
		total += part.Size
		if part.PartNumber > maxPartNum {
			maxPartNum = part.PartNumber
		}
	}
	if total <= 0 || total > limit {
		return apperr.BadRequest("uploaded parts exceed the size limit")
	}
	if total > ticket.DeclaredSize {
		return apperr.BadRequest("uploaded parts are larger than declared")
	}
	for _, part := range declared {
		existing, ok := actualByNumber[part.PartNumber]
		if !ok {
			return apperr.BadRequest("uploaded part is missing")
		}
		if !strings.EqualFold(strings.Trim(existing.ETag, `"`), strings.Trim(part.ETag, `"`)) {
			return apperr.BadRequest("uploaded part etag mismatch")
		}
		last := existing.PartNumber == maxPartNum
		if last {
			if existing.Size <= 0 || existing.Size > partSize {
				return apperr.BadRequest("final uploaded part size is invalid")
			}
			continue
		}
		if existing.Size < minPart || existing.Size > partSize {
			return apperr.BadRequest("uploaded part size is outside the allowed range")
		}
	}
	return nil
}

// verifyMagic 校验文件头与扩展名一致（M1 的类型白名单第二道）。
func (s *UploadService) verifyMagic(ctx context.Context, ticket domain.UploadTicket) error {
	ext := domain.Extension(ticket.Filename)
	head, err := s.blobs.OpenHead(ctx, s.bucket, ticket.ObjectKey, domain.MagicHeadBytes)
	if err != nil {
		return translate(err)
	}
	if err := domain.ValidateMagic(ext, head); err != nil {
		return apperr.BadRequest("file header does not match its extension")
	}
	return nil
}

// digest 流式读取对象全文并计算 SHA-256。
//
// 为什么要算摘要：M1 用于完整性核对（客户端可校验自己传的字节与服务端
// 记录一致），M6 秒传需要内容寻址。这里必须读全量，因此放在「大小与魔数
// 都已通过」之后——先读 1 GiB 再判断超限是纯粹的浪费。
func (s *UploadService) digest(ctx context.Context, ticket domain.UploadTicket) (string, error) {
	reader, _, err := s.blobs.Open(ctx, s.bucket, ticket.ObjectKey)
	if err != nil {
		return "", translate(err)
	}
	defer func() { _ = reader.Close() }()

	digest, err := sha256Hex(reader)
	if err != nil {
		return "", apperr.Internal("compute object digest failed", err)
	}
	return digest, nil
}

// abortAndRelease 终止会话、删除对象并释放预占（失败路径的统一收尾）。
func (s *UploadService) abortAndRelease(ctx context.Context, ticket domain.UploadTicket, now time.Time) {
	if ticket.Mode == domain.ModeMultipart && ticket.UploadID != "" {
		_ = s.blobs.AbortMultipart(ctx, s.bucket, ticket.ObjectKey, ticket.UploadID)
	}
	_ = s.blobs.Delete(ctx, s.bucket, ticket.ObjectKey)
	aborted := ticket
	if err := aborted.Expire(now); err == nil {
		_ = s.tickets.Update(ctx, aborted)
	}
	s.releaseReservation(ctx, ticket.TenantID, ticket.DeclaredSize, now)
}

// releaseReservation 释放预占（best effort：日志由指标与告警覆盖）。
func (s *UploadService) releaseReservation(ctx context.Context, tenantID string, declared int64, now time.Time) {
	if declared <= 0 {
		return
	}
	_ = s.usage.Release(ctx, tenantID, declared, now)
}

// quotaLimit 读取租户配额上限；未装配配额端口时按不限处理。
//
// 不装配配额端口只会出现在「单进程最小形态 + 未启用租户域」的部署里；
// 生产装配（tenantruntime）一定注入 QuotaEnforcer，因此这里不回退成 0
// （0 会被 QuotaCheck 判为「无余量」，导致所有上传失败）。
func (s *UploadService) quotaLimit(_ context.Context, tenantID string) int64 {
	if s.quota == nil {
		return domain.QuotaUnlimited
	}
	return s.quota.Limit(context.Background(), tenantID, domain.QuotaResource)
}

// emitRejected 发射 file.upload_rejected（不含 filename，只记原因与大小）。
func (s *UploadService) emitRejected(ctx context.Context, p Principal, reason, fileID string, size int64) {
	attrs := map[string]string{"reason": firstNonEmpty(reason, "invalid")}
	if size > 0 {
		attrs["size_bytes"] = strconv.FormatInt(size, 10)
	}
	resource := firstNonEmpty(fileID, "ticket")
	// 拒绝事件不阻断主流程：用户已经拿到拒绝响应，审计失败不应改成 500。
	_ = s.audit.emitOutcome(ctx, audit.ActionFileUploadRejected, p, resource, audit.OutcomeDenied, attrs)
	reportUpload(s.metrics, "rejected", "unknown")
}

// emitQuotaRejected 发射 file.quota_rejected。
func (s *UploadService) emitQuotaRejected(ctx context.Context, p Principal, declared, used int64) {
	_ = s.audit.emitOutcome(ctx, audit.ActionFileQuotaRejected, p, "quota", audit.OutcomeDenied, map[string]string{
		"declared_size": strconv.FormatInt(declared, 10),
		"used_bytes":    strconv.FormatInt(used, 10),
	})
}

// auditReasonFor 把校验错误归类为审计的 reason 取值（type / size / invalid）。
func auditReasonFor(err error) string {
	switch {
	case errors.Is(err, domain.ErrTypeRejected):
		return "type"
	case errors.Is(err, domain.ErrSizeRejected):
		return "size"
	default:
		return "invalid"
	}
}

// toCompletedParts 转换分片清单。
func toCompletedParts(parts []CompletedPartInput) []domain.CompletedPart {
	out := make([]domain.CompletedPart, 0, len(parts))
	for _, part := range parts {
		out = append(out, domain.CompletedPart{PartNumber: part.PartNumber, ETag: part.ETag})
	}
	return out
}
