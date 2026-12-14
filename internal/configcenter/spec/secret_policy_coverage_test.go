package spec_test

import (
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func TestSensitiveKeysDeclareSecretPolicy(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("Platform: %v", err)
	}

	var sensitiveCount int
	for _, namespace := range registry.Namespaces() {
		for _, keySpec := range registry.List(namespace) {
			if !keySpec.Sensitive {
				continue
			}
			sensitiveCount++
			if keySpec.SecretRule == nil {
				t.Errorf("%s/%s is sensitive without secret_rule", namespace, keySpec.Key)
				continue
			}
			if err := keySpec.SecretRule.Validate(); err != nil {
				t.Errorf("%s/%s secret_rule invalid: %v", namespace, keySpec.Key, err)
			}
			sources := keySpec.SecretRule.EffectiveAllowedSources()
			if len(sources) == 0 {
				t.Errorf("%s/%s has empty allowed_sources", namespace, keySpec.Key)
			}

			// Third-party / ref materials must never auto-placeholder.
			for _, source := range sources {
				if source == domain.SecretSourcePlaintext || source == domain.SecretSourceFile || source == domain.SecretSourceRef {
					for _, env := range []string{domain.EnvDev, domain.EnvProd} {
						policy := keySpec.SecretRule.EffectiveMissingPolicy(env)
						if policy == domain.SecretMissingPlaceholder {
							t.Errorf("%s/%s env=%s uses placeholder for external/ref source=%s",
								namespace, keySpec.Key, env, source)
						}
					}
				}
			}
		}
	}
	if sensitiveCount < 10 {
		t.Fatalf("expected sensitive keys in catalog, got %d", sensitiveCount)
	}
}

func TestBootstrapPlaceholderMarkerStable(t *testing.T) {
	if !domain.IsBootstrapPlaceholderDescription("demo " + domain.BootstrapPlaceholderMarker) {
		t.Fatal("marker helper must detect bootstrap placeholder descriptions")
	}
	if domain.IsBootstrapPlaceholderDescription("normal secret") {
		t.Fatal("helper must not false-positive")
	}
	if !strings.Contains(domain.BootstrapPlaceholderMarker, "placeholder=true") {
		t.Fatalf("marker changed unexpectedly: %q", domain.BootstrapPlaceholderMarker)
	}
}
