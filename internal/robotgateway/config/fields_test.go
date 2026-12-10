package config_test

import (
	"testing"

	robotgatewayconfig "github.com/admin-frame/admin-frame/internal/robotgateway/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverRobotGatewayKeys(t *testing.T) {
	fields := robotgatewayconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "robotgateway" {
			t.Fatalf("field %q namespace=%q, want robotgateway", field.Key, field.Namespace)
		}
		if field.Owner != "team-platform" {
			t.Fatalf("field %q owner=%q", field.Key, field.Owner)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate robotgateway field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	required := []string{
		"robotgateway.token.issuer", "robotgateway.token.max_ttl",
		"robotgateway.signing.kid", "robotgateway.signing.private_key_ref",
		"robotgateway.signing.private_key", "robotgateway.tunnel.enabled",
		"robotgateway.tunnel.listen_addr", "robotgateway.tunnel.client_ca_ref",
	}
	if len(byKey) != len(required) {
		t.Fatalf("field count=%d, want %d", len(byKey), len(required))
	}
	for _, key := range required {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing robotgateway field %q", key)
		}
	}

	privateKey := byKey["robotgateway.signing.private_key"]
	if !privateKey.Sensitive || privateKey.SecretRule == nil || privateKey.SecretRule.Algorithm != "ec-p256-pem" {
		t.Fatalf("signing.private_key must keep SecretRule ec-p256-pem, got %+v", privateKey)
	}
	if byKey["robotgateway.signing.private_key_ref"].SecretRule != nil {
		t.Fatal("private_key_ref must stay Sensitive without generation rule")
	}
	if got := byKey["robotgateway.token.issuer"].Default; got != "admin-frame" {
		t.Fatalf("token.issuer default=%q", got)
	}
}
