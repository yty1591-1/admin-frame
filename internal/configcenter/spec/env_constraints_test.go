package spec_test

import (
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func TestCheckEnvConstraintProd(t *testing.T) {
	if reason := spec.CheckEnvConstraint(domain.EnvProd, "auth.mode", "demo"); reason == "" {
		t.Fatal("prod must reject auth.mode=demo")
	}
	if reason := spec.CheckEnvConstraint(domain.EnvDev, "auth.mode", "demo"); reason != "" {
		t.Fatalf("dev must allow demo, got %q", reason)
	}
	if reason := spec.CheckEnvConstraint(domain.EnvProd, "storage.driver", "memory"); reason == "" {
		t.Fatal("prod must reject storage.driver=memory")
	}
	if reason := spec.CheckEnvConstraint(domain.EnvStaging, "db.driver", "memory"); reason == "" {
		t.Fatal("staging must reject db.driver=memory")
	}
}

func TestCheckEnvConstraintsSetIdempotency(t *testing.T) {
	hits := spec.CheckEnvConstraintsSet(domain.EnvProd, map[string]string{
		"idempotency.enabled": "true",
		"idempotency.driver":  "memory",
	})
	if hits["idempotency.driver"] == "" {
		t.Fatal("enabled+memory must be rejected in prod")
	}
	hits = spec.CheckEnvConstraintsSet(domain.EnvProd, map[string]string{
		"idempotency.enabled": "false",
		"idempotency.driver":  "memory",
	})
	if len(hits) != 0 {
		t.Fatalf("disabled idempotency may keep memory driver, got %+v", hits)
	}
}

func TestOverlayForbiddenReason(t *testing.T) {
	if _, ok := spec.OverlayForbiddenReason("auth.expected_channel"); !ok {
		t.Fatal("auth.expected_channel must be forbidden in shared snapshot")
	}
	if _, ok := spec.OverlayForbiddenReason("db.driver"); ok {
		t.Fatal("db.driver must be allowed")
	}
}

func TestReverseYAMLPath(t *testing.T) {
	if got := spec.ReverseYAMLPath("addr"); got != "server.addr" {
		t.Fatalf("ReverseYAMLPath(addr)=%q", got)
	}
	if got := spec.ReverseYAMLPath("db.driver"); got != "db.driver" {
		t.Fatalf("ReverseYAMLPath(db.driver)=%q", got)
	}
}
