package bootstrap

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/pkg/password"
)

func TestRecoverAuditPayloadDecodesIntoAuditEvent(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	payload, err := recoverAuditPayload(
		"recover-fixture",
		1900000000000000002,
		"root-admin-recover",
		"ticket-42",
		true,
		3,
		true,
		now,
	)
	if err != nil {
		t.Fatalf("recoverAuditPayload: %v", err)
	}

	var event audit.Event
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatalf("decode into audit.Event: %v (payload=%s)", err, payload)
	}
	if err := event.Validate(); err != nil {
		t.Fatalf("audit event invalid: %v", err)
	}
	if event.Action != "auth.password.reset" {
		t.Fatalf("action = %q, want auth.password.reset", event.Action)
	}
	if event.ActorID != recoverActorID || event.ActorType != "system" {
		t.Fatalf("actor = %q/%q", event.ActorID, event.ActorType)
	}
	if event.Attrs["offline_recovery"] != "true" {
		t.Fatalf("attrs.offline_recovery = %q", event.Attrs["offline_recovery"])
	}
	if event.Attrs["mfa_cleared"] != "true" {
		t.Fatalf("attrs.mfa_cleared = %q", event.Attrs["mfa_cleared"])
	}
	if event.Attrs["sessions_revoked"] != "3" {
		t.Fatalf("attrs.sessions_revoked = %q", event.Attrs["sessions_revoked"])
	}
	if event.Attrs["operator"] != "ticket-42" {
		t.Fatalf("attrs.operator = %q", event.Attrs["operator"])
	}
	for _, forbidden := range []string{"Admin#Recover2026", "password="} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("payload leaks %q: %s", forbidden, payload)
		}
	}
}

func TestGenerateRecoverPassword(t *testing.T) {
	t.Parallel()
	for i := 0; i < 8; i++ {
		got, err := generateRecoverPassword(recoverDefaultPasswordLength)
		if err != nil {
			t.Fatalf("generateRecoverPassword: %v", err)
		}
		if utf8.RuneCountInString(got) != recoverDefaultPasswordLength {
			t.Fatalf("length = %d, want %d", utf8.RuneCountInString(got), recoverDefaultPasswordLength)
		}
		if err := validateBootstrapPassword([]byte(got)); err != nil {
			t.Fatalf("generated password rejected: %v (%q)", err, got)
		}
		if _, err := password.Hash([]byte(got)); err != nil {
			t.Fatalf("hash generated password: %v", err)
		}
	}
}

func TestResolveRecoverPasswordRejectsWeak(t *testing.T) {
	t.Parallel()
	if _, err := resolveRecoverPassword("short"); err == nil {
		t.Fatal("expected weak password failure")
	}
	plain, err := resolveRecoverPassword("Admin#Recover2026!")
	if err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	clearBytes(plain)
}

func TestRecoverRootNilDB(t *testing.T) {
	t.Parallel()
	if _, err := RecoverRoot(t.Context(), nil, RecoverOptions{}); err == nil {
		t.Fatal("expected nil db error")
	}
}
