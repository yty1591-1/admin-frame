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

type routePermissions struct{}

func (routePermissions) AuthorizedScopes(context.Context, string, string, string) ([]string, error) {
	return []string{"state.read"}, nil
}

type routeIDs struct{}

func (routeIDs) NextString() (string, error) { return "event-1", nil }

type routeAudit struct{}

func (routeAudit) Emit(context.Context, audit.Event) error { return nil }

func TestRegisterProtectsTokenIssueRoute(t *testing.T) {
	h, err := rest.NewHandler(rest.HandlerOptions{Issuer: routeIssuer{}, Permissions: routePermissions{}, Audit: routeAudit{}, IDs: routeIDs{}, Service: "biz-api"})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	called := false
	Register(mux, h, func(_ http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { called = true; w.WriteHeader(http.StatusNoContent) })
	})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/biz/v1/robots/token", http.NoBody))
	if w.Code != http.StatusNoContent || !called {
		t.Fatalf("status=%d authenticated=%v", w.Code, called)
	}
}
