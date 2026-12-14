package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

func TestNormalizeAuditReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		reason string
		want   string
		bad    bool
	}{
		{name: "trimmed", reason: "  正式原因  ", want: "正式原因"},
		{name: "empty", bad: true},
		{name: "blank", reason: "  \t", bad: true},
		{name: "too long", reason: strings.Repeat("因", 501), bad: true},
		{name: "max runes", reason: strings.Repeat("因", 500), want: strings.Repeat("因", 500)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizeAuditReason(tc.reason)
			if tc.bad {
				var appErr *apperr.AppError
				if !errors.As(err, &appErr) || appErr.Code != apperr.CodeBadRequest {
					t.Fatalf("err = %v, want bad request", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeAuditReason: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
