// Package rest 是配置中心的 A 端 HTTP Handler。
//
// 只做参数解析、用例调用与响应封装：状态机、快照与审计在 domain / app，
// 本包不得出现「哪些状态能迁移」之类的判断。写接口在 transport 层用
// pkg/db.WithinUnitOfWork 包事务（对齐 tenant / featureflag 的装配约定），
// 内存模式（SQLDB 为 nil）直接执行。
//
// 敏感项（Sensitive=true）的值不进入管理面响应：详情、版本列表与单版本
// 只返回 value_hash，不返回 value。
package rest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
	"github.com/admin-frame/admin-frame/internal/shared/authz"
	"github.com/admin-frame/admin-frame/pkg/db"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

// maxBodyBytes 管理类请求体上限：配置值可能是 JSON，64KB 足够。
const maxBodyBytes = 64 << 10

// namespaceFromPath 读取路径参数 namespace；兼容未经 ServeMux 匹配的直调测试。
func namespaceFromPath(r *http.Request) string {
	if ns := strings.TrimSpace(r.PathValue("namespace")); ns != "" {
		return ns
	}
	const marker = "/namespaces/"
	path := r.URL.Path
	idx := strings.Index(path, marker)
	if idx < 0 {
		return ""
	}
	rest := path[idx+len(marker):]
	if end := strings.IndexByte(rest, '/'); end >= 0 {
		rest = rest[:end]
	}
	return strings.TrimSpace(rest)
}

// Handler 是配置中心管理 Handler。
type Handler struct {
	items     *app.ItemService
	releases  *app.ReleaseService
	secrets   *app.SecretService
	specs     *spec.Registry
	pageCfg   pagination.Config
	sqlDB     *sql.DB
	deployEnv string // 仅 internal resolve 授权使用；管理面可空
}

// HandlerConfig 是 Handler 的装配参数。
type HandlerConfig struct {
	// Items 配置键用例；必填。
	Items *app.ItemService
	// Releases 发布用例；必填。
	Releases *app.ReleaseService
	// Secrets 业务密钥用例；M2 可选，nil 时密钥端点返回 500。
	Secrets *app.SecretService
	// Specs 代码键声明注册表；用于 namespace 列表与键数量。
	Specs *spec.Registry
	// PageLimits 分页默认值与上限（page_size ≤ 100）。
	PageLimits pagination.Config
	// SQLDB 用于写接口事务；内存模式为 nil（直接执行）。
	SQLDB *sql.DB
}

// NewHandler 构造 Handler。
func NewHandler(cfg HandlerConfig) (*Handler, error) {
	switch {
	case cfg.Items == nil:
		return nil, apperr.Internal("configcenter handler requires an item service", nil)
	case cfg.Releases == nil:
		return nil, apperr.Internal("configcenter handler requires a release service", nil)
	case cfg.Specs == nil:
		return nil, apperr.Internal("configcenter handler requires a key spec registry", nil)
	}
	return &Handler{
		items:    cfg.Items,
		releases: cfg.Releases,
		secrets:  cfg.Secrets,
		specs:    cfg.Specs,
		pageCfg:  cfg.PageLimits,
		sqlDB:    cfg.SQLDB,
	}, nil
}

// withinTx 在 SQL 模式下包事务；内存模式直接执行。
func (h *Handler) withinTx(ctx context.Context, fn func(context.Context) error) error {
	if h.sqlDB == nil {
		return fn(ctx)
	}
	return db.WithinUnitOfWork(ctx, h.sqlDB, nil, fn)
}

// actor 从鉴权主体构造审计主体；管理面端别固定为 admin。
//
// Roles 优先取 IAM 快照（enforce 模式可信），缺失时回退令牌 roles 声明，
// 供 system_admin 跳过双人审批判定。
func actor(r *http.Request) (app.Actor, error) {
	principal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		return app.Actor{}, apperr.Unauthorized("authentication required")
	}
	roles := principal.Roles
	if snapshot, snapOK := authz.FromContext(r.Context()); snapOK {
		roles = snapshot.Roles
	}
	return app.Actor{
		SubjectID:  principal.SubjectID,
		ActorType:  "user",
		Channel:    "admin",
		MerchantID: principal.MerchantID,
		TraceID:    apiresp.TraceIDFromContext(r.Context()),
		Roles:      append([]string(nil), roles...),
	}, nil
}

