package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func validDeviceLedgerEntry() DeviceLedgerEntry {
	return DeviceLedgerEntry{
		RobotID:         "robot-1",
		FirmwareVersion: "1.2.3",
		FirmwareKnown:   true,
		ROSProfile:      "rk3588",
		ProfileKnown:    true,
		ROSDistro:       "humble",
		DistroKnown:     true,
		Issues:          []string{"firmware_outdated", "profile_unknown"},
		ObservedAt:      time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC),
	}
}

func TestDeviceLedgerEntryValidate(t *testing.T) {
	if err := validDeviceLedgerEntry().Validate(); err != nil {
		t.Fatalf("valid entry rejected: %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*DeviceLedgerEntry)
	}{
		{"blank robot id", func(e *DeviceLedgerEntry) { e.RobotID = " " }},
		{"robot id too long", func(e *DeviceLedgerEntry) { e.RobotID = strings.Repeat("a", 129) }},
		{"firmware too long", func(e *DeviceLedgerEntry) { e.FirmwareVersion = strings.Repeat("a", 65) }},
		{"profile too long", func(e *DeviceLedgerEntry) { e.ROSProfile = strings.Repeat("a", 65) }},
		{"distro too long", func(e *DeviceLedgerEntry) { e.ROSDistro = strings.Repeat("a", 33) }},
		{"zero observed at", func(e *DeviceLedgerEntry) { e.ObservedAt = time.Time{} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := validDeviceLedgerEntry()
			tt.mutate(&entry)
			if err := entry.Validate(); !errors.Is(err, ErrInvalidLedgerEntry) {
				t.Fatalf("Validate() error = %v, want %v", err, ErrInvalidLedgerEntry)
			}
		})
	}
}

func TestDeviceLedgerEntryIssuesText(t *testing.T) {
	entry := validDeviceLedgerEntry()
	if got := entry.IssuesText(); got != "firmware_outdated;profile_unknown" {
		t.Fatalf("IssuesText() = %q", got)
	}
	entry.Issues = nil
	if got := entry.IssuesText(); got != "" {
		t.Fatalf("IssuesText() empty = %q", got)
	}
}
