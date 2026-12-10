package spec_test

import (
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func TestResolveDefaultPlatformEnvDefaults(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("platform registry: %v", err)
	}
	dbDriver, ok := registry.Lookup(spec.NamespacePlatform, "db.driver")
	if !ok {
		t.Fatal("db.driver missing")
	}
	value, source := spec.ResolveDefault(domain.EnvProd, dbDriver)
	if value != "mysql" || source != spec.DefaultSourceProd {
		t.Fatalf("prod db.driver=%q/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvDev, dbDriver)
	if value != "memory" || source != spec.DefaultSourceDev {
		t.Fatalf("dev db.driver=%q/%q", value, source)
	}

	authMode, ok := registry.Lookup(spec.NamespacePlatform, "auth.mode")
	if !ok {
		t.Fatal("auth.mode missing")
	}
	value, source = spec.ResolveDefault(domain.EnvDev, authMode)
	if value != "demo" || source != spec.DefaultSourceDev {
		t.Fatalf("dev auth.mode=%q/%q", value, source)
	}

	logLevel, ok := registry.Lookup(spec.NamespacePlatform, "log.level")
	if !ok {
		t.Fatal("log.level missing")
	}
	value, source = spec.ResolveDefault(domain.EnvLocal, logLevel)
	if value != "debug" || source != spec.DefaultSourceDev {
		t.Fatalf("local log.level=%q/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvProd, logLevel)
	if value != "info" || source != spec.DefaultSourceProd {
		t.Fatalf("prod log.level=%q/%q", value, source)
	}

	issuer, ok := registry.Lookup(spec.NamespacePlatform, "auth.jwt.issuer")
	if !ok {
		t.Fatal("auth.jwt.issuer missing")
	}
	if !issuer.Required {
		t.Fatal("auth.jwt.issuer must remain required until EnvDefaults can combine with Required")
	}
	value, source = spec.ResolveDefault(domain.EnvProd, issuer)
	if value != "admin-frame" || source != spec.DefaultSourceProd {
		t.Fatalf("prod issuer=%q/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvDev, issuer)
	if value != "admin-frame" || source != spec.DefaultSourceDev {
		t.Fatalf("dev issuer=%q/%q", value, source)
	}
}

func TestResolveDefaultFallsBackToCodeDefault(t *testing.T) {
	key := domain.KeySpec{
		Namespace: spec.NamespacePlatform,
		Key:       "server.addr",
		ValueType: domain.ValueTypeString,
		Default:   ":8080",
	}
	value, source := spec.ResolveDefault(domain.EnvDev, key)
	if value != ":8080" || source != spec.DefaultSourceCode {
		t.Fatalf("dev server.addr=%q/%q", value, source)
	}
}

func TestResolveDefaultSkipsSensitive(t *testing.T) {
	key := domain.KeySpec{
		Namespace: spec.NamespacePlatform,
		Key:       "redis.password",
		ValueType: domain.ValueTypeString,
		Sensitive: true,
		Default:   "must-not-leak",
	}
	value, source := spec.ResolveDefault(domain.EnvProd, key)
	if value != "" || source != spec.DefaultSourceNone {
		t.Fatalf("sensitive default leaked: %q/%q", value, source)
	}
}

func TestResolveDefaultRemainingBusinessOverlay(t *testing.T) {
	key := domain.KeySpec{
		Namespace: "identity",
		Key:       "identity.mfa.admin_required",
		ValueType: domain.ValueTypeBool,
		Default:   "false",
	}
	value, source := spec.ResolveDefault(domain.EnvProd, key)
	if value != "true" || source != spec.DefaultSourceProd {
		t.Fatalf("prod identity.mfa.admin_required=%q/%q", value, source)
	}
}

func TestResolveDefaultModuleEnvironmentOverlay(t *testing.T) {
	key := domain.KeySpec{
		Namespace:   spec.NamespacePlatform,
		Key:         "audit.store",
		ValueType:   domain.ValueTypeString,
		Default:     "auto",
		EnvDefaults: map[string]string{"prod-like": "db", "non-prod": ""},
		Enum:        []string{"auto", "db", "log"},
	}
	value, source := spec.ResolveDefault(domain.EnvProd, key)
	if value != "db" || source != spec.DefaultSourceProd {
		t.Fatalf("prod module default=%q/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvDev, key)
	if value != "" || source != spec.DefaultSourceDev {
		t.Fatalf("dev explicit empty default=%q/%q", value, source)
	}
}

func TestEnvDefaultsCopies(t *testing.T) {
	prod := spec.EnvDefaults(domain.EnvProd)
	prod["db.driver"] = "tampered"
	again := spec.EnvDefaults(domain.EnvProd)
	if again["db.driver"] != "mysql" {
		t.Fatalf("EnvDefaults must return a copy, got %q", again["db.driver"])
	}
	if len(spec.EnvDefaults("unknown")) != 0 {
		t.Fatal("unknown env must yield empty overlay")
	}
}