// ListNamespaces 处理 GET /config/v1/namespaces。
func (h *Handler) ListNamespaces(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	namespaces := h.specs.Namespaces()
	items := make([]namespaceView, 0, len(namespaces))
	for _, namespace := range namespaces {
		title, _ := spec.NamespaceTitle(namespace)
		items = append(items, namespaceView{
			Namespace: namespace,
			Title:     title,
			KeyCount:  len(h.specs.List(namespace)),
		})
	}
	apiresp.OK(w, namespaceListResponse{Items: items, Total: len(items)}, traceID)
}

// Overview 处理 GET /config/v1/overview。
func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.secrets == nil {
		apiresp.FromError(w, apperr.Internal("secret service unavailable", nil), traceID)
		return
	}
	env := strings.TrimSpace(r.URL.Query().Get("env"))
	itemTotal, err := h.items.CountByEnv(r.Context(), env)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	activeSecrets, err := h.secrets.CountByEnv(r.Context(), env, domain.SecretStatusActive)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	pendingReleases, err := h.releases.CountByEnv(r.Context(), env, domain.ReleaseStatusDraft)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, overviewResponse{
		ItemTotal:       itemTotal,
		Namespaces:      len(h.specs.Namespaces()),
		ActiveSecrets:   activeSecrets,
		PendingReleases: pendingReleases,
	}, traceID)
}

// ListDeclaredKeys 处理 GET /config/v1/namespaces/{namespace}/keys（CC-R-12/17）。
func (h *Handler) ListDeclaredKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	namespace := namespaceFromPath(r)
	if !domain.ValidNamespace(namespace) {
		apiresp.FromError(w, apperr.BadRequest("invalid namespace"), traceID)
		return
	}
	hotSet := spec.HotKeySet()
	specs := h.specs.List(namespace)
	items := make([]declaredKeyView, 0, len(specs))
	for _, keySpec := range specs {
		_, hot := hotSet[keySpec.Key]
		items = append(items, toDeclaredKeyView(keySpec, hot))
	}
	apiresp.OK(w, declaredKeyListResponse{Items: items, Total: len(items)}, traceID)
}

// toDeclaredKeyView 将 KeySpec 映射为声明目录视图（含复合类型约束）。
func toDeclaredKeyView(keySpec domain.KeySpec, hot bool) declaredKeyView {
	view := declaredKeyView{
		Key:          keySpec.Key,
		Group:        keySpec.Group,
		ValueType:    string(keySpec.ValueType),
		Default:      cloneRaw(keySpec.Default),
		Description:  keySpec.Description,
		Owner:        keySpec.Owner,
		ReloadMode:   string(keySpec.EffectiveReloadMode()),
		HotWhitelist: hot,
		Sensitive:    keySpec.Sensitive,
		Required:     keySpec.Required,
		Deprecated:   keySpec.Deprecated,
		Enum:         keySpec.Enum,
		RelatedKeys:  keySpec.RelatedKeys,
		UniqueItems:  keySpec.UniqueItems,
		MinItems:     keySpec.MinItems,
		MaxItems:     keySpec.MaxItems,
		MinKeys:      keySpec.MinKeys,
		MaxKeys:      keySpec.MaxKeys,
	}
	if keySpec.ElementType != "" {
		view.ElementType = string(keySpec.ElementType)
	}
	if keySpec.MapValueType != "" {
		view.MapValueType = string(keySpec.MapValueType)
	}
	if len(keySpec.ObjectFields) > 0 {
		view.ObjectFields = make([]objectFieldView, 0, len(keySpec.ObjectFields))
		for _, field := range keySpec.ObjectFields {
			view.ObjectFields = append(view.ObjectFields, objectFieldView{
				Name:      field.Name,
				ValueType: string(field.ValueType),
				Required:  field.Required,
				Enum:      field.Enum,
				MinInt:    field.MinInt,
				MaxInt:    field.MaxInt,
				MinNumber: field.MinNumber,
				MaxNumber: field.MaxNumber,
				Pattern:   field.Pattern,
			})
		}
	}
	return view
}

