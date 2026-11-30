package domain

import (
	"errors"
	"testing"
	"time"
)

func TestNewKeySetAcceptsPublicJWKS(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.FixedZone("CST", 8*3600))
	jwks := `{"keys":[{"kty":"EC","crv":"P-256","kid":"v1","x":"abc","y":"def"}]}`
	set, err := NewKeySet(" robot-1 ", " v1 ", jwks, now)
	if err != nil {
		t.Fatalf("NewKeySet: %v", err)
	}
	if set.RobotID != "robot-1" || set.Version != "v1" || set.JWKS != jwks {
		t.Fatalf("unexpected set: %+v", set)
	}
	if set.UpdatedAt.Location() != time.UTC {
		t.Fatalf("UpdatedAt location = %v, want UTC", set.UpdatedAt.Location())
	}
}

func TestNewKeySetRejectsInvalidInput(t *testing.T) {
	now := time.Now()
	valid := `{"keys":[{"kty":"EC","kid":"v1"}]}`
	cases := []struct {
		name    string
		robotID string
		version string
		jwks    string
		now     time.Time
	}{
		{"empty robot", "", "v1", valid, now},
		{"empty version", "robot", "", valid, now},
		{"empty jwks", "robot", "v1", "", now},
		{"zero time", "robot", "v1", valid, time.Time{}},
		{"bad json", "robot", "v1", "{", now},
		{"empty keys", "robot", "v1", `{"keys":[]}`, now},
		{"missing kid", "robot", "v1", `{"keys":[{"kty":"EC"}]}`, now},
		{"missing kty", "robot", "v1", `{"keys":[{"kid":"v1"}]}`, now},
		{"private field d", "robot", "v1", `{"keys":[{"kty":"EC","kid":"v1","d":"secret"}]}`, now},
		{"blank kid", "robot", "v1", `{"keys":[{"kty":"EC","kid":" "}]}`, now},
		{"duplicate kid", "robot", "v1", `{"keys":[{"kty":"EC","kid":"v1"},{"kty":"EC","kid":"v1"}]}`, now},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewKeySet(tc.robotID, tc.version, tc.jwks, tc.now)
			if !errors.Is(err, ErrInvalidJWKS) {
				t.Fatalf("NewKeySet() error = %v, want ErrInvalidJWKS", err)
			}
		})
	}
}
