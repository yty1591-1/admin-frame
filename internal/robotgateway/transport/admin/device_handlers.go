package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

type deviceResponse struct {
	RobotID                string    `json:"robot_id"`
	TenantID               string    `json:"tenant_id"`
	CertificateFingerprint string    `json:"certificate_fingerprint"`
	Profile                string    `json:"profile"`
	Status                 string    `json:"status"`
	CreatedAt              time.Time `json:"created_at"`
	UpdatedAt              time.Time `json:"updated_at"`
}

// deviceStatusResponse 是启停接口响应；停用时附带 tunnel_disconnect。
type deviceStatusResponse struct {
	deviceResponse
	TunnelDisconnect string `json:"tunnel_disconnect,omitempty"`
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
	ModelCode              string `json:"model_code"`
	RobotID                string `json:"robot_id"`
	TenantID               string `json:"tenant_id"`
	CertificateFingerprint string `json:"certificate_fingerprint"`
	Profile                string `json:"profile"`
}

type statusRequest struct {
	Status string `json:"status"`
}

type installLinkRequest struct {
	TTLSeconds int `json:"ttl_seconds"`
}

type installLinkResponse struct {
	RobotID         string    `json:"robot_id"`
	InstallURL      string    `json:"install_url"`
	ExpiresAt       time.Time `json:"expires_at"`
	Stage0Command   string    `json:"stage0_command,omitempty"`
	Stage0Available bool      `json:"stage0_available"`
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

type deviceModelResponse struct {
	Code           string `json:"model_code"`
	Name           string `json:"name"`
	DefaultProfile string `json:"default_profile"`
	Status         string `json:"status"`
}

type deviceModelListResponse struct {
	Items []deviceModelResponse `json:"items"`
}

// ListModels 处理 GET /admin/v1/robots/models（只读；写操作留给后续 CRUD）。
func (h *Handler) ListModels(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	models, err := h.devices.ListModels(r.Context())
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]deviceModelResponse, 0, len(models))
	for _, m := range models {
		items = append(items, deviceModelResponse{
			Code:           m.Code,
			Name:           m.Name,
			DefaultProfile: m.DefaultProfile,
			Status:         string(m.Status),
		})
	}
	apiresp.OK(w, deviceModelListResponse{Items: items}, traceID)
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
		ModelCode:              body.ModelCode,
		RobotID:                body.RobotID,
		TenantID:               body.TenantID,
		CertificateFingerprint: body.CertificateFingerprint,
		Profile:                body.Profile,
	})
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	attrs := map[string]string{
		"tenant_id":   device.TenantID,
		"profile":     device.Profile,
		"cert_sha256": device.CertificateFingerprint,
	}
	if model := strings.TrimSpace(body.ModelCode); model != "" {
		attrs["model_code"] = strings.ToUpper(model)
	}
	if err := h.emit(r, ActionDeviceRegister, device.RobotID, attrs); err != nil {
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
		TenantID:  query.Get("tenant_id"),
		Status:    query.Get("status"),
		Keyword:   query.Get("keyword"),
		ModelCode: query.Get("model_code"),
		Limit:     pageSize,
		Offset:    pageOffset(page, pageSize),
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
//
// 顺序固定为「库侧启停 → 停用时踢线 → 审计」：库侧状态是权威结果；踢线可能
// 因隧道未配置或设备离线失败，不能回滚库状态，结果经 tunnel_disconnect 暴露。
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
	attrs := map[string]string{"status": string(device.Status)}
	resp := deviceStatusResponse{deviceResponse: toDeviceResponse(device)}
	if device.Status == domain.DeviceDisabled {
		disconnect := h.dispatchDisconnect(r.Context(), device.RobotID)
		resp.TunnelDisconnect = disconnect
		attrs["tunnel_disconnect"] = disconnect
	}
	if err := h.emit(r, ActionDeviceStatus, device.RobotID, attrs); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, resp, traceID)
}

