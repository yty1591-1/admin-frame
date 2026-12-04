package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestNewDeviceNormalizesAndValidatesFingerprint(t *testing.T) {
	now := time.Date(2026, 11, 27, 0, 0, 0, 0, time.FixedZone("test", 8*60*60))
	device, err := NewDevice(1, " ROBOT-1 ", " tenant-1 ", strings.Repeat("A", 64), " profile-v1 ", now)
	if err != nil {
		t.Fatal(err)
	}
	if device.RobotID != "ROBOT-1" || device.TenantID != "tenant-1" || device.CertificateFingerprint != strings.Repeat("a", 64) || device.Profile != "profile-v1" {
		t.Fatalf("unexpected normalized device: %+v", device)
	}
	if device.CreatedAt.Location() != time.UTC {
		t.Fatalf("CreatedAt location = %v, want UTC", device.CreatedAt.Location())
	}
	if err := device.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceValidateRejectsInvalidState(t *testing.T) {
	device, err := NewDevice(2, "robot", "tenant", strings.Repeat("a", 64), "profile", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	device.Status = "unknown"
	if err := device.Validate(); !errors.Is(err, ErrInvalidDevice) {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestNewDeviceRejectsInvalidIdentity(t *testing.T) {
	_, err := NewDevice(1, "robot", "tenant", "invalid", "profile", time.Now())
	if !errors.Is(err, ErrInvalidDevice) {
		t.Fatalf("NewDevice() error = %v", err)
	}
	_, err = NewDevice(1, "robot", "tenant", strings.Repeat("a", 64), "", time.Now())
	if !errors.Is(err, ErrInvalidDevice) {
		t.Fatalf("NewDevice() missing profile error = %v", err)
	}
	if _, err = NewDevice(1, "robot", "", strings.Repeat("a", 64), "profile", time.Now()); err != nil {
		t.Fatalf("NewDevice() empty tenant should be allowed: %v", err)
	}
	_, err = NewDevice(0, "robot", "tenant", strings.Repeat("a", 64), "profile", time.Now())
	if !errors.Is(err, ErrInvalidDevice) {
		t.Fatalf("NewDevice() invalid ID error = %v", err)
	}
}
