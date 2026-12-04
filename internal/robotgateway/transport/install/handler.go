// Package install 提供隧道进程的安装兑换 HTTP 面（/install/v1）。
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

// Redeemer 兑换安装链接。
type Redeemer interface {
	Redeem(ctx context.Context, in app.RedeemInput) (app.RedeemResult, error)
}

// Handler 是 /install/v1 处理器。
type Handler struct {
	redeem Redeemer
}

// NewHandler 构造安装面 Handler。
func NewHandler(redeem Redeemer) (*Handler, error) {
	if redeem == nil {
		return nil, errors.New("robotgateway install: redeemer required")
	}
	return &Handler{redeem: redeem}, nil
}

// Register 挂载安装路由。
func Register(mux *http.ServeMux, h *Handler) {
	mux.Handle("POST /install/v1/redeem", http.HandlerFunc(h.Redeem))
}

type redeemRequest struct {
	RobotID         string `json:"robot_id"`
	CertFingerprint string `json:"cert_fingerprint"`
	CSRPEM          string `json:"csr_pem"`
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
	result, err := h.redeem.Redeem(r.Context(), app.RedeemInput{
		Token:           token,
		RobotID:         body.RobotID,
		CertFingerprint: body.CertFingerprint,
	})
	if err != nil {
		apiresp.FromError(w, mapRedeemError(err), traceID)
		return
	}
	apiresp.OK(w, map[string]any{
		"robot_id":     result.RobotID,
		"bound":        result.Bound,
		"redeemed_at":  result.RedeemedAt.UTC().Format(time.RFC3339Nano),
	}, traceID)
}

func extractToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) >= 7 && strings.EqualFold(auth[:7], "Bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return strings.TrimSpace(r.URL.Query().Get("token"))
}

func mapRedeemError(err error) error {
	switch {
	case errors.Is(err, domain.ErrInstallLinkNotFound):
		return apperr.NotFound("install link not found")
	case errors.Is(err, domain.ErrInstallLinkExpired), errors.Is(err, domain.ErrInstallLinkRedeemed),
		errors.Is(err, domain.ErrDeviceDisabled):
		return apperr.Forbidden(err.Error())
	case errors.Is(err, domain.ErrCertificateConflict):
		return apperr.Conflict("certificate fingerprint conflict")
	case errors.Is(err, app.ErrInvalidInstallRequest), errors.Is(err, domain.ErrInvalidDevice),
		errors.Is(err, domain.ErrInvalidInstallLink):
		return apperr.BadRequest("invalid redeem request")
	case errors.Is(err, domain.ErrDeviceNotFound):
		return apperr.NotFound("robot device not found")
	default:
		return apperr.Internal("install redeem failed", err)
	}
}
