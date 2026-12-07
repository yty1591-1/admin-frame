// Package install 提供隧道进程的安装 HTTP 面（/install/v1）。
//
// 鉴权靠一次性安装 token，不使用 X-Service-Identity（与 /internal/v1 分离）。
package install

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

const maxBodyBytes = 64 << 10

// Service 是安装面用例集合。
type Service interface {
	Bootstrap(ctx context.Context, token string) (app.BootstrapView, error)
	Manifest(ctx context.Context, token, arch, osName string) (app.ManifestView, error)
	ReportProgress(ctx context.Context, in app.ProgressInput) error
	Redeem(ctx context.Context, in app.RedeemInput) (app.RedeemResult, error)
}

// Handler 是 /install/v1 处理器。
type Handler struct {
	svc Service
}

// NewHandler 构造安装面 Handler。
func NewHandler(svc Service) (*Handler, error) {
	if svc == nil {
		return nil, errors.New("robotgateway install: service required")
	}
	return &Handler{svc: svc}, nil
}

// Register 挂载安装路由。
func Register(mux *http.ServeMux, h *Handler) {
	mux.Handle("GET /install/v1/bootstrap", http.HandlerFunc(h.Bootstrap))
	mux.Handle("GET /install/v1/manifest", http.HandlerFunc(h.Manifest))
	mux.Handle("POST /install/v1/progress", http.HandlerFunc(h.Progress))
	mux.Handle("POST /install/v1/redeem", http.HandlerFunc(h.Redeem))
}

type progressRequest struct {
	RobotID    string `json:"robot_id"`
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
	ReportedAt string `json:"reported_at"`
}

type redeemRequest struct {
	RobotID         string `json:"robot_id"`
	CertFingerprint string `json:"cert_fingerprint"`
	CSRPEM          string `json:"csr_pem"`
	GatewayVersion  string `json:"gateway_version"`
}

// Bootstrap 处理 GET /install/v1/bootstrap。
func (h *Handler) Bootstrap(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	token := extractToken(r)
	if token == "" {
		apiresp.FromError(w, apperr.Unauthorized("install token required"), traceID)
		return
	}
	view, err := h.svc.Bootstrap(r.Context(), token)
	if err != nil {
		apiresp.FromError(w, mapInstallError(err), traceID)
		return
	}
	hint := map[string]any{}
	if view.MinVersion != "" {
		hint["min_version"] = view.MinVersion
	}
	if view.ForceUpdate {
		hint["force_update"] = true
	}
	payload := map[string]any{
		"robot_id":              view.RobotID,
		"expected_stages":       view.ExpectedStages,
		"expires_at":            view.ExpiresAt.UTC().Format(time.RFC3339Nano),
		"ttl_seconds_remaining": view.TTLSecondsRemaining,
	}
	if len(hint) > 0 {
		payload["manifest_hint"] = hint
	}
	// 成功体按 OpenAPI 为扁平 schema；错误仍走 ErrorEnvelope。
	writeOK(w, payload)
}

// Manifest 处理 GET /install/v1/manifest。
func (h *Handler) Manifest(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	token := extractToken(r)
	if token == "" {
		apiresp.FromError(w, apperr.Unauthorized("install token required"), traceID)
		return
	}
	view, err := h.svc.Manifest(r.Context(), token, r.URL.Query().Get("arch"), r.URL.Query().Get("os"))
	if err != nil {
		apiresp.FromError(w, mapInstallError(err), traceID)
		return
	}
	writeOK(w, map[string]any{
		"version":      view.Version,
		"artifact_url": view.ArtifactURL,
		"sha256":       view.SHA256,
		"sig":          view.Sig,
		"min_version":  view.MinVersion,
		"force_update": view.ForceUpdate,
		"arch":         view.Arch,
		"os":           view.OS,
		"mirrored":     view.Mirrored,
	})
}

// Progress 处理 POST /install/v1/progress。
func (h *Handler) Progress(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	token := extractToken(r)
	if token == "" {
		apiresp.FromError(w, apperr.Unauthorized("install token required"), traceID)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var body progressRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid progress body"), traceID)
		return
	}
	var reportedAt time.Time
	if strings.TrimSpace(body.ReportedAt) != "" {
		parsed, err := time.Parse(time.RFC3339Nano, body.ReportedAt)
		if err != nil {
			parsed, err = time.Parse(time.RFC3339, body.ReportedAt)
		}
		if err != nil {
			apiresp.FromError(w, apperr.BadRequest("invalid reported_at"), traceID)
			return
		}
		reportedAt = parsed.UTC()
	}
	if err := h.svc.ReportProgress(r.Context(), app.ProgressInput{
		Token: token, RobotID: body.RobotID, Stage: body.Stage, Status: body.Status,
		Detail: body.Detail, ReportedAt: reportedAt,
	}); err != nil {
		apiresp.FromError(w, mapInstallError(err), traceID)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Redeem 处理 POST /install/v1/redeem。
func (h *Handler) Redeem(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	token := extractToken(r)
	if token == "" {
		apiresp.FromError(w, apperr.Unauthorized("install token required"), traceID)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	var body redeemRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid redeem body"), traceID)
		return
	}
	result, err := h.svc.Redeem(r.Context(), app.RedeemInput{
		Token:           token,
		RobotID:         body.RobotID,
		CertFingerprint: body.CertFingerprint,
		GatewayVersion:  body.GatewayVersion,
	})
	if err != nil {
		apiresp.FromError(w, mapInstallError(err), traceID)
		return
	}
	writeOK(w, map[string]any{
		"robot_id":    result.RobotID,
		"bound":       result.Bound,
		"redeemed_at": result.RedeemedAt.UTC().Format(time.RFC3339Nano),
	})
}

// writeOK 写入扁平成功 JSON（非 Admin 统一信封），对齐 robot-tunnel-install.yaml。
func writeOK(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(payload)
}

func extractToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func mapInstallError(err error) error {
	switch {
	case errors.Is(err, domain.ErrInstallLinkNotFound):
		return apperr.NotFound("install link not found")
	case errors.Is(err, domain.ErrInstallLinkExpired), errors.Is(err, domain.ErrInstallLinkRedeemed),
		errors.Is(err, domain.ErrDeviceDisabled):
		return apperr.Forbidden(err.Error())
	case errors.Is(err, domain.ErrCertificateConflict):
		return apperr.Conflict("certificate fingerprint conflict")
	case errors.Is(err, app.ErrInstallVersionTooLow):
		return apperr.Forbidden("gateway version below install baseline")
	case errors.Is(err, app.ErrInstallArtifactUnavailable):
		return apperr.NotFound("install artifact unavailable")
	case errors.Is(err, app.ErrInstallProgressUnavailable):
		return apperr.Unavailable("install progress unavailable")
	case errors.Is(err, app.ErrInvalidInstallRequest), errors.Is(err, domain.ErrInvalidDevice),
		errors.Is(err, domain.ErrInvalidInstallLink), errors.Is(err, domain.ErrInvalidInstallProgress):
		return apperr.BadRequest("invalid install request")
	case errors.Is(err, domain.ErrDeviceNotFound):
		return apperr.NotFound("robot device not found")
	default:
		return apperr.Internal("install request failed", err)
	}
}
