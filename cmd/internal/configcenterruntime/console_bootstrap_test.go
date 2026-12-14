package configcenterruntime

import (
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
)

func TestValidateConsoleBootstrapNotReady(t *testing.T) {
	t.Parallel()
	if err := ValidateConsoleBootstrap("prod", &ConsoleBootstrap{Ready: false}); err != nil {
		t.Fatalf("not ready must pass: %v", err)
	}
	if err := ValidateConsoleBootstrap("prod", nil); err != nil {
		t.Fatalf("nil boot must pass: %v", err)
	}
}

func TestValidateConsoleBootstrapReadyLocal(t *testing.T) {
	t.Parallel()
	boot := &ConsoleBootstrap{ //nolint:gosec // G101: 单测夹具密钥，非生产凭据。
		Ready:              true,
		Status:             domain.InstallReady,
		JWTSecret:          "jwt-secret-at-least-32-bytes-long!!",
		IdentityHashKey:    "hash-key-32-bytes-abcdefghijklmn",
		IdentitySubjectKey: "subject-key-32-bytes-abcdefghijk",
	}
	if err := ValidateConsoleBootstrap("dev", boot); err != nil {
		t.Fatalf("local ready without redis must pass: %v", err)
	}
	boot.JWTSecret = ""
	if err := ValidateConsoleBootstrap("dev", boot); err == nil || !strings.Contains(err.Error(), consoleJWTSecretName) {
		t.Fatalf("err=%v want jwt missing", err)
	}
}

func TestValidateConsoleBootstrapReadyProd(t *testing.T) {
	t.Parallel()
	boot := &ConsoleBootstrap{ //nolint:gosec // G101: 单测夹具密钥，非生产凭据。
		Ready:                true,
		Status:               domain.InstallReady,
		RedisAddr:            "redis:6379",
		JWTSecret:            "jwt-secret-at-least-32-bytes-long!!",
		IdentityHashKey:      "hash-key-32-bytes-abcdefghijklmn",
		IdentitySubjectKey:   "subject-key-32-bytes-abcdefghijk",
		IdentityMFASecretKey: "mfa-secret-key-32-bytes-abcdefgh",
	}
	if err := ValidateConsoleBootstrap("prod", boot); err != nil {
		t.Fatalf("complete prod bootstrap must pass: %v", err)
	}
	boot.RedisAddr = ""
	if err := ValidateConsoleBootstrap("prod", boot); err == nil || !strings.Contains(err.Error(), "redis.addr") {
		t.Fatalf("err=%v want redis.addr", err)
	}
	boot.RedisAddr = "redis:6379"
	boot.IdentityMFASecretKey = ""
	if err := ValidateConsoleBootstrap("prod", boot); err == nil || !strings.Contains(err.Error(), consoleIdentityMFASecretName) {
		t.Fatalf("err=%v want mfa secret", err)
	}
}

func TestParseRedisDB(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want int
	}{
		{"", 0},
		{" 3 ", 3},
		{"bad", 0},
		{"-1", -1},
	}
	for _, tc := range cases {
		if got := parseRedisDB(tc.in); got != tc.want {
			t.Fatalf("parseRedisDB(%q)=%d want %d", tc.in, got, tc.want)
		}
	}
}
