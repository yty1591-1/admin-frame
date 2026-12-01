// Package admin 是机器人网关的平台侧管理 Handler（设备注册表与验签公钥）。
//
// 只暴露 A 端治理动作：设备登记、启停与公钥预置 / 吊销。
// B 端的 token 签发在 transport/biz，两者共用 app 层用例但权限点不同
// （robot:device:* / robot:keys:* 为 admin，scope 授权码为 biz）。
package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

const maxRequestBodyBytes = 64 << 10

// 审计动作常量引用 shared/audit：与 docs/audit/EVENTS.md 由门禁双向校验。
const (
	ActionDeviceRegister = audit.ActionRobotDeviceRegister
	ActionDeviceStatus   = audit.ActionRobotDeviceStatus
	ActionKeysStage      = audit.ActionRobotKeysStage
	ActionKeysRevoke     = audit.ActionRobotKeysRevoke
)

// DeviceService 是 handler 依赖的设备用例。
type DeviceService interface {
	Register(ctx context.Context, in app.DeviceRegistration) (domain.Device, error)
	Get(ctx context.Context, robotID string) (domain.Device, error)
	List(ctx context.Context, query app.DeviceListQuery) ([]domain.Device, int, error)
	SetStatus(ctx context.Context, robotID, status string) (domain.Device, error)
}

// KeySetService 是 handler 依赖的公钥治理用例。
type KeySetService interface {
	Stage(ctx context.Context, robotID, version, jwks string) (domain.KeySet, error)
	Versions(ctx context.Context, robotID string) ([]domain.KeySetVersion, error)
	RevokeAll(ctx context.Context, robotID string) error
}

// IDGenerator 生成审计事件 ID。
type IDGenerator interface{ NextString() (string, error) }

// Handler 是机器人网关 A 端 Handler。
type Handler struct {
	devices DeviceService
	keys    KeySetService
	audit   audit.Emitter
	ids     IDGenerator
	service string
	now     func() time.Time
	// tunnel 是可选能力：配置了隧道内部接口时才下发吊销，未配置时只做库侧吊销。
	tunnel TunnelKeyDispatcher
	// versions 是可选能力：装配了台账仓储时暴露版本只读接口。
	versions DeviceLedgerService
}

// DeviceLedgerService 是 A 端设备版本台账只读用例。
//
// 只读是真约束：台账由隧道进程在设备登录时写穿，管理面写入会被下一次登录覆盖，
// 表现为「平台改了却不生效」。
type DeviceLedgerService interface {
	// Get 查询单台设备的版本台账。
	Get(ctx context.Context, robotID string) (domain.DeviceLedgerEntry, error)
	// List 分页查询台账。
	List(ctx context.Context, filter domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error)
	// Distribution 返回 profile × 固件版本的设备数分布。
	Distribution(ctx context.Context) ([]domain.DeviceLedgerBucket, error)
}

// TunnelKeyDispatcher 把密钥动作下发到隧道进程（ADR-0021）。
//
// 用接口而不是直接依赖客户端包：管理面只关心「下发成功/无在线会话/失败」，
// 传输细节（HTTP、身份头、错误码）留在客户端实现里。
type TunnelKeyDispatcher interface {
	// RevokeKeys 下发 auth.revoke_keys。
	RevokeKeys(ctx context.Context, robotID string) error
	// ProvisionKeys 重新下发 auth.keys。
	ProvisionKeys(ctx context.Context, robotID string) error
}

// HandlerOptions 构造参数。
type HandlerOptions struct {
	Devices DeviceService
	Keys    KeySetService
	Audit   audit.Emitter
	IDs     IDGenerator
	Service string
	Now     func() time.Time
	// Tunnel 为空表示未配置隧道内部接口：吊销只落库，响应标记 dispatch=unconfigured。
	Tunnel TunnelKeyDispatcher
	// Versions 为空表示未装配台账仓储：版本只读路由不注册。
	Versions DeviceLedgerService
}

