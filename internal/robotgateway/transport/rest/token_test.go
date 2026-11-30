package rest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

type fakeIssuer struct {
	req    app.TokenIssueRequest
	result app.IssuedToken
	err    error
}

func (f *fakeIssuer) Issue(_ context.Context, req app.TokenIssueRequest) (app.IssuedToken, error) {
	f.req = req
	return f.result, f.err
}

type fakePermissions struct {
	scopes []string
	err    error
}

func (f fakePermissions) AuthorizedScopes(context.Context, string, string, string) ([]string, error) {
	return f.scopes, f.err
}

type fakeIDs struct{}

func (fakeIDs) NextString() (string, error) { return "audit-1", nil }

type fakeAudit struct {
	event audit.Event
	err   error
}

func (a *fakeAudit) Emit(_ context.Context, e audit.Event) error { a.event = e; return a.err }

func TestIssueTokenRequiresPrincipalAndAuditsWithoutToken(t *testing.T) {
	issuer := &fakeIssuer{result: app.IssuedToken{Value: "secret.jwt", JTI: "jti-1", Scopes: []domain.Scope{domain.ScopeStateRead}, ExpiresAt: time.Unix(200, 0)}}
	auditor := &fakeAudit{}
	h, err := NewHandler(HandlerOptions{Issuer: issuer, Permissions: fakePermissions{scopes: []string{"state.read"}}, Audit: auditor, IDs: fakeIDs{}, Service: "biz-api", Now: func() time.Time { return time.Unix(100, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/biz/v1/robots/token", strings.NewReader(`{"robot_id":"robot-1","scopes":["state.read"],"proof_jkt":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","ttl_seconds":60}`))
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Channel: auth.ChannelBiz, SubjectID: "operator", MerchantID: "tenant-1"}))
	w := httptest.NewRecorder()
	h.Issue(w, r)
	if w.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "secret.jwt") {
		t.Fatal("response missing issued token")
	}
	if issuer.req.TenantID != "tenant-1" || issuer.req.Subject != "operator" {
		t.Fatalf("issue request=%+v", issuer.req)
	}
	if auditor.event.Action != "robot.token.issue" || strings.Contains(auditor.event.Reason, "secret.jwt") {
		t.Fatalf("audit event=%+v", auditor.event)
	}
	if strings.Contains(auditor.event.Attrs["jti_sha256"], "jti-1") {
		t.Fatal("raw JTI in audit")
	}
}
func TestIssueTokenRejectsScopeEscalationAndMalformedBody(t *testing.T) {
	issuer := &fakeIssuer{}
	h, err := NewHandler(HandlerOptions{Issuer: issuer, Permissions: fakePermissions{scopes: []string{"state.read"}}, Audit: &fakeAudit{}, IDs: fakeIDs{}, Service: "biz-api"})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{`{"robot_id":"r","scopes":["body.stand"],"proof_jkt":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","ttl_seconds":60}`, `{"robot_id":"r","unexpected":true}`} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Channel: auth.ChannelBiz, SubjectID: "operator", MerchantID: "tenant"}))
		w := httptest.NewRecorder()
		h.Issue(w, r)
		if w.Code != http.StatusForbidden && w.Code != http.StatusBadRequest {
			t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
		}
	}
	if issuer.req.Subject != "" {
		t.Fatal("issuer invoked for rejected request")
	}
}
func TestIssueTokenFailsIfAuditCannotBeWritten(t *testing.T) {
	h, err := NewHandler(HandlerOptions{Issuer: &fakeIssuer{result: app.IssuedToken{Value: "token", JTI: "jti", ExpiresAt: time.Now()}}, Permissions: fakePermissions{scopes: []string{"state.read"}}, Audit: &fakeAudit{err: errors.New("down")}, IDs: fakeIDs{}, Service: "biz-api"})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"robot_id":"r","scopes":["state.read"],"proof_jkt":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","ttl_seconds":60}`))
	r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{Channel: auth.ChannelBiz, SubjectID: "operator", MerchantID: "tenant"}))
	w := httptest.NewRecorder()
	h.Issue(w, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status=%d", w.Code)
	}
}
