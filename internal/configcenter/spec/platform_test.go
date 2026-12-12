package spec_test

import (
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func TestPlatformCatalog(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("platform registry: %v", err)
	}
	wantNamespaces := []string{
		spec.NamespaceAudit, spec.NamespaceFilestore, spec.NamespaceIAM, spec.NamespaceIdentity,
		spec.NamespaceNotification, spec.NamespacePlatform, spec.NamespaceRobotGateway, spec.NamespaceTenant,
	}
	gotNamespaces := registry.Namespaces()
	if len(gotNamespaces) != len(wantNamespaces) {
		t.Fatalf("unexpected namespaces: %v", gotNamespaces)
	}
	for i, want := range wantNamespaces {
		if gotNamespaces[i] != want {
			t.Fatalf("namespace[%d] = %q, want %q", i, gotNamespaces[i], want)
		}
	}

	platformKeys := registry.List(spec.NamespacePlatform)
	if len(platformKeys) < 50 {
		t.Fatalf("platform catalog too small: %d keys", len(platformKeys))
	}
	for _, keySpec := range registry.List(spec.NamespacePlatform) {
		assertKeySpec(t, keySpec)
	}

	iamKeys := registry.List(spec.NamespaceIAM)
	if len(iamKeys) < 15 {
		t.Fatalf("iam catalog too small: %d keys", len(iamKeys))
	}
	mode, ok := findKey(iamKeys, "iam.mode")
	if !ok {
		t.Fatal("iam.mode must be declared")
	}
	if len(mode.Default) != 0 || mode.Required {
		t.Fatalf("iam.mode must stay undeclared by default: %+v", mode)
	}

	minimum := map[string]int{
		spec.NamespaceIdentity:     50,
		spec.NamespaceAudit:        10,
		spec.NamespaceTenant:       4,
		spec.NamespaceNotification: 5,
		spec.NamespaceFilestore:    13,
	}
	for namespace, want := range minimum {
		keys := registry.List(namespace)
		if len(keys) < want {
			t.Fatalf("%s catalog too small: %d keys, want >= %d", namespace, len(keys), want)
		}
		for _, keySpec := range keys {
			assertKeySpec(t, keySpec)
		}
	}
}

// assertKeySpec 校验单个声明可注册且默认值合法。
func assertKeySpec(t *testing.T, keySpec domain.KeySpec) {
	t.Helper()
	if err := keySpec.Validate(); err != nil {
		t.Fatalf("invalid key spec: %v", err)
	}
	if keySpec.Sensitive && keySpec.SecretRule == nil {
		t.Fatalf("sensitive key %s must declare secret_rule (M2)", keySpec.Key)
	}
	if len(keySpec.Default) != 0 {
		if err := keySpec.ValidateValue(keySpec.Default); err != nil {
			t.Fatalf("default of %s is invalid: %v", keySpec.Key, err)
		}
	}
}

// findKey 在声明列表中按 key 查找。
func findKey(keys []domain.KeySpec, key string) (domain.KeySpec, bool) {
	for _, keySpec := range keys {
		if keySpec.Key == key {
			return keySpec, true
		}
	}
	return domain.KeySpec{}, false
}

func TestPlatformCatalogExcludesSecrets(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("platform registry: %v", err)
	}
	forbidden := []string{"password", "secret", "private_key", "credential", "token", "dsn"}
	for _, keySpec := range registry.List(spec.NamespacePlatform) {
		// 密钥子域（Sensitive + secret_rule）允许出现敏感词；值不进 config_item。
		if keySpec.Sensitive && keySpec.SecretRule != nil {
			continue
		}
		for _, needle := range forbidden {
			if strings.Contains(keySpec.Key, needle) {
				t.Fatalf("key %s must not be declared in the config center", keySpec.Key)
			}
		}
		if strings.HasPrefix(keySpec.Key, "secrets.") || strings.HasPrefix(keySpec.Key, "auth.jwt.keys") {
			t.Fatalf("key %s must stay outside the config center", keySpec.Key)
		}
	}
}

func TestPlatformUpgradedCompositeKeys(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("platform registry: %v", err)
	}
	audience, ok := registry.Lookup(spec.NamespacePlatform, "auth.jwt.audience")
	if !ok || audience.ValueType != domain.ValueTypeArray ||
		audience.ElementType != domain.ValueTypeString || !audience.UniqueItems {
		t.Fatalf("auth.jwt.audience upgrade mismatch: %+v", audience)
	}
	scopes, ok := registry.Lookup(spec.NamespaceIdentity, "identity.m2m.allowed_scopes")
	if !ok || scopes.ValueType != domain.ValueTypeArray ||
		scopes.ElementType != domain.ValueTypeString || !scopes.UniqueItems {
		t.Fatalf("allowed_scopes upgrade mismatch: %+v", scopes)
	}
	roleMap, ok := registry.Lookup(spec.NamespaceIdentity, "identity.scim.group_role_map")
	if !ok || roleMap.ValueType != domain.ValueTypeMap ||
		roleMap.MapValueType != domain.ValueTypeString {
		t.Fatalf("group_role_map upgrade mismatch: %+v", roleMap)
	}
	categories, ok := registry.Lookup(spec.NamespaceFilestore, "filestore.allowed_categories")
	if !ok || categories.ValueType != domain.ValueTypeArray ||
		categories.ElementType != domain.ValueTypeString || !categories.UniqueItems {
		t.Fatalf("allowed_categories upgrade mismatch: %+v", categories)
	}
	if _, ok := registry.Lookup("test", "demo.endpoint"); ok {
		t.Fatal("object fixture must not enter production Platform registry")
	}
}

func TestPlatformDefaultsExcludeRequiredKeys(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("platform registry: %v", err)
	}
	defaults := registry.Defaults(spec.NamespacePlatform)
	if _, ok := defaults["auth.jwt.issuer"]; ok {
		t.Fatal("required key auth.jwt.issuer must not be seeded")
	}
	if string(defaults["server.addr"]) != `":8080"` || string(defaults["log.level"]) != `"info"` {
		t.Fatalf("unexpected defaults: %+v", defaults)
	}

	keys := map[string]domain.KeySpec{}
	for _, keySpec := range registry.List(spec.NamespacePlatform) {
		keys[keySpec.Key] = keySpec
	}
	reloadable := 0
	for _, keySpec := range keys {
		if keySpec.Reloadable {
			reloadable++
		}
	}
	if reloadable == 0 {
		t.Fatal("catalog must mark platform hot keys as reloadable")
	}
}