// CreateInstallLink 处理 POST /admin/v1/robots/devices/{robot_id}/install-links。
func (h *Handler) CreateInstallLink(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.install == nil {
		apiresp.FromError(w, apperr.Unavailable("install link issuer unavailable"), traceID)
		return
	}
	var body installLinkRequest
	if r.Body != nil && r.ContentLength != 0 {
		if err := decodeJSON(w, r, &body); err != nil {
			apiresp.FromError(w, err, traceID)
			return
		}
	} else if r.Body != nil {
		_ = r.Body.Close()
	}
	issued, err := h.install.IssueLink(r.Context(), r.PathValue("robot_id"), body.TTLSeconds)
	if err != nil {
		apiresp.FromError(w, mapInstallError(err), traceID)
		return
	}
	if err := h.emit(r, ActionDeviceInstallLink, issued.RobotID, map[string]string{
		"expires_at": issued.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.JSON(w, http.StatusCreated, 0, "ok", installLinkResponse{
		RobotID:         issued.RobotID,
		InstallURL:      issued.InstallURL,
		ExpiresAt:       issued.ExpiresAt.UTC(),
		Stage0Command:   issued.Stage0Command,
		Stage0Available: issued.Stage0Available,
	}, traceID)
}

type installStatusResponse struct {
	RobotID          string     `json:"robot_id"`
	CertificateBound bool       `json:"certificate_bound"`
	HasLink          bool       `json:"has_link"`
	LinkExpiresAt    *time.Time `json:"link_expires_at,omitempty"`
	LinkRedeemed     bool       `json:"link_redeemed"`
	HasProgress      bool       `json:"has_progress"`
	Stage            string     `json:"stage,omitempty"`
	Status           string     `json:"status,omitempty"`
	Detail           string     `json:"detail,omitempty"`
	ReportedAt       *time.Time `json:"reported_at,omitempty"`
}

// GetInstallStatus 处理 GET /admin/v1/robots/devices/{robot_id}/install-status。
func (h *Handler) GetInstallStatus(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	if h.install == nil {
		apiresp.FromError(w, apperr.Unavailable("install status unavailable"), traceID)
		return
	}
	view, err := h.install.InstallStatus(r.Context(), r.PathValue("robot_id"))
	if err != nil {
		apiresp.FromError(w, mapInstallError(err), traceID)
		return
	}
	apiresp.OK(w, installStatusResponse{
		RobotID:          view.RobotID,
		CertificateBound: view.CertificateBound,
		HasLink:          view.HasLink,
		LinkExpiresAt:    view.LinkExpiresAt,
		LinkRedeemed:     view.LinkRedeemed,
		HasProgress:      view.HasProgress,
		Stage:            view.Stage,
		Status:           view.Status,
		Detail:           view.Detail,
		ReportedAt:       view.ReportedAt,
	}, traceID)
}

func mapInstallError(err error) error {
	switch {
	case errors.Is(err, domain.ErrDeviceNotFound):
		return apperr.NotFound("robot device not found")
	case errors.Is(err, app.ErrInvalidInstallRequest):
		return apperr.BadRequest("invalid install link request")
	case errors.Is(err, app.ErrInstallBaseURL):
		return apperr.Unavailable("install public base URL not configured")
	default:
		return mapError(err)
	}
}

// dispatchDisconnect 停用时踢线并返回结果分类（sent/offline/unconfigured/failed）。
func (h *Handler) dispatchDisconnect(ctx context.Context, robotID string) string {
	if h.tunnel == nil {
		return "unconfigured"
	}
	result, err := h.tunnel.DisconnectSession(ctx, robotID)
	if err == nil {
		switch strings.TrimSpace(result) {
		case "sent", "offline":
			return result
		default:
			slog.ErrorContext(ctx, "robotgateway disconnect returned unexpected result",
				"robot_id", robotID, "result", result)
			return "failed"
		}
	}
	if errors.Is(err, app.ErrSessionUnavailable) || isSessionUnavailable(err) {
		return "offline"
	}
	slog.ErrorContext(ctx, "robotgateway session disconnect failed", "robot_id", robotID, "error", err)
	return "failed"
}