// cloneRaw 复制 RawMessage，避免响应与声明共享底层切片。
func cloneRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}

// toItemView 聚合 → 元数据视图（不含值）。
func toItemView(item domain.Item) itemResponse {
	return itemResponse{
		ID:             formatID(item.ID),
		Env:            item.Env,
		Namespace:      item.Namespace,
		Key:            item.Key,
		ValueType:      string(item.ValueType),
		Description:    item.Description,
		Owner:          item.Owner,
		Status:         string(item.Status),
		CurrentVersion: item.CurrentVersion,
		Version:        item.Version,
		Sensitive:      item.Sensitive,
		ExpiresAt:      formatTimePtr(item.ExpiresAt),
		CreatedBy:      item.CreatedBy,
		UpdatedBy:      item.UpdatedBy,
		CreatedAt:      formatTime(item.CreatedAt),
		UpdatedAt:      formatTime(item.UpdatedAt),
	}
}

// itemDetail 在元数据视图上补充当前版本的 hash；非敏感项同时返回值。
func (h *Handler) itemDetail(ctx context.Context, item domain.Item) (itemResponse, error) {
	view := toItemView(item)
	if item.CurrentVersion <= 0 {
		return view, nil
	}
	version, err := h.items.GetVersion(ctx, item.ID, item.CurrentVersion)
	if err != nil {
		return itemResponse{}, err
	}
	view.ValueHash = version.ValueHash
	if !item.Sensitive {
		view.Value = cloneRaw(version.ValueJSON)
	}
	return view, nil
}

// ListItems 处理 GET /config/v1/items。
func (h *Handler) ListItems(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	window, err := listWindow(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	query := r.URL.Query()
	includeValue, err := parseQueryBool(query.Get("include_value"))
	if err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid include_value"), traceID)
		return
	}
	items, total, err := h.items.List(r.Context(), domain.ItemListFilter{
		Env:       strings.TrimSpace(query.Get("env")),
		Namespace: strings.TrimSpace(query.Get("namespace")),
		Status:    domain.ItemStatus(strings.TrimSpace(query.Get("status"))),
		Keyword:   query.Get("keyword"),
	}, window.Limit, window.Offset)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	page, pageSize, err := applyListAll(window.All, total, window.Page, window.PageSize)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var values map[int64]app.ItemCurrentValue
	if includeValue {
		values, err = h.items.CurrentValues(r.Context(), items)
		if err != nil {
			apiresp.FromError(w, err, traceID)
			return
		}
	}
	views := make([]itemResponse, 0, len(items))
	for _, item := range items {
		view := toItemView(item)
		if current, ok := values[item.ID]; ok {
			view.Value = cloneRaw(current.Value)
			view.ValueHash = current.Hash
		}
		views = append(views, view)
	}
	apiresp.OK(w, itemListResponse{
		Items: views, Total: total, Page: page, PageSize: pageSize,
	}, traceID)
}

// CreateItem 处理 POST /config/v1/items。
func (h *Handler) CreateItem(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body createItemRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var value *json.RawMessage
	if body.Value != nil {
		copied := cloneRaw(body.Value)
		value = &copied
	}
	var item domain.Item
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		created, createErr := h.items.CreateItem(ctx, app.CreateItemInput{
			Env:           body.Env,
			Namespace:     body.Namespace,
			Key:           body.Key,
			Value:         value,
			Description:   body.Description,
			Owner:         body.Owner,
			Status:        domain.ItemStatus(body.Status),
			ExpiresAt:     body.ExpiresAt,
			ChangeSummary: body.ChangeSummary,
			Actor:         auditActor,
		})
		if createErr != nil {
			return createErr
		}
		item = created
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	view, err := h.itemDetail(r.Context(), item)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.JSON(w, http.StatusCreated, 0, "created", view, traceID)
}