// NewHandler 构造 Handler。
func NewHandler(o HandlerOptions) (*Handler, error) {
	if o.Devices == nil || o.Keys == nil || o.Audit == nil || o.IDs == nil || strings.TrimSpace(o.Service) == "" {
		return nil, errors.New("robotgateway admin handler requires devices, keys, audit, ids and service")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Handler{
		devices: o.Devices, keys: o.Keys, audit: o.Audit, ids: o.IDs,
		service: o.Service, now: o.Now, tunnel: o.Tunnel, versions: o.Versions,
	}, nil
}

type deviceResponse struct {
	RobotID                string    `json:"robot_id"`
	TenantID               string    `json:"tenant_id"`
	CertificateFingerprint string    `json:"certificate_fingerprint"`
	Profile                string    `json:"profile"`
	Status                 string    `json:"status"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

type deviceListResponse struct {
	Items    []deviceResponse `json:"items"`
	Total    int              `json:"total"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
}

type keySetVersionResponse struct {
	RobotID   string    `json:"robot_id"`
	Version   string    `json:"version"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type registerRequest struct {
	RobotID                string `json:"robot_id"`
	TenantID               string `json:"tenant_id"`
	CertificateFingerprint string `json:"certificate_fingerprint"`
	Profile                string `json:"profile"`
}

type statusRequest struct {
	Status string `json:"status"`
}

type stageKeysRequest struct {
	Version string `json:"version"`
	JWKS    string `json:"jwks"`
}

func toDeviceResponse(d domain.Device) deviceResponse {
	return deviceResponse{
		RobotID:                d.RobotID,
		TenantID:               d.TenantID,
		CertificateFingerprint: d.CertificateFingerprint,
		Profile:                d.Profile,
		Status:                 string(d.Status),
		CreatedAt:              d.CreatedAt.UTC(),
		UpdatedAt:              d.UpdatedAt.UTC(),
	}
}

// Register 处理 POST /admin/v1/robots/devices。
func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	var body registerRequest
	if err := decodeJSON(w, r, &body); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	device, err := h.devices.Register(r.Context(), app.DeviceRegistration{
		RobotID:                body.RobotID,
		TenantID:               body.TenantID,
		CertificateFingerprint: body.CertificateFingerprint,
		Profile:                body.Profile,
	})
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	if err := h.emit(r, ActionDeviceRegister, device.RobotID, map[string]string{
		"tenant_id":   device.TenantID,
		"profile":     device.Profile,
		"cert_sha256": device.CertificateFingerprint,
	}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.JSON(w, http.StatusCreated, 0, "ok", toDeviceResponse(device), traceID)
}

// List 处理 GET /admin/v1/robots/devices。
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	query := r.URL.Query()
	page, pageSize, err := parsePagination(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	devices, total, err := h.devices.List(r.Context(), app.DeviceListQuery{
		TenantID: query.Get("tenant_id"),
		Status:   query.Get("status"),
		Keyword:  query.Get("keyword"),
		Limit:    pageSize,
		Offset:   pageOffset(page, pageSize),
	})
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]deviceResponse, 0, len(devices))
	for _, d := range devices {
		items = append(items, toDeviceResponse(d))
	}
	apiresp.OK(w, deviceListResponse{Items: items, Total: total, Page: page, PageSize: pageSize}, traceID)
}

// Get 处理 GET /admin/v1/robots/devices/{robot_id}。
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	device, err := h.devices.Get(r.Context(), r.PathValue("robot_id"))
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	apiresp.OK(w, toDeviceResponse(device), traceID)
}

// SetStatus 处理 POST /admin/v1/robots/devices/{robot_id}/status。
func (h *Handler) SetStatus(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	var body statusRequest
	if err := decodeJSON(w, r, &body); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	// 请求体枚举在 transport 边界先挡掉：service 也会校验，
	// 但这里是 OpenAPI 契约里声明的 allowable values，早失败能避免
	// 无意义的下游调用与审计噪音。
	switch strings.TrimSpace(body.Status) {
	case string(domain.DeviceActive), string(domain.DeviceDisabled):
	default:
		apiresp.FromError(w, apperr.BadRequest("status must be active or disabled"), traceID)
		return
	}
	device, err := h.devices.SetStatus(r.Context(), r.PathValue("robot_id"), body.Status)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	if err := h.emit(r, ActionDeviceStatus, device.RobotID, map[string]string{"status": string(device.Status)}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, toDeviceResponse(device), traceID)
}

// StageKeys 处理 POST /admin/v1/robots/{robot_id}/keys。
func (h *Handler) StageKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	var body stageKeysRequest
	if err := decodeJSON(w, r, &body); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	set, err := h.keys.Stage(r.Context(), r.PathValue("robot_id"), body.Version, body.JWKS)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	// 只记录版本与 kid 数量，不记录 JWKS 本体（虽为公钥，仍避免大字段入审计）。
	if err := h.emit(r, ActionKeysStage, set.RobotID, map[string]string{
		"version":   set.Version,
		"key_count": strconv.Itoa(len(set.JWKS)),
	}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	// 状态从库里的真实值回读，不硬编码 provisioning：首版密钥预置即激活，
	// 若响应仍写 provisioning，调用方会以为「还需激活」而重复预置或手工改库。
	status := domain.KeySetProvisioning
	if versions, vErr := h.keys.Versions(r.Context(), set.RobotID); vErr == nil {
		for _, version := range versions {
			if version.Version == set.Version {
				status = version.Status
				break
			}
		}
	}
	apiresp.JSON(w, http.StatusCreated, 0, "ok", keySetVersionResponse{
		RobotID: set.RobotID, Version: set.Version, Status: string(status), CreatedAt: set.UpdatedAt.UTC(),
	}, traceID)
}

// ListKeys 处理 GET /admin/v1/robots/{robot_id}/keys。
func (h *Handler) ListKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	versions, err := h.keys.Versions(r.Context(), r.PathValue("robot_id"))
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]keySetVersionResponse, 0, len(versions))
	for _, v := range versions {
		items = append(items, keySetVersionResponse{
			RobotID: v.RobotID, Version: v.Version, Status: string(v.Status), CreatedAt: v.CreatedAt.UTC(),
		})
	}
	apiresp.OK(w, map[string]any{"items": items, "total": len(items)}, traceID)
}

// RevokeKeys 处理 DELETE /admin/v1/robots/{robot_id}/keys。
//
// 顺序固定为「库侧吊销 → 审计 → 隧道下发」：库侧吊销是权威结果，设备下发
// 可能因设备离线失败，此时不能在库里回滚（设备下次上线仍必须拿到吊销结论）。
// 因此下发结果通过响应字段与审计属性暴露，而不是把整条请求判为失败——否则
// 调用方会以为没吊销成功而重复重试。
func (h *Handler) RevokeKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if err := h.keys.RevokeAll(r.Context(), robotID); err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	dispatch := h.dispatchKeys(r.Context(), robotID, true)
	if err := h.emit(r, ActionKeysRevoke, robotID, map[string]string{"scope": "all", "tunnel_dispatch": dispatch}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, revokeKeysResponse{RobotID: robotID, Status: "revoked", TunnelDispatch: dispatch}, traceID)
}

type revokeKeysResponse struct {
	RobotID string `json:"robot_id"`
	Status  string `json:"status"`
	// TunnelDispatch 取值：sent / unconfigured / offline / failed。
	TunnelDispatch string `json:"tunnel_dispatch"`
}

// sessionUnavailable 由隧道客户端错误实现，管理面据此判断「设备离线」，
// 不必依赖具体客户端包的类型。
type sessionUnavailable interface {
	SessionUnavailable() bool
}

func isSessionUnavailable(err error) bool {
	var target sessionUnavailable
	return errors.As(err, &target) && target.SessionUnavailable()
}

// dispatchKeys 执行隧道下发并返回结果分类。
func (h *Handler) dispatchKeys(ctx context.Context, robotID string, revoke bool) string {
	if h.tunnel == nil {
		return "unconfigured"
	}
	var err error
	if revoke {
		err = h.tunnel.RevokeKeys(ctx, robotID)
	} else {
		err = h.tunnel.ProvisionKeys(ctx, robotID)
	}
	if err == nil {
		return "sent"
	}
	if errors.Is(err, app.ErrSessionUnavailable) || isSessionUnavailable(err) {
		// 设备离线属于正常业务状态：库侧已吊销，等设备上线重新登录时按库状态生效。
		return "offline"
	}
	slog.ErrorContext(ctx, "robotgateway keys dispatch failed", "robot_id", robotID, "revoke", revoke, "error", err)
	return "failed"
}

// emit 写一条 A 端审计事件。
func (h *Handler) emit(r *http.Request, action, robotID string, attrs map[string]string) error {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		return apperr.Unauthorized("authentication required")
	}
	eventID, err := h.ids.NextString()
	if err != nil {
		return apperr.Internal("audit unavailable", err)
	}
	event := audit.Event{
		EventID:      eventID,
		Action:       action,
		ActorID:      principal.SubjectID,
		ActorType:    "user",
		Channel:      string(principal.Channel),
		MerchantID:   principal.MerchantID,
		ResourceType: "robot",
		ResourceID:   robotID,
		Outcome:      audit.OutcomeSuccess,
		OccurredAt:   h.now().UTC(),
		TraceID:      traceID,
		Service:      h.service,
		Attrs:        attrs,
	}
	if err := h.audit.Emit(r.Context(), event); err != nil {
		return apperr.Internal("audit unavailable", err)
	}
	return nil
}

// mapError 把领域错误映射为对外错误码，避免内部细节泄露到响应体。
func mapError(err error) error {
	switch {
	case errors.Is(err, domain.ErrDeviceNotFound):
		return apperr.NotFound("robot device not found")
	case errors.Is(err, domain.ErrDeviceConflict):
		return apperr.Conflict("robot device already exists")
	case errors.Is(err, domain.ErrLedgerEntryNotFound):
		return apperr.NotFound("device version ledger entry not found")
	case errors.Is(err, domain.ErrInvalidDevice),
		errors.Is(err, domain.ErrInvalidJWKS),
		errors.Is(err, app.ErrInvalidDeviceRequest),
		errors.Is(err, app.ErrInvalidKeySetRequest),
		errors.Is(err, app.ErrDeviceListLimit):
		return apperr.BadRequest(err.Error())
	case errors.Is(err, app.ErrDeviceMissing):
		return apperr.NotFound("robot device not found")
	default:
		return err
	}
}

func parseInt(raw string, fallback int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	return value, nil
}

// decodeJSON 解析必需请求体：限制大小、拒绝未知字段与多余尾随内容。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return apperr.BadRequest("request body is required")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return apperr.BadRequest("invalid request body")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return apperr.BadRequest("invalid request body")
	}
	return nil
}

// deviceVersionResponse 是版本台账的单条响应。
type deviceVersionResponse struct {
	RobotID         string    `json:"robot_id"`
	FirmwareVersion string    `json:"firmware_version"`
	FirmwareKnown   bool      `json:"firmware_known"`
	ROSProfile      string    `json:"ros_profile"`
	ProfileKnown    bool      `json:"profile_known"`
	ROSDistro       string    `json:"ros_distro,omitempty"`
	DistroKnown     bool      `json:"distro_known"`
	Issues          []string  `json:"issues"`
	ObservedAt      time.Time `json:"observed_at"`
}

// GetVersion 处理 GET /admin/v1/robots/devices/{robot_id}/version。
func (h *Handler) GetVersion(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	entry, err := h.versions.Get(r.Context(), r.PathValue("robot_id"))
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	apiresp.OK(w, toVersionResponse(entry), traceID)
}

// ListVersions 处理 GET /admin/v1/robots/versions。
func (h *Handler) ListVersions(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	page, pageSize, err := parsePagination(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	entries, total, err := h.versions.List(r.Context(), domain.DeviceLedgerFilter{
		ROSProfile:      strings.TrimSpace(r.URL.Query().Get("ros_profile")),
		FirmwareVersion: strings.TrimSpace(r.URL.Query().Get("firmware_version")),
		Limit:           pageSize,
		Offset:          pageOffset(page, pageSize),
	})
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]deviceVersionResponse, 0, len(entries))
	for _, entry := range entries {
		items = append(items, toVersionResponse(entry))
	}
	apiresp.OK(w, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize}, traceID)
}

// versionBucketResponse 是版本分布的一档。
type versionBucketResponse struct {
	ROSProfile      string `json:"ros_profile"`
	FirmwareVersion string `json:"firmware_version"`
	FirmwareKnown   bool   `json:"firmware_known"`
	Count           int    `json:"count"`
}

// VersionSummary 处理 GET /admin/v1/robots/versions/summary。
//
// 灰度决策的数据源：按 profile × 固件版本给出设备数，未知版本单独成档
// （firmware_known=false），避免把旧固件混进 0.1.0 的计数里。
func (h *Handler) VersionSummary(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	buckets, err := h.versions.Distribution(r.Context())
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]versionBucketResponse, 0, len(buckets))
	total := 0
	for _, bucket := range buckets {
		total += bucket.Count
		items = append(items, versionBucketResponse{
			ROSProfile: bucket.ROSProfile, FirmwareVersion: bucket.FirmwareVersion,
			FirmwareKnown: bucket.FirmwareKnown, Count: bucket.Count,
		})
	}
	apiresp.OK(w, map[string]any{"items": items, "total": total}, traceID)
}

// parsePagination 解析 page / page_size（API-05：列表强制分页，上限 100）。
//
// 超限直接拒绝而不是夹紧：调用方按自己的分页循环翻页时，被静默夹紧会
// 让它以为「这一页就是能取到的全部」，与它算出的偏移不一致，表现为漏数据
// 而没有任何报错。
func parsePagination(r *http.Request) (page, pageSize int, err error) {
	query := r.URL.Query()
	page, err = parseInt(query.Get("page"), 1)
	if err != nil || page < 1 {
		return 0, 0, apperr.BadRequest("invalid page")
	}
	pageSize, err = parseInt(query.Get("page_size"), 20)
	if err != nil {
		return 0, 0, apperr.BadRequest("invalid page_size")
	}
	if pageSize < 1 || pageSize > 100 {
		return 0, 0, apperr.BadRequest("page_size must be between 1 and 100")
	}
	return page, pageSize, nil
}

// pageOffset 把 1-based 页码换算成仓储层的 0-based 偏移。
func pageOffset(page, pageSize int) int {
	return (page - 1) * pageSize
}

func toVersionResponse(entry domain.DeviceLedgerEntry) deviceVersionResponse {
	issues := entry.Issues
	if issues == nil {
		issues = []string{}
	}
	return deviceVersionResponse{
		RobotID: entry.RobotID, FirmwareVersion: entry.FirmwareVersion, FirmwareKnown: entry.FirmwareKnown,
		ROSProfile: entry.ROSProfile, ProfileKnown: entry.ProfileKnown,
		ROSDistro: entry.ROSDistro, DistroKnown: entry.DistroKnown,
		Issues: issues, ObservedAt: entry.ObservedAt.UTC(),
	}
}
