package memory

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func TestDeviceRepositoryCreateLookupAndDisable(t *testing.T) {
	ctx := context.Background()
	repo := NewDeviceRepository()
	fingerprint := strings.Repeat("a", 64)
	device, err := domain.NewDevice(11, " robot-1 ", "tenant-1", fingerprint, "profile-v1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, device); err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByCertificateFingerprint(ctx, strings.ToUpper(fingerprint))
	if err != nil || got.RobotID != "robot-1" {
		t.Fatalf("GetByCertificateFingerprint() = %+v, %v", got, err)
	}
	if err := repo.SetStatus(ctx, "robot-1", domain.DeviceDisabled, time.Now()); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, "robot-1")
	if err != nil || got.Status != domain.DeviceDisabled {
		t.Fatalf("Get() after disable = %+v, %v", got, err)
	}
	if err := repo.Create(ctx, device); !errors.Is(err, domain.ErrDeviceConflict) {
		t.Fatalf("duplicate create error = %v", err)
	}
}

func TestDeviceRepositoryRejectsInvalidOperations(t *testing.T) {
	repo := NewDeviceRepository()
	ctx := context.Background()
	if _, err := repo.Get(ctx, "missing"); !errors.Is(err, domain.ErrDeviceNotFound) {
		t.Fatalf("missing device error = %v", err)
	}
	if err := repo.SetStatus(ctx, "missing", domain.DeviceDisabled, time.Now()); !errors.Is(err, domain.ErrDeviceNotFound) {
		t.Fatalf("missing status update error = %v", err)
	}
	if err := repo.SetStatus(ctx, "missing", "bad", time.Now()); !errors.Is(err, domain.ErrInvalidDevice) {
		t.Fatalf("invalid status error = %v", err)
	}
}
