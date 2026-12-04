// Package rest 提供机器人访问令牌签发的 HTTP 处理。
package rest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

const maxTokenRequestBytes = 16 << 10

// TokenIssuer 签发、吊销机器人访问 JWT，并查询可申请能力。
type TokenIssuer interface {
	Issue(context.Context, app.TokenIssueRequest) (app.IssuedToken, error)
	Revoke(context.Context, app.TokenRevokeRequest) (app.RevokedToken, error)
	Capabilities(ctx context.Context, subject, tenantID, robotID string) (app.RobotCapabilities, error)
}

// PermissionProvider 查询主体对目标机器人的已授权能力码。
type PermissionProvider interface {
	AuthorizedScopes(ctx context.Context, subject, tenantID, robotID string) ([]string, error)
}

// EventIDGenerator 生成审计事件 ID。
type EventIDGenerator interface{ NextString() (string, error) }

// Handler 处理 B/A 端机器人令牌签发请求。
type Handler struct {
	issuer      TokenIssuer
	permissions PermissionProvider
	audit       audit.Emitter
	ids         EventIDGenerator
	service     string
	now         func() time.Time
}

// HandlerOptions 构造令牌 Handler 的依赖。
type HandlerOptions struct {
	Issuer      TokenIssuer
	Permissions PermissionProvider
	Audit       audit.Emitter
	IDs         EventIDGenerator
	Service     string
	Now         func() time.Time
}

// NewHandler 校验依赖并构造令牌 Handler。
func NewHandler(o HandlerOptions) (*Handler, error) {
	if o.Issuer == nil || o.Permissions == nil || o.Audit == nil || o.IDs == nil || strings.TrimSpace(o.Service) == "" {
		return nil, errors.New("robotgateway token handler dependencies required")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Handler{o.Issuer, o.Permissions, o.Audit, o.IDs, o.Service, o.Now}, nil
}

type issueRequest struct {
	RobotID    string   `json:"robot_id"`
	Scopes     []string `json:"scopes"`
	ProofJKT   string   `json:"proof_jkt"`
	TTLSeconds int64    `json:"ttl_seconds"`
}
type issueResponse struct {
	AccessToken string    `json:"access_token"`
	TokenType   string    `json:"token_type"`
	JTI         string    `json:"jti"`
	Scopes      []string  `json:"scopes"`
	ExpiresAt   time.Time `json:"expires_at"`
}

// Issue 处理 POST 签发请求并完成权限校验与审计。
func (h *Handler) Issue(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	p, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(p.SubjectID) == "" {
		apiresp.FromError(w, apperr.Unauthorized("authentication required"), traceID)
		return
	}
	if p.Channel != auth.ChannelBiz && p.Channel != auth.ChannelAdmin {
		apiresp.FromError(w, apperr.Forbidden("channel not allowed to issue robot tokens"), traceID)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		apiresp.FromError(w, apperr.BadRequest("method not allowed"), traceID)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTokenRequestBytes)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var req issueRequest
	if err := d.Decode(&req); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid request body"), traceID)
		return
	}
	if err := d.Decode(&struct{}{}); err != io.EOF {
		apiresp.FromError(w, apperr.BadRequest("invalid request body"), traceID)
		return
	}
	tenant := p.CurrentTenant()
	if tenant == "" {
		tenant = p.MerchantID
	}
	if tenant == "" {
		apiresp.FromError(w, apperr.Forbidden("tenant context required"), traceID)
		return
	}
	requested, err := domain.ParseScopes(req.Scopes)
	if err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid scope set"), traceID)
		return
	}
	scopeNames := scopeStrings(requested)
	authorized, err := h.permissions.AuthorizedScopes(r.Context(), p.SubjectID, tenant, strings.TrimSpace(req.RobotID))
	if err != nil {
		apiresp.FromError(w, apperr.Internal("authorization unavailable", err), traceID)
		return
	}
	allowed := map[string]struct{}{}
	for _, s := range authorized {
		allowed[s] = struct{}{}
	}
	for _, s := range scopeNames {
		if _, exists := allowed[s]; !exists {
			apiresp.FromError(w, apperr.Forbidden("requested robot capability denied"), traceID)
			return
		}
	}
	if req.TTLSeconds < 1 || req.TTLSeconds > int64((24*time.Hour)/time.Second) {
		apiresp.FromError(w, apperr.BadRequest("invalid token lifetime"), traceID)
		return
	}
	issued, err := h.issuer.Issue(r.Context(), app.TokenIssueRequest{Subject: p.SubjectID, TenantID: tenant, RobotID: strings.TrimSpace(req.RobotID), Scopes: scopeNames, ProofJKT: req.ProofJKT, TTL: time.Duration(req.TTLSeconds) * time.Second})
	if err != nil {
		apiresp.FromError(w, apperr.Forbidden("token issuance failed"), traceID)
		return
	}
	eventID, err := h.ids.NextString()
	if err != nil {
		apiresp.FromError(w, apperr.Internal("audit unavailable", err), traceID)
		return
	}
	sum := sha256.Sum256([]byte(issued.JTI))
	event := audit.Event{EventID: eventID, Action: audit.ActionRobotTokenIssue, ActorID: p.SubjectID, ActorType: "user", Channel: string(p.Channel), MerchantID: tenant, ResourceType: "robot", ResourceID: strings.TrimSpace(req.RobotID), Outcome: audit.OutcomeSuccess, OccurredAt: h.now().UTC(), TraceID: traceID, Service: h.service, Attrs: map[string]string{"jti_sha256": hex.EncodeToString(sum[:]), "scopes": strings.Join(scopeStrings(issued.Scopes), ","), "expires_at": issued.ExpiresAt.UTC().Format(time.RFC3339)}}
	if err := h.audit.Emit(r.Context(), event); err != nil {
		apiresp.FromError(w, apperr.Internal("audit unavailable", err), traceID)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	apiresp.JSON(w, http.StatusCreated, 0, "ok", issueResponse{issued.Value, "Bearer", issued.JTI, scopeStrings(issued.Scopes), issued.ExpiresAt.UTC()}, traceID)
}