// GetItem 处理 GET /config/v1/items/{id}。
func (h *Handler) GetItem(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	item, err := h.items.GetByID(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	view, err := h.itemDetail(r.Context(), item)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, view, traceID)
}

// UpdateValue 处理 PUT /config/v1/items/{id}（只追加新版本）。
func (h *Handler) UpdateValue(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body updateValueRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	if body.Value == nil {
		apiresp.FromError(w, apperr.BadRequest("value is required"), traceID)
		return
	}
	var item domain.Item
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		current, getErr := h.items.GetByID(ctx, id)
		if getErr != nil {
			return getErr
		}
		updated, updateErr := h.items.UpdateValue(ctx, app.UpdateValueInput{
			Env:             current.Env,
			Namespace:       current.Namespace,
			Key:             current.Key,
			Value:           cloneRaw(body.Value),
			ChangeSummary:   body.ChangeSummary,
			ExpectedVersion: body.ExpectedVersion,
			Actor:           auditActor,
		})
		if updateErr != nil {
			return updateErr
		}
		item = updated
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	view, err := h.itemDetail(r.Context(), item)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, view, traceID)
}

// TransitionItem 处理 POST /config/v1/items/{id}/transition（CC-R-06）。
func (h *Handler) TransitionItem(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body transitionItemRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	to := domain.ItemStatus(strings.TrimSpace(body.To))
	var item domain.Item
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		current, getErr := h.items.GetByID(ctx, id)
		if getErr != nil {
			return getErr
		}
		updated, transitionErr := h.items.Transition(ctx, app.TransitionInput{
			Env:             current.Env,
			Namespace:       current.Namespace,
			Key:             current.Key,
			To:              to,
			ExpectedVersion: body.ExpectedVersion,
			Reason:          body.Reason,
			Actor:           auditActor,
		})
		if transitionErr != nil {
			return transitionErr
		}
		item = updated
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	view, err := h.itemDetail(r.Context(), item)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, view, traceID)
}

// toVersionView 版本 → 视图；敏感项不输出 value。
func toVersionView(version domain.ItemVersion, _ domain.ValueType, sensitive bool) itemVersionResponse {
	view := itemVersionResponse{
		ID:            formatID(version.ID),
		ItemID:        formatID(version.ItemID),
		Version:       version.Version,
		ValueHash:     version.ValueHash,
		ChangeSummary: version.ChangeSummary,
		CreatedBy:     version.CreatedBy,
		CreatedAt:     formatTime(version.CreatedAt),
	}
	if !sensitive {
		view.Value = cloneRaw(version.ValueJSON)
	}
	return view
}

// ListVersions 处理 GET /config/v1/items/{id}/versions。
func (h *Handler) ListVersions(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	page, err := pagination.ParseWith(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	item, err := h.items.GetByID(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	versions, total, err := h.items.ListVersions(r.Context(), id, page.Limit(), page.Offset())
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]itemVersionResponse, 0, len(versions))
	for _, version := range versions {
		views = append(views, toVersionView(version, item.ValueType, item.Sensitive))
	}
	apiresp.OK(w, versionListResponse{
		Items: views, Total: total, Page: page.Page, PageSize: page.PageSize,
	}, traceID)
}

// GetVersion 处理 GET /config/v1/items/{id}/versions/{version}。
func (h *Handler) GetVersion(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	versionNo, err := parsePositive(r.PathValue("version"), "version")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	item, err := h.items.GetByID(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	version, err := h.items.GetVersion(r.Context(), id, versionNo)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toVersionView(version, item.ValueType, item.Sensitive), traceID)
}

