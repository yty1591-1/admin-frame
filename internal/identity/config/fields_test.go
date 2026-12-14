package config_test

import (
	"testing"

	identityconfig "github.com/admin-frame/admin-frame/internal/identity/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverIdentityKeys(t *testing.T) {
	fields := identityconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "identity" {
			t.Fatalf("field %q namespace=%q, want identity", field.Key, field.Namespace)
		}
		if field.Owner != "team-identity" {
			t.Fatalf("field %q owner=%q", field.Key, field.Owner)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate identity field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	if len(byKey) < 90 {
		t.Fatalf("identity field count=%d, want at least 90", len(byKey))
	}

	required := []string{
		"identity.hash_key", "identity.enabled", "identity.access_ttl",
		"identity.mfa.admin_required", "identity.sms.driver", "identity.sms.template_id",
		"identity.scim.provider", "identity.consumer.delete_reauth_window",
		"identity.login_rate_limit.rps",
	}
	for _, key := range required {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing identity field %q", key)
		}
	}

	mfa := byKey["identity.mfa.admin_required"]
	if string(mfa.EnvDefaults["prod-like"]) != "true" || string(mfa.EnvDefaults["non-prod"]) != "false" {
		t.Fatalf("mfa.admin_required env defaults=%v", mfa.EnvDefaults)
	}
	if !byKey["identity.hash_key"].Sensitive || byKey["identity.hash_key"].SecretRule == nil {
		t.Fatal("hash_key must be sensitive with SecretRule")
	}
	smsTemplate := byKey["identity.sms.template_id"]
	if len(smsTemplate.Default) != 0 || smsTemplate.NoDefaultReason == "" {
		t.Fatalf("sms.template_id must declare no shared default, got %+v", smsTemplate)
	}
	provider := byKey["identity.scim.provider"]
	if provider.Pattern == "" || provider.NoDefaultReason == "" {
		t.Fatalf("scim.provider must keep pattern and no-default reason, got %+v", provider)
	}
	loginRPS := byKey["identity.login_rate_limit.rps"]
	if loginRPS.ValueType != configspec.ValueTypeNumber || loginRPS.MinNumber == nil || *loginRPS.MinNumber != 0 {
		t.Fatalf("login_rate_limit.rps must be number with min=0, got type=%s min=%v",
			loginRPS.ValueType, loginRPS.MinNumber)
	}
	scopes := byKey["identity.m2m.allowed_scopes"]
	if scopes.ValueType != configspec.ValueTypeArray ||
		scopes.ElementType != configspec.ValueTypeString ||
		!scopes.UniqueItems {
		t.Fatalf("allowed_scopes must be array<string> unique, got type=%s element=%s unique=%v",
			scopes.ValueType, scopes.ElementType, scopes.UniqueItems)
	}
	roleMap := byKey["identity.scim.group_role_map"]
	if roleMap.ValueType != configspec.ValueTypeMap ||
		roleMap.MapValueType != configspec.ValueTypeString {
		t.Fatalf("group_role_map must be map<string>, got type=%s map_value=%s",
			roleMap.ValueType, roleMap.MapValueType)
	}
}
