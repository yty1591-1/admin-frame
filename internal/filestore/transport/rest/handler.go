// Package rest 提供文件中心 HTTP Handler（A / B / C 三端共用实现，按 channel 裁剪）。
//
// transport 只依赖 app / domain / shared 契约，不 import platform（LAYER-01）；
// 隔离约束：B / C 端强制 Principal.CurrentTenant（T-22），A 端租户取查询参数
// （空值回落到 CurrentTenant，再回落到 platform）。
package rest

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/admin-frame/admin-frame/internal/filestore/app"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

// HandlerConfig 是 Handler 装配参数。
type HandlerConfig struct {
	Upload   *app.UploadService
	Download *app.DownloadService
	Objects  *app.ObjectService
	// Usage A 端容量报表；B / C 端可为空。
	Usage *app.UsageService
	// Channel 端别（admin / biz / c），用于校验 Principal 一致（SEC-14）。
	Channel string
	// PageLimits 分页默认值与上限（page_size ≤ 100）。
	PageLimits pagination.Config
}

// Handler 处理文件中心请求。
type Handler struct {
	upload   *app.UploadService
	download *app.DownloadService
	objects  *app.ObjectService
	usage    *app.UsageService
	channel  string
	pageCfg  pagination.Config
}

// NewHandler 构造文件中心 Handler；缺必填依赖即拒绝。
func NewHandler(cfg HandlerConfig) (*Handler, error) {
	channel := strings.TrimSpace(cfg.Channel)
	switch {
	case cfg.Upload == nil:
		return nil, apperr.Internal("filestore handler requires an upload service", nil)
	case cfg.Download == nil:
		return nil, apperr.Internal("filestore handler requires a download service", nil)
	case cfg.Objects == nil:
		return nil, apperr.Internal("filestore handler requires an object service", nil)
	case channel == "":
		return nil, apperr.Internal("filestore handler requires a channel", nil)
	case channel == "admin" && cfg.Usage == nil:
		return nil, apperr.Internal("admin filestore handler requires a usage service", nil)
	}
	pageCfg := cfg.PageLimits.Normalize()
	return &Handler{
		upload:   cfg.Upload,
		download: cfg.Download,
		objects:  cfg.Objects,
		usage:    cfg.Usage,
		channel:  channel,
		pageCfg:  pageCfg,
	}, nil
}

// List 处理 GET /{ch}/v1/files。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, strings.TrimSpace(r.URL.Query().Get("tenant_id")))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	page, err := pagination.ParseWith(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	query := r.URL.Query()
	result, err := h.objects.List(r.Context(), principal, app.ListQuery{
		Category: query.Get("category"),
		Status:   query.Get("status"),
		Keyword:  query.Get("keyword"),
		Limit:    page.Limit(),
		Offset:   page.Offset(),
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	items := make([]fileObjectView, 0, len(result.Items))
	for _, object := range result.Items {
		items = append(items, h.mapObject(object))
	}
	apiresp.OK(w, fileObjectListData{
		Items:  items,
		Total:  result.Total,
		Limit:  page.Limit(),
		Offset: page.Offset(),
	}, traceID)
}

// Get 处理 GET /{ch}/v1/files/{id}。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, strings.TrimSpace(r.URL.Query().Get("tenant_id")))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	object, err := h.download.Get(r.Context(), principal, r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, h.mapObject(object), traceID)
}

