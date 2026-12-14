package config_test

import (
	"testing"

	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverExpectedPlatformKeys(t *testing.T) {
	fields := platformconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "platform" {
			t.Fatalf("field %q namespace=%q, want platform", field.Key, field.Namespace)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate platform field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	required := []string{
		"server.addr", "server.shutdown_timeout",
		"log.level", "auth.mode", "auth.jwt.issuer", "auth.jwt.audience",
		"db.driver", "redis.password", "storage.driver", "storage.s3.access_key",
		"id.node_id_source", "idempotency.enabled", "rate_limit.rps",
		"async.driver", "async.outbox.lease", "async.outbox.max_attempts",
		"async.consumer.visibility_timeout", "async.outbox.publish_in_api",
	}
	for _, key := range required {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing platform field %q", key)
		}
	}

	if got := byKey["server.addr"].BindingPath; got != "addr" {
		t.Fatalf("server.addr binding=%q, want addr", got)
	}
	if got := byKey["server.shutdown_timeout"].BindingPath; got != "shutdown_timeout" {
		t.Fatalf("server.shutdown_timeout binding=%q", got)
	}
	if !byKey["log.level"].Reloadable {
		t.Fatal("log.level must be reloadable")
	}
	if string(byKey["db.driver"].EnvDefaults["prod-like"]) != `"mysql"` {
		t.Fatalf("db.driver prod-like default=%s", byKey["db.driver"].EnvDefaults["prod-like"])
	}
	if string(byKey["auth.mode"].EnvDefaults["non-prod"]) != `"demo"` {
		t.Fatalf("auth.mode non-prod default=%s", byKey["auth.mode"].EnvDefaults["non-prod"])
	}
	if !byKey["auth.jwt.issuer"].Required || !byKey["auth.jwt.audience"].Required {
		t.Fatal("auth.jwt.issuer/audience must remain required")
	}
	audience := byKey["auth.jwt.audience"]
	if audience.ValueType != configspec.ValueTypeArray ||
		audience.ElementType != configspec.ValueTypeString ||
		!audience.UniqueItems {
		t.Fatalf("auth.jwt.audience must be array<string> unique, got type=%s element=%s unique=%v",
			audience.ValueType, audience.ElementType, audience.UniqueItems)
	}
	if byKey["tracing.sample_ratio"].ValueType != configspec.ValueTypeNumber {
		t.Fatalf("tracing.sample_ratio type=%s, want number", byKey["tracing.sample_ratio"].ValueType)
	}
	if byKey["rate_limit.rps"].ValueType != configspec.ValueTypeNumber {
		t.Fatalf("rate_limit.rps type=%s, want number", byKey["rate_limit.rps"].ValueType)
	}
	if string(byKey["redis.addr"].EnvDefaults["non-prod"]) != `"redis:6379"` {
		t.Fatalf("redis.addr non-prod default=%s", byKey["redis.addr"].EnvDefaults["non-prod"])
	}
	if byKey["redis.addr"].NoDefaultReason != "" {
		t.Fatal("redis.addr uses envDefaults for non-prod; must not set no_default_reason")
	}
	if byKey["redis.password"].SecretRule == nil || byKey["redis.password"].SecretRule.AutoGenerate {
		t.Fatal("redis.password must carry non-autogen secret rule")
	}
	if byKey["auth.jwt.private_key"].SecretRule == nil || !byKey["auth.jwt.private_key"].SecretRule.AutoGenerate {
		t.Fatal("auth.jwt.private_key must auto-generate")
	}
	if got := len(platformconfig.ValueAliases()); got != 2 {
		t.Fatalf("ValueAliases len=%d, want 2", got)
	}
}