func toReleaseView(release domain.Release) releaseResponse {
	return releaseResponse{
		ID:                formatID(release.ID),
		Env:               release.Env,
		Namespace:         release.Namespace,
		ReleaseNo:         release.ReleaseNo,
		Name:              release.Name,
		Description:       release.Description,
		Status:            string(release.Status),
		Strategy:          string(release.Strategy),
		TargetRuleJSON:    release.TargetRuleJSON,
		SnapshotHash:      release.SnapshotHash,
		SnapshotSize:      release.SnapshotSize,
		SnapshotKeyID:     release.SnapshotKeyID,
		SnapshotSignature: release.SnapshotSignature,
		BasedOnReleaseID:  formatIDPtr(release.BasedOnReleaseID),
		CreatedBy:         release.CreatedBy,
		PublishedAt:       formatTimePtr(release.PublishedAt),
		CreatedAt:         formatTime(release.CreatedAt),
		UpdatedAt:         formatTime(release.UpdatedAt),
		ItemCount:         release.ItemCount,
	}
}

// CreateRelease 处理 POST /config/v1/releases。
func (h *Handler) CreateRelease(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body createReleaseRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	strategy := domain.ReleaseStrategy(strings.TrimSpace(body.Strategy))
	if strategy == "" {
		strategy = domain.StrategyAll
	}
	entries := make([]app.SnapshotEntry, 0, len(body.Entries))
	for _, entry := range body.Entries {
		itemID, parseErr := parsePositive(entry.ItemID, "item_id")
		if parseErr != nil {
			apiresp.FromError(w, parseErr, traceID)
			return
		}
		entries = append(entries, app.SnapshotEntry{ItemID: itemID, ItemVersion: entry.ItemVersion})
	}
	basedOnReleaseID, err := parseOptionalID(body.BasedOnReleaseID, "based_on_release_id")
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var release domain.Release
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		created, createErr := h.releases.CreateRelease(ctx, app.CreateReleaseInput{
			Env:              body.Env,
			Namespace:        body.Namespace,
			Name:             body.Name,
			Description:      body.Description,
			Strategy:         strategy,
			TargetRuleJSON:   body.TargetRuleJSON,
			Entries:          entries,
			BasedOnReleaseID: basedOnReleaseID,
			Actor:            auditActor,
		})
		if createErr != nil {
			return createErr
		}
		release = created
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.JSON(w, http.StatusCreated, 0, "created", toReleaseView(release), traceID)
}

// ListReleases 处理 GET /config/v1/releases。
func (h *Handler) ListReleases(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	page, err := pagination.ParseWith(r, h.pageCfg)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	query := r.URL.Query()
	owner := strings.TrimSpace(query.Get("owner"))
	if owner == "" {
		owner = strings.TrimSpace(query.Get("created_by"))
	}
	releases, total, err := h.releases.List(r.Context(), domain.ReleaseListFilter{
		Env:       strings.TrimSpace(query.Get("env")),
		Namespace: strings.TrimSpace(query.Get("namespace")),
		Status:    domain.ReleaseStatus(strings.TrimSpace(query.Get("status"))),
		Keyword:   strings.TrimSpace(query.Get("keyword")),
		Owner:     owner,
	}, page.Limit(), page.Offset())
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	views := make([]releaseResponse, 0, len(releases))
	for _, release := range releases {
		views = append(views, toReleaseView(release))
	}
	apiresp.OK(w, releaseListResponse{
		Items: views, Total: total, Page: page.Page, PageSize: page.PageSize,
	}, traceID)
}

