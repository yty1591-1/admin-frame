package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	configcenterruntime "github.com/admin-frame/admin-frame/cmd/internal/configcenterruntime"
)

func TestForceConfigAuditPrefix(t *testing.T) {
	t.Parallel()
	var gotPrefix string
	next := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		gotPrefix = r.URL.Query().Get("action_prefix")
	})
	h := forceConfigAuditPrefix(next)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/audit/events?from=2026-01-01T00:00:00Z&to=2026-01-02T00:00:00Z", http.NoBody)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotPrefix != "config." {
		t.Fatalf("action_prefix=%q want config.", gotPrefix)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/admin/v1/audit/events?action_prefix=config.release.", http.NoBody)
	h.ServeHTTP(rec, req)
	if gotPrefix != "config.release." {
		t.Fatalf("action_prefix=%q want config.release.", gotPrefix)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/admin/v1/audit/events?action_prefix=iam.", http.NoBody)
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusOK {
		t.Fatal("non-config prefix must be rejected")
	}
	if !strings.Contains(rec.Body.String(), "40300") && !strings.Contains(rec.Body.String(), "config.") {
		t.Fatalf("body=%s", rec.Body.String())
	}
}

func TestResolveConsoleJWTSecretLocal(t *testing.T) {
	t.Setenv("CONFIG_API_CONSOLE_JWT_SECRET", "")
	secret, err := resolveConsoleJWTSecret("dev", nil)
	if err != nil {
		t.Fatal(err)
	}
	if secret == "" {
		t.Fatal("expected local placeholder secret")
	}
}

func TestResolveConsoleJWTSecretPrefersBootstrap(t *testing.T) {
	t.Setenv("CONFIG_API_CONSOLE_JWT_SECRET", "env-override-should-not-win-when-boot-ready")
	boot := &configcenterruntime.ConsoleBootstrap{
		Ready:     true,
		JWTSecret: "bootstrapped-jwt-secret-from-local-db!!",
	}
	secret, err := resolveConsoleJWTSecret("prod", boot)
	if err != nil {
		t.Fatal(err)
	}
	if secret != boot.JWTSecret {
		t.Fatalf("secret=%q want bootstrap", secret)
	}
}

func TestResolveConsoleJWTSecretProdRequiresBootstrapOrEnv(t *testing.T) {
	t.Setenv("CONFIG_API_CONSOLE_JWT_SECRET", "")
	if _, err := resolveConsoleJWTSecret("prod", nil); err == nil {
		t.Fatal("prod must require bootstrap or CONFIG_API_CONSOLE_JWT_SECRET")
	}
	t.Setenv("CONFIG_API_CONSOLE_JWT_SECRET", "prod-console-jwt-secret-at-least-32-bytes!!")
	secret, err := resolveConsoleJWTSecret("prod", &configcenterruntime.ConsoleBootstrap{Ready: false})
	if err != nil {
		t.Fatal(err)
	}
	if secret == "" {
		t.Fatal("expected env secret")
	}
}
