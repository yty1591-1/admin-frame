package admin

import (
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