type revokeResponse struct {
	JTI    string `json:"jti"`
	Status string `json:"status"`
}

type capabilitiesResponse struct {
	RobotID string   `json:"robot_id"`
	Scopes  []string `json:"scopes"`
}

// Revoke 处理按 jti 吊销请求并完成审计。
func (h *Handler) Revoke(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	p, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(p.SubjectID) == "" {
		apiresp.FromError(w, apperr.Unauthorized("authentication required"), traceID)
		return
	}
	if p.Channel != auth.ChannelBiz && p.Channel != auth.ChannelAdmin {
		apiresp.FromError(w, apperr.Forbidden("channel not allowed to revoke robot tokens"), traceID)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		apiresp.FromError(w, apperr.BadRequest("method not allowed"), traceID)
		return
	}
	jti := strings.TrimSpace(r.PathValue("jti"))
	if jti == "" {
		apiresp.FromError(w, apperr.BadRequest("jti required"), traceID)
		return
	}
	tenant := p.CurrentTenant()
	if tenant == "" {
		tenant = p.MerchantID
	}
	if tenant == "" {
		apiresp.FromError(w, apperr.Forbidden("tenant context required"), traceID)
		return
	}
	revoked, err := h.issuer.Revoke(r.Context(), app.TokenRevokeRequest{JTI: jti, TenantID: tenant, Subject: p.SubjectID})
	if err != nil {
		apiresp.FromError(w, mapTokenError(err), traceID)
		return
	}
	eventID, err := h.ids.NextString()
	if err != nil {
		apiresp.FromError(w, apperr.Internal("audit unavailable", err), traceID)
		return
	}
	sum := sha256.Sum256([]byte(revoked.JTI))
	event := audit.Event{
		EventID: eventID, Action: audit.ActionRobotTokenRevoke, ActorID: p.SubjectID, ActorType: "user",
		Channel: string(p.Channel), MerchantID: tenant, ResourceType: "robot_token", ResourceID: hex.EncodeToString(sum[:]),
		Outcome: audit.OutcomeSuccess, OccurredAt: h.now().UTC(), TraceID: traceID, Service: h.service,
		Attrs: map[string]string{"jti_sha256": hex.EncodeToString(sum[:]), "status": revoked.Status},
	}
	if err := h.audit.Emit(r.Context(), event); err != nil {
		apiresp.FromError(w, apperr.Internal("audit unavailable", err), traceID)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	apiresp.JSON(w, http.StatusOK, 0, "ok", revokeResponse{JTI: revoked.JTI, Status: revoked.Status}, traceID)
}

// Capabilities 返回主体对目标机器人的可申请 scope 建议集。
func (h *Handler) Capabilities(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	p, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(p.SubjectID) == "" {
		apiresp.FromError(w, apperr.Unauthorized("authentication required"), traceID)
		return
	}
	if p.Channel != auth.ChannelBiz && p.Channel != auth.ChannelAdmin {
		apiresp.FromError(w, apperr.Forbidden("channel not allowed to query robot capabilities"), traceID)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		apiresp.FromError(w, apperr.BadRequest("method not allowed"), traceID)
		return
	}
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	tenant := p.CurrentTenant()
	if tenant == "" {
		tenant = p.MerchantID
	}
	if tenant == "" {
		apiresp.FromError(w, apperr.Forbidden("tenant context required"), traceID)
		return
	}
	caps, err := h.issuer.Capabilities(r.Context(), p.SubjectID, tenant, robotID)
	if err != nil {
		apiresp.FromError(w, mapTokenError(err), traceID)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	scopes := caps.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	apiresp.JSON(w, http.StatusOK, 0, "ok", capabilitiesResponse{RobotID: caps.RobotID, Scopes: scopes}, traceID)
}

func mapTokenError(err error) *apperr.AppError {
	switch {
	case errors.Is(err, app.ErrTokenNotFound), errors.Is(err, domain.ErrDeviceNotFound), errors.Is(err, domain.ErrIssuedTokenNotFound):
		return apperr.NotFound("robot token or device not found")
	case errors.Is(err, app.ErrInvalidTokenRequest), errors.Is(err, domain.ErrInvalidIssuedToken):
		return apperr.BadRequest("invalid token request")
	case errors.Is(err, app.ErrDeviceUnavailable):
		return apperr.Forbidden("device unavailable")
	default:
		return apperr.Internal("token operation failed", err)
	}
}

func scopeStrings(scopes []domain.Scope) []string {
	out := make([]string, len(scopes))
	for i, s := range scopes {
		out[i] = string(s)
	}
	return out
}
