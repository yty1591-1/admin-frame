package spec_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func rawEq(got json.RawMessage, want string) bool {
	return bytes.Equal(bytes.TrimSpace(got), []byte(want))
}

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
	if !rawEq(value, `"mysql"`) || source != spec.DefaultSourceProd {
		t.Fatalf("prod db.driver=%s/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvDev, dbDriver)
	if !rawEq(value, `"memory"`) || source != spec.DefaultSourceDev {
		t.Fatalf("dev db.driver=%s/%q", value, source)
	}

	authMode, ok := registry.Lookup(spec.NamespacePlatform, "auth.mode")
	if !ok {
		t.Fatal("auth.mode missing")
	}
	value, source = spec.ResolveDefault(domain.EnvDev, authMode)
	if !rawEq(value, `"demo"`) || source != spec.DefaultSourceDev {
		t.Fatalf("dev auth.mode=%s/%q", value, source)
	}

	logLevel, ok := registry.Lookup(spec.NamespacePlatform, "log.level")
	if !ok {
		t.Fatal("log.level missing")
	}
	value, source = spec.ResolveDefault(domain.EnvLocal, logLevel)
	if !rawEq(value, `"debug"`) || source != spec.DefaultSourceDev {
		t.Fatalf("local log.level=%s/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvProd, logLevel)
	if !rawEq(value, `"info"`) || source != spec.DefaultSourceProd {
		t.Fatalf("prod log.level=%s/%q", value, source)
	}

	issuer, ok := registry.Lookup(spec.NamespacePlatform, "auth.jwt.issuer")
	if !ok {
		t.Fatal("auth.jwt.issuer missing")
	}
	if !issuer.Required {
		t.Fatal("auth.jwt.issuer must remain required until EnvDefaults can combine with Required")
	}
	value, source = spec.ResolveDefault(domain.EnvProd, issuer)
	if !rawEq(value, `"admin-frame"`) || source != spec.DefaultSourceProd {
		t.Fatalf("prod issuer=%s/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvDev, issuer)
	if !rawEq(value, `"admin-frame"`) || source != spec.DefaultSourceDev {
		t.Fatalf("dev issuer=%s/%q", value, source)
	}

	audience, ok := registry.Lookup(spec.NamespacePlatform, "auth.jwt.audience")
	if !ok {
		t.Fatal("auth.jwt.audience missing")
	}
	value, source = spec.ResolveDefault(domain.EnvProd, audience)
	if !rawEq(value, `["admin","biz","c","worker","internal"]`) || source != spec.DefaultSourceProd {
		t.Fatalf("prod audience=%s/%q", value, source)
	}
	if err := audience.ValidateValue(value); err != nil {
		t.Fatalf("prod audience overlay invalid: %v", err)
	}
}

func TestResolveDefaultFallsBackToCodeDefault(t *testing.T) {
	key := domain.KeySpec{
		Namespace: spec.NamespacePlatform,
		Key:       "server.addr",
		ValueType: domain.ValueTypeString,
		Default:   json.RawMessage(`":8080"`),
	}
	value, source := spec.ResolveDefault(domain.EnvDev, key)
	if !rawEq(value, `":8080"`) || source != spec.DefaultSourceCode {
		t.Fatalf("dev server.addr=%s/%q", value, source)
	}
}

func TestResolveDefaultSkipsSensitive(t *testing.T) {
	key := domain.KeySpec{
		Namespace: spec.NamespacePlatform,
		Key:       "redis.password",
		ValueType: domain.ValueTypeString,
		Sensitive: true,
		Default:   json.RawMessage(`"must-not-leak"`),
	}
	value, source := spec.ResolveDefault(domain.EnvProd, key)
	if len(value) != 0 || source != spec.DefaultSourceNone {
		t.Fatalf("sensitive default leaked: %s/%q", value, source)
	}
}

func TestResolveDefaultRemainingCenterOverlay(t *testing.T) {
	key := domain.KeySpec{
		Namespace: spec.NamespacePlatform,
		Key:       "auth.jwt.issuer",
		ValueType: domain.ValueTypeString,
		Required:  true,
	}
	value, source := spec.ResolveDefault(domain.EnvProd, key)
	if !rawEq(value, `"admin-frame"`) || source != spec.DefaultSourceProd {
		t.Fatalf("prod auth.jwt.issuer=%s/%q", value, source)
	}
}

func TestResolveDefaultModuleEnvironmentOverlay(t *testing.T) {
	key := domain.KeySpec{
		Namespace:   spec.NamespacePlatform,
		Key:         "audit.store",
		ValueType:   domain.ValueTypeString,
		Default:     json.RawMessage(`"auto"`),
		EnvDefaults: map[string]json.RawMessage{"prod-like": json.RawMessage(`"db"`), "non-prod": json.RawMessage(`""`)},
		Enum:        []string{"auto", "db", "log"},
	}
	value, source := spec.ResolveDefault(domain.EnvProd, key)
	if !rawEq(value, `"db"`) || source != spec.DefaultSourceProd {
		t.Fatalf("prod module default=%s/%q", value, source)
	}
	value, source = spec.ResolveDefault(domain.EnvDev, key)
	if !rawEq(value, `""`) || source != spec.DefaultSourceDev {
		t.Fatalf("dev explicit empty default=%s/%q", value, source)
	}
}

func TestEnvDefaultsCopies(t *testing.T) {
	prod := spec.EnvDefaults(domain.EnvProd)
	prod["db.driver"] = json.RawMessage(`"tampered"`)
	again := spec.EnvDefaults(domain.EnvProd)
	if !rawEq(again["db.driver"], `"mysql"`) {
		t.Fatalf("EnvDefaults must return a copy, got %s", again["db.driver"])
	}
	if len(spec.EnvDefaults("unknown")) != 0 {
		t.Fatal("unknown env must yield empty overlay")
	}
}
