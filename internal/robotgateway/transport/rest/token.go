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

type TokenIssuer interface {
	Issue(context.Context, app.TokenIssueRequest) (app.IssuedToken, error)
}
type PermissionProvider interface {
	AuthorizedScopes(ctx context.Context, subject, tenantID, robotID string) ([]string, error)
}
type EventIDGenerator interface{ NextString() (string, error) }
type Handler struct {
	issuer      TokenIssuer
	permissions PermissionProvider
	audit       audit.Emitter
	ids         EventIDGenerator
	service     string
	now         func() time.Time
}
type HandlerOptions struct {
	Issuer      TokenIssuer
	Permissions PermissionProvider
	Audit       audit.Emitter
	IDs         EventIDGenerator
	Service     string
	Now         func() time.Time
}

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
func scopeStrings(scopes []domain.Scope) []string {
	out := make([]string, len(scopes))
	for i, s := range scopes {
		out[i] = string(s)
	}
	return out
}
