package spec

import (
	"bytes"
	"encoding/json"
	"sort"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
)

// TestEnvDefaultOverlayIntegrity 校验叠加表层自身：键已登记、值合法、无敏感/禁写键。
func TestEnvDefaultOverlayIntegrity(t *testing.T) {
	registry, err := Platform()
	if err != nil {
		t.Fatalf("Platform: %v", err)
	}
	byKey := indexSpecsByKey(registry)

	for name, overlay := range map[string]map[string]json.RawMessage{
		"prodLikeDefaults": prodLikeDefaults,
		"nonProdDefaults":  nonProdDefaults,
	} {
		if len(overlay) == 0 {
			t.Fatalf("%s must not be empty", name)
		}
		keys := sortedRawKeys(overlay)
		for _, key := range keys {
			value := overlay[key]
			if len(bytes.TrimSpace(value)) == 0 {
				t.Errorf("%s[%q] must not be empty JSON", name, key)
				continue
			}
			keySpec, ok := byKey[key]
			if !ok {
				t.Errorf("%s[%q] is not registered in Platform()", name, key)
				continue
			}
			if keySpec.Sensitive {
				t.Errorf("%s[%q] is sensitive; overlays must not carry plaintext", name, key)
				continue
			}
			if reason, forbidden := overlayForbiddenKeys[key]; forbidden {
				t.Errorf("%s[%q] is channel/process exclusive (%s)", name, key, reason)
				continue
			}
			if err := keySpec.ValidateValue(value); err != nil {
				t.Errorf("%s[%q]=%s fails ValidateValue: %v", name, key, value, err)
			}
		}
	}
}

// TestEnvDefaultCoverage 自审查：每个非敏感键在各已知环境下要么有推荐值，要么在白名单。
func TestEnvDefaultCoverage(t *testing.T) {
	registry, err := Platform()
	if err != nil {
		t.Fatalf("Platform: %v", err)
	}

	envs := []string{
		domain.EnvLocal, domain.EnvDev, domain.EnvTest,
		domain.EnvStaging, domain.EnvProd,
	}

	var missing []string
	var unexpectedEmpty []string
	allowlistUnused := copyStringMap(emptyRecommendReasons)

	for _, ns := range registry.Namespaces() {
		for _, keySpec := range registry.List(ns) {
			if reason, ok := emptyRecommendReasons[keySpec.Key]; ok {
				delete(allowlistUnused, keySpec.Key)
				if keySpec.Sensitive {
					t.Errorf("emptyRecommendReasons[%q] marks a sensitive key (%s)", keySpec.Key, reason)
				}
				if len(keySpec.Default) != 0 {
					t.Errorf("emptyRecommendReasons[%q] has KeySpec.Default=%q; remove from allowlist or clear Default",
						keySpec.Key, keySpec.Default)
				}
			}

			for _, env := range envs {
				value, source := ResolveDefault(env, keySpec)

				if keySpec.Sensitive {
					if len(value) != 0 || source != DefaultSourceNone {
						t.Errorf("%s %s/%s: sensitive must resolve none, got %s/%q",
							env, keySpec.Namespace, keySpec.Key, value, source)
					}
					continue
				}

				if keySpec.Required && len(value) == 0 {
					missing = append(missing, env+":"+keySpec.Key+":required")
					continue
				}

				if len(value) != 0 {
					if err := keySpec.ValidateValue(value); err != nil {
						t.Errorf("%s %s: resolved %s (%s) invalid: %v",
							env, keySpec.Key, value, source, err)
					}
					continue
				}

				// 无取值 → 必须在故意留空白名单，或字段声明了 NoDefaultReason。
				if keySpec.NoDefaultReason != "" {
					continue
				}
				if _, ok := emptyRecommendReasons[keySpec.Key]; !ok {
					unexpectedEmpty = append(unexpectedEmpty, env+":"+keySpec.Key)
				}
			}
		}
	}

	if len(allowlistUnused) > 0 {
		t.Errorf("emptyRecommendReasons has unknown keys (not in Platform): %v", sortedKeys(allowlistUnused))
	}
	if len(missing) > 0 {
		t.Errorf("Required keys missing recommended defaults:\n  %s", strings.Join(missing, "\n  "))
	}
	if len(unexpectedEmpty) > 0 {
		sort.Strings(unexpectedEmpty)
		t.Errorf("non-sensitive keys resolve empty without allowlist entry:\n  %s",
			strings.Join(unexpectedEmpty, "\n  "))
	}
}

// TestEnvDefaultProdDiffersFromLocalFriendly 守护 §4.4：生产推荐值必须覆盖本地危险默认。
func TestEnvDefaultProdDiffersFromLocalFriendly(t *testing.T) {
	registry, err := Platform()
	if err != nil {
		t.Fatalf("Platform: %v", err)
	}
	must := map[string]struct {
		namespace string
		prod      string
		nonProd   string
	}{
		"db.driver":                          {NamespacePlatform, "mysql", "memory"},
		"storage.driver":                     {NamespacePlatform, "s3", "memory"},
		"async.enabled":                      {NamespacePlatform, "true", "false"},
		"auth.mode":                          {NamespacePlatform, "jwt", "demo"},
		"idempotency.enabled":                {NamespacePlatform, "true", "false"},
		"idempotency.required":               {NamespacePlatform, "true", "false"},
		"idempotency.driver":                 {NamespacePlatform, "redis", "memory"},
		"identity.mfa.admin_required":        {"identity", "true", "false"},
		"notification.channels.email.driver": {"notification", "disabled", "memory"},
		"notification.channels.sms.driver":   {"notification", "disabled", "memory"},
		"notification.channels.push.driver":  {"notification", "disabled", "memory"},
	}
	for key, want := range must {
		keySpec, ok := registry.Lookup(want.namespace, key)
		if !ok {
			t.Fatalf("missing key %s/%s", want.namespace, key)
		}
		prodValue, _ := ResolveDefault(domain.EnvProd, keySpec)
		devValue, _ := ResolveDefault(domain.EnvDev, keySpec)
		wantProd, _ := keySpec.LegacyTextJSON(want.prod)
		wantDev, _ := keySpec.LegacyTextJSON(want.nonProd)
		if !bytes.Equal(bytes.TrimSpace(prodValue), bytes.TrimSpace(wantProd)) {
			t.Errorf("%s prod=%s, want %s", key, prodValue, wantProd)
		}
		if !bytes.Equal(bytes.TrimSpace(devValue), bytes.TrimSpace(wantDev)) {
			t.Errorf("%s non-prod=%s, want %s", key, devValue, wantDev)
		}
		if bytes.Equal(bytes.TrimSpace(prodValue), bytes.TrimSpace(devValue)) {
			t.Errorf("%s prod and non-prod must differ", key)
		}
	}
}

func indexSpecsByKey(registry *Registry) map[string]domain.KeySpec {
	out := make(map[string]domain.KeySpec)
	for _, ns := range registry.Namespaces() {
		for _, keySpec := range registry.List(ns) {
			out[keySpec.Key] = keySpec
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedRawKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
