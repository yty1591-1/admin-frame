package config_test

import (
	"testing"

	iamconfig "github.com/admin-frame/admin-frame/internal/iam/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverIAMKeys(t *testing.T) {
	fields := iamconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "iam" {
			t.Fatalf("field %q namespace=%q, want iam", field.Key, field.Namespace)
		}
		if field.Owner != "team-iam" {
			t.Fatalf("field %q owner=%q", field.Key, field.Owner)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate iam field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	required := []string{
		"iam.mode", "iam.load_timeout", "iam.cache.driver", "iam.cache.l1_ttl",
		"iam.cache.l2_ttl", "iam.cache.negative_ttl", "iam.cache.key_prefix",
		"iam.cache.l1_max_entries", "iam.limits.max_roles_per_subject",
		"iam.limits.max_permissions_per_role", "iam.limits.max_bindings_per_subject",
		"iam.limits.max_custom_roles_per_merchant", "iam.security.allow_wildcard",
		"iam.security.require_reason", "iam.breakglass.enabled", "iam.approval.enabled",
		"iam.constraints.mode", "iam.certification.enabled", "iam.certification.auto_revoke",
		"iam.certification.max_tasks_per_campaign",
	}
	if len(byKey) != len(required) {
		t.Fatalf("field count=%d, want %d", len(byKey), len(required))
	}
	for _, key := range required {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing iam field %q", key)
		}
	}

	mode := byKey["iam.mode"]
	if len(mode.Default) != 0 || mode.NoDefaultReason == "" {
		t.Fatalf("iam.mode must declare no shared default, got %+v", mode)
	}
	if got := string(byKey["iam.cache.driver"].Default); got != `"memory"` {
		t.Fatalf("cache.driver default=%s", got)
	}
	if got := string(byKey["iam.certification.enabled"].Default); got != "true" {
		t.Fatalf("certification.enabled default=%s", got)
	}
	if byKey["iam.load_timeout"].ValueType != configspec.ValueTypeDuration {
		t.Fatalf("load_timeout type=%s", byKey["iam.load_timeout"].ValueType)
	}
}
