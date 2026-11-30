package filestoreruntime

import (
	"context"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	tenantapp "github.com/admin-frame/admin-frame/internal/tenant/app"
	tenantdomain "github.com/admin-frame/admin-frame/internal/tenant/domain"
	tenantpersistence "github.com/admin-frame/admin-frame/internal/tenant/infrastructure/persistence"
)

type stubQuota struct{ limit int64 }

func (s stubQuota) Limit(context.Context, string, string) int64 { return s.limit }

func TestResolveQuotaPortPrefersExplicit(t *testing.T) {
	got, err := resolveQuotaPort(&platform.Deps{}, stubQuota{limit: 42})
	if err != nil {
		t.Fatal(err)
	}
	if got.Limit(context.Background(), "t", domain.QuotaResource) != 42 {
		t.Fatalf("got %d, want 42", got.Limit(context.Background(), "t", domain.QuotaResource))
	}
}

func TestResolveQuotaPortAutoWiresMemoryEnforcer(t *testing.T) {
	deps := &platform.Deps{Config: &platformconfig.Config{Service: "test"}}
	got, err := resolveQuotaPort(deps, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("expected auto-wired quota port")
	}
	if limit := got.Limit(context.Background(), "t-missing", domain.QuotaResource); limit != domain.QuotaUnlimited {
		t.Fatalf("unset storage.bytes limit=%d, want unlimited (%d)", limit, domain.QuotaUnlimited)
	}
}

func TestResolveQuotaPortEnforcerReadsStorageBytes(t *testing.T) {
	repo := tenantpersistence.NewMemoryRepository()
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	quota, err := tenantdomain.NewQuota("t-1", domain.QuotaResource, 100, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.UpsertQuota(context.Background(), quota); err != nil {
		t.Fatal(err)
	}
	enforcer, err := tenantapp.NewQuotaEnforcer(repo, tenantapp.QuotaEnforcerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolveQuotaPort(nil, enforcer)
	if err != nil {
		t.Fatal(err)
	}
	if limit := got.Limit(context.Background(), "t-1", domain.QuotaResource); limit != 100 {
		t.Fatalf("limit=%d, want 100", limit)
	}
}
