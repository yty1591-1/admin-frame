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
	if byKey["identity.login_rate_limit.rps"].Pattern == "" {
		t.Fatal("login_rate_limit.rps must keep float pattern")
	}
}