// GetRelease 处理 GET /config/v1/releases/{id}（release + items）。
func (h *Handler) GetRelease(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	release, err := h.releases.Get(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	items, err := h.releases.ListItems(r.Context(), id)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	view := toReleaseView(release)
	view.Items = make([]releaseItemView, 0, len(items))
	for _, item := range items {
		view.Items = append(view.Items, releaseItemView{
			ItemID:      formatID(item.ItemID),
			ItemVersion: item.ItemVersion,
			ConfigKey:   item.ConfigKey,
			ValueHash:   item.ValueHash,
		})
	}
	apiresp.OK(w, view, traceID)
}

// CancelRelease 处理 POST /config/v1/releases/{id}/cancel（CC-R-16）。
func (h *Handler) CancelRelease(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body cancelReleaseRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var release domain.Release
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		updated, cancelErr := h.releases.Cancel(ctx, id, body.Reason, auditActor)
		if cancelErr != nil {
			return cancelErr
		}
		release = updated
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toReleaseView(release), traceID)
}

// PublishRelease 处理 POST /config/v1/releases/{id}/publish。
func (h *Handler) PublishRelease(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body publishRequest
	if err := decodeOptionalJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var release domain.Release
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		updated, publishErr := h.releases.Publish(ctx, id, body.ExpectedPointerVersion, auditActor)
		if publishErr != nil {
			return publishErr
		}
		release = updated
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toReleaseView(release), traceID)
}

// RollbackRelease 处理 POST /config/v1/releases/{id}/rollback。
func (h *Handler) RollbackRelease(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	auditActor, err := actor(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	var body rollbackRequest
	if err := decodeJSON(r, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	var release domain.Release
	err = h.withinTx(r.Context(), func(ctx context.Context) error {
		updated, rollbackErr := h.releases.Rollback(ctx, app.RollbackInput{
			TargetReleaseID:        id,
			Reason:                 body.Reason,
			ExpectedPointerVersion: body.ExpectedPointerVersion,
			Actor:                  auditActor,
		})
		if rollbackErr != nil {
			return rollbackErr
		}
		release = updated
		return nil
	})
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toReleaseView(release), traceID)
}

// ---------------------------------------------------------------- helpers

// parseID 解析路径中的正整数主键。
func parseID(raw string) (int64, error) {
	return parsePositive(raw, "id")
}

// parsePositive 解析路径或请求体中的正整数（十进制字符串）。
func parsePositive(raw, field string) (int64, error) {
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value <= 0 {
		return 0, apperr.BadRequest("invalid " + field)
	}
	return value, nil
}

// parseOptionalID 解析可空雪花 ID 字符串；nil 或空白视为未传。
func parseOptionalID(raw *string, field string) (*int64, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	value, err := parsePositive(*raw, field)
	if err != nil {
		return nil, err
	}
	return &value, nil
}

// formatID 把域内 int64 雪花主键编码为 JSON 字符串。
func formatID(id int64) string {
	return strconv.FormatInt(id, 10)
}

// formatIDPtr 编码可空雪花主键；nil 保持 JSON null。
func formatIDPtr(id *int64) *string {
	if id == nil {
		return nil
	}
	formatted := formatID(*id)
	return &formatted
}

// decodeJSON 解析必需请求体：空 body 视为错误。
func decodeJSON(r *http.Request, dst any) error {
	return decodeBody(r, dst, true)
}

// decodeOptionalJSON 解析可选请求体：空 body 视为零值。
func decodeOptionalJSON(r *http.Request, dst any) error {
	return decodeBody(r, dst, false)
}

// decodeBody 统一处理大小限制、未知字段与尾随垃圾。
func decodeBody(r *http.Request, dst any, required bool) error {
	if r.Body == nil {
		if required {
			return errors.New("request body is required")
		}
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(dst)
	if errors.Is(err, io.EOF) {
		if required {
			return errors.New("request body is required")
		}
		return nil
	}
	if err != nil {
		return errors.New("invalid JSON body")
	}
	if decoder.More() {
		return errors.New("unexpected trailing data in body")
	}
	return nil
}

// formatTime 输出 UTC RFC3339；零值输出空串而不是 0001-01-01。
func formatTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

// formatTimePtr 输出可空时间。
func formatTimePtr(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := formatTime(*value)
	return &formatted
}
