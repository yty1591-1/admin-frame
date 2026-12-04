package biz

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/rest"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

type routeIssuer struct{}

func (routeIssuer) Issue(context.Context, app.TokenIssueRequest) (app.IssuedToken, error) {
	return app.IssuedToken{}, nil
}

func (routeIssuer) Revoke(context.Context, app.TokenRevokeRequest) (app.RevokedToken, error) {
	return app.RevokedToken{Status: "revoked"}, nil
}

func (routeIssuer) Capabilities(context.Context, string, string, string) (app.RobotCapabilities, error) {
	return app.RobotCapabilities{Scopes: []string{}}, nil
}

type routePermissions struct{}

func (routePermissions) AuthorizedScopes(context.Context, string, string, string) ([]string, error) {
	return []string{"state.read"}, nil
}

type routeIDs struct{}

func (routeIDs) NextString() (string, error) { return "event-1", nil }

type routeAudit struct{}

func (routeAudit) Emit(context.Context, audit.Event) error { return nil }

func TestRegisterProtectsTokenRoutes(t *testing.T) {
	h, err := rest.NewHandler(rest.HandlerOptions{Issuer: routeIssuer{}, Permissions: routePermissions{}, Audit: routeAudit{}, IDs: routeIDs{}, Service: "biz-api"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	called := 0
	Register(mux, h, func(_ http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called++; w.WriteHeader(http.StatusNoContent) })
	})
	paths := []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/biz/v1/robots/token"},
		{http.MethodPost, "/biz/v1/robots/tokens/jti-1/revoke"},
		{http.MethodGet, "/biz/v1/robots/robot-1/capabilities"},
	}
	for _, tc := range paths {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, http.NoBody))
		if w.Code != http.StatusNoContent {
			t.Fatalf("%s %s status=%d", tc.method, tc.path, w.Code)
		}
	}
	if called != len(paths) {
		t.Fatalf("authenticated calls=%d want=%d", called, len(paths))
	}
}