// CreateTicket 处理 POST /{ch}/v1/files/tickets。
func (h *Handler) CreateTicket(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, "")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body ticketRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	if err := h.enforceChannelCategory(body.Category); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	result, err := h.upload.CreateTicket(r.Context(), principal, app.CreateTicketRequest{
		Category:    body.Category,
		Filename:    body.Filename,
		SizeBytes:   body.SizeBytes,
		ContentType: body.ContentType,
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.JSON(w, http.StatusCreated, 0, "ok", toTicketView(result), traceID)
}

// Complete 处理 POST /{ch}/v1/files/tickets/{id}/complete。
func (h *Handler) Complete(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, "")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body completeRequest
	if err := decodeOptionalJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	object, err := h.upload.Complete(r.Context(), principal, app.CompleteRequest{
		TicketID: r.PathValue("id"),
		Parts:    toCompleteParts(body.Parts),
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, h.mapObject(object), traceID)
}

// Abort 处理 DELETE /{ch}/v1/files/tickets/{id}。
func (h *Handler) Abort(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, "")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	if err := h.upload.Abort(r.Context(), principal, r.PathValue("id")); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Delete 处理 DELETE /{ch}/v1/files/{id}。
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, strings.TrimSpace(r.URL.Query().Get("tenant_id")))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	if err := h.objects.SoftDelete(r.Context(), principal, r.PathValue("id")); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Restore 处理 POST /{ch}/v1/files/{id}/restore。
func (h *Handler) Restore(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, strings.TrimSpace(r.URL.Query().Get("tenant_id")))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	if err := h.objects.Restore(r.Context(), principal, r.PathValue("id")); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// OpenURL 处理 GET /{ch}/v1/files/{id}/url。
func (h *Handler) OpenURL(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, err := h.principal(r, strings.TrimSpace(r.URL.Query().Get("tenant_id")))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	url, err := h.download.OpenURL(r.Context(), principal, r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toDownloadURL(url, h.channel == "c"), traceID)
}

// ListUsage 处理 GET /admin/v1/files/storage/usage。
func (h *Handler) ListUsage(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.usage == nil {
		apiresp.FromError(w, apperr.NotFound("not found"), traceID)
		return
	}
	principal, err := h.principal(r, "")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	limit := 20
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, perr := strconv.Atoi(raw)
		if perr != nil || parsed < 1 {
			apiresp.FromError(w, apperr.BadRequest("limit must be a positive integer"), traceID)
			return
		}
		if parsed > app.MaxUsageLimit {
			apiresp.FromError(w, apperr.BadRequest("limit exceeds maximum of 100"), traceID)
			return
		}
		limit = parsed
	}
	items, err := h.usage.List(r.Context(), principal, app.UsageListQuery{
		AfterTenantID: r.URL.Query().Get("after_tenant_id"),
		Limit:         limit,
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]storageUsageView, 0, len(items))
	for _, item := range items {
		views = append(views, toUsageView(item))
	}
	apiresp.OK(w, storageUsageListData{Items: views, Total: len(views)}, traceID)
}

// principal 从鉴权上下文构造用例主体。
//
// tenantOverride 仅 A 端列表 / 按 id 操作可用：查询参数显式指定目标租户。
// B / C 端一律忽略该参数，强制 CurrentTenant，防止客户端覆盖隔离边界。
func (h *Handler) principal(r *http.Request, tenantOverride string) (app.Principal, error) {
	authPrincipal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(authPrincipal.SubjectID) == "" {
		return app.Principal{}, apperr.Unauthorized("authentication required")
	}
	if string(authPrincipal.Channel) != h.channel {
		return app.Principal{}, apperr.Unauthorized("channel mismatch")
	}

	tenant := strings.TrimSpace(authPrincipal.CurrentTenant())
	if h.channel == "admin" {
		if override := strings.TrimSpace(tenantOverride); override != "" {
			tenant = override
		}
		if tenant == "" {
			// 平台运营令牌可能没有 merchant；回落到 platform 哨兵，
			// 使「未指定租户」的列表落到平台级文件而非 fail closed 500。
			tenant = "platform"
		}
	} else if tenant == "" {
		return app.Principal{}, apperr.Forbidden("no active tenant in token")
	}

	return app.Principal{
		TenantID: tenant,
		OwnerID:  strings.TrimSpace(authPrincipal.SubjectID),
		Channel:  h.channel,
		TraceID:  apiresp.TraceIDFromContext(r.Context()),
	}, nil
}

// mapObject 按端别裁剪响应字段（API-10）。
func (h *Handler) mapObject(object domain.FileObject) fileObjectView {
	switch h.channel {
	case "admin":
		return toAdminObject(object)
	case "biz":
		return toBizObject(object)
	default:
		return toCObject(object)
	}
}

// enforceChannelCategory 收紧 C 端可申请的类别（契约只开放 avatar / attachment）。
func (h *Handler) enforceChannelCategory(category string) error {
	if h.channel != "c" {
		return nil
	}
	switch strings.TrimSpace(category) {
	case "avatar", "attachment":
		return nil
	default:
		return apperr.BadRequest("category is not allowed on consumer channel")
	}
}
