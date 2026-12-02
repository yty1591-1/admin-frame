package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validTunnelSessionRecord() TunnelSessionRecord {
	return TunnelSessionRecord{
		RobotID:    "robot-1",
		PodName:    "robot-tunnel-0",
		PodIP:      "10.0.0.1",
		Generation: 42,
		ExpiresAt:  time.Date(2026, 12, 2, 0, 1, 0, 0, time.UTC),
		UpdatedAt:  time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
}

func TestTunnelSessionRecordValidate(t *testing.T) {
	if err := validTunnelSessionRecord().Validate(); err != nil {
		t.Fatalf("valid record rejected: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*TunnelSessionRecord)
	}{
		{"blank robot id", func(r *TunnelSessionRecord) { r.RobotID = " " }},
		{"robot id too long", func(r *TunnelSessionRecord) { r.RobotID = strings.Repeat("a", 129) }},
		{"blank pod name", func(r *TunnelSessionRecord) { r.PodName = " " }},
		{"pod name too long", func(r *TunnelSessionRecord) { r.PodName = strings.Repeat("a", 254) }},
		{"pod ip too long", func(r *TunnelSessionRecord) { r.PodIP = strings.Repeat("a", 65) }},
		{"zero generation", func(r *TunnelSessionRecord) { r.Generation = 0 }},
		{"zero expires at", func(r *TunnelSessionRecord) { r.ExpiresAt = time.Time{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			record := validTunnelSessionRecord()
			tt.mutate(&record)
			if err := record.Validate(); !errors.Is(err, ErrInvalidSessionRecord) {
				t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidSessionRecord)
			}
		})
	}
}

func TestTunnelSessionRecordExpired(t *testing.T) {
	record := validTunnelSessionRecord()
	expires := record.ExpiresAt

	if record.Expired(expires.Add(-time.Second)) {
		t.Fatal("record should be live before ExpiresAt")
	}
	if !record.Expired(expires) {
		t.Fatal("record should expire at ExpiresAt")
	}
	if !record.Expired(expires.Add(time.Second)) {
		t.Fatal("record should be expired after ExpiresAt")
	}
}
