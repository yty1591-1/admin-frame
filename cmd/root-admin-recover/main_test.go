package main

import (
	"strings"
	"testing"
)

func TestNormalizeOpenDriver(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in   string
		want string
	}{
		{"mysql", "mysql"},
		{"MariaDB", "mysql"},
		{"postgres", "pgx"},
		{"postgresql", "pgx"},
		{"pgx", "pgx"},
	}
	for _, tc := range cases {
		got, err := normalizeOpenDriver(tc.in)
		if err != nil {
			t.Fatalf("normalizeOpenDriver(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("normalizeOpenDriver(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if _, err := normalizeOpenDriver("memory"); err == nil {
		t.Fatal("expected memory driver rejection")
	}
}

func TestRunRequiresConfirm(t *testing.T) {
	t.Parallel()
	err := run(t.Context(), options{Confirm: "yes"})
	if err == nil || !strings.Contains(err.Error(), "-confirm=YES") {
		t.Fatalf("expected confirm guard, got %v", err)
	}
}

func TestFirstNonEmpty(t *testing.T) {
	t.Parallel()
	if got := firstNonEmpty("", "  ", "secret"); got != "secret" {
		t.Fatalf("firstNonEmpty = %q, want secret", got)
	}
	if got := firstNonEmpty("", ""); got != "" {
		t.Fatalf("firstNonEmpty empty = %q", got)
	}
}
