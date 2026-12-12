package bootstrap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/identity/domain"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// TestAuditPayloadDecodesIntoAuditEvent 守护引导审计载荷与消费端结构的兼容性。
//
// 回归背景：attrs 曾写入 bool，消费端 audit.Event.Attrs 是 map[string]string，
// 解码失败被 Relay 判为永久错误并进死信——引导管理员建号在生产上也查不到审计。
func TestAuditPayloadDecodesIntoAuditEvent(t *testing.T) {
	now := time.Date(2026, 11, 10, 6, 0, 0, 0, time.UTC)
	payload, err := auditPayload(1900000000000000002, "subject-index-fixture", "config-api", now)
	if err != nil {
		t.Fatalf("auditPayload: %v", err)
	}

	var event audit.Event
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatalf("decode into audit.Event: %v (payload=%s)", err, payload)
	}
	if err := event.Validate(); err != nil {
		t.Fatalf("audit event invalid: %v", err)
	}
	if event.Action != "auth.account.created" {
		t.Fatalf("action = %q, want auth.account.created", event.Action)
	}
	if event.Channel != "admin" || event.ActorType != "system" {
		t.Fatalf("channel/actor_type = %q/%q, want admin/system", event.Channel, event.ActorType)
	}
	if event.ResourceID != "1900000000000000002" {
		t.Fatalf("resource_id = %q, want account id", event.ResourceID)
	}
	if event.Attrs["initial_credential_reset"] != "true" {
		t.Fatalf("attrs.initial_credential_reset = %q, want \"true\"", event.Attrs["initial_credential_reset"])
	}
	if event.Attrs["root_admin"] != "true" {
		t.Fatalf("attrs.root_admin = %q, want \"true\"", event.Attrs["root_admin"])
	}
	if event.Attrs["subject_index"] != "subject-index-fixture" {
		t.Fatalf("attrs.subject_index = %q", event.Attrs["subject_index"])
	}
	// 载荷不得出现明文登录名或口令。
	for _, forbidden := range []string{"admin@example.com", "Admin#Bootstrap2026"} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("payload leaks plaintext %q: %s", forbidden, payload)
		}
	}
}

func TestValidateBootstrapPassword(t *testing.T) {
	if err := validateBootstrapPassword([]byte("short")); err == nil {
		t.Fatal("expected short password failure")
	}
	if err := validateBootstrapPassword([]byte("alllowercase12")); err == nil {
		t.Fatal("expected weak password failure")
	}
	if err := validateBootstrapPassword([]byte("Admin#Bootstrap2026")); err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
}

func TestResolveRootDisplayName(t *testing.T) {
	if got := resolveRootDisplayName(""); got != defaultRootDisplayName {
		t.Fatalf("empty = %q, want default", got)
	}
	if got := resolveRootDisplayName("  配置运营  "); got != "配置运营" {
		t.Fatalf("trimmed = %q", got)
	}
	long := strings.Repeat("名", domain.MaxDisplayNameLen+3)
	got := resolveRootDisplayName(long)
	if utf8.RuneCountInString(got) != domain.MaxDisplayNameLen {
		t.Fatalf("truncated runes = %d, want %d", utf8.RuneCountInString(got), domain.MaxDisplayNameLen)
	}
}
