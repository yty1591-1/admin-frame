package app

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

type deviceSeqIDs struct{ n int64 }

func (s *deviceSeqIDs) NextString() (string, error) {
	s.n++
	return fmt.Sprintf("%d", s.n), nil
}

func TestDeviceServiceRegistersByModelCode(t *testing.T) {
	ctx := context.Background()
	devices := memory.NewDeviceRepository()
	allocator := memory.NewSNAllocator()
	service, err := NewDeviceService(devices, &deviceSeqIDs{}, allocator)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC) } // ISO week 2647

	first, err := service.Register(ctx, DeviceRegistration{ModelCode: "r31", TenantID: "tenant-1"})
	if err != nil {
		t.Fatal(err)
	}
	if first.RobotID != "XSR3126470000168" || first.Profile != domain.DefaultDeviceProfile {
		t.Fatalf("first device=%+v", first)
	}
	second, err := service.Register(ctx, DeviceRegistration{ModelCode: "R31", Profile: "spike"})
	if err != nil {
		t.Fatal(err)
	}
	wantSecond, err := domain.BuildSN("R31", "2647", 2)
	if err != nil {
		t.Fatal(err)
	}
	if second.RobotID != wantSecond || second.Profile != "spike" {
		t.Fatalf("second device=%+v want robot_id=%s", second, wantSecond)
	}
}

func TestDeviceServiceRegisterRejectsAmbiguousIdentity(t *testing.T) {
	service, err := NewDeviceService(memory.NewDeviceRepository(), &deviceSeqIDs{}, memory.NewSNAllocator())
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Register(context.Background(), DeviceRegistration{ModelCode: "R31", RobotID: "robot-1", Profile: "rk3588"})
	if !errors.Is(err, ErrInvalidDeviceRequest) {
		t.Fatalf("both model and robot_id err=%v", err)
	}
	_, err = service.Register(context.Background(), DeviceRegistration{ModelCode: "DEV"})
	if !errors.Is(err, ErrInvalidDeviceRequest) {
		t.Fatalf("DEV model err=%v", err)
	}
	_, err = service.Register(context.Background(), DeviceRegistration{RobotID: "XSR3126470000169", Profile: "rk3588"})
	if !errors.Is(err, ErrInvalidDeviceRequest) {
		t.Fatalf("bad explicit SN err=%v", err)
	}
	device, err := service.Register(context.Background(), DeviceRegistration{
		RobotID: "robot-legacy", TenantID: "t1", Profile: "rk3588",
	})
	if err != nil || device.RobotID != "robot-legacy" {
		t.Fatalf("legacy short id=%+v err=%v", device, err)
	}
}

func TestDeviceServiceRegisterNormalizesExplicitSN(t *testing.T) {
	service, err := NewDeviceService(memory.NewDeviceRepository(), &deviceSeqIDs{}, memory.NewSNAllocator())
	if err != nil {
		t.Fatal(err)
	}
	device, err := service.Register(context.Background(), DeviceRegistration{
		RobotID: "XS-R31-2647-00001-68", Profile: "rk3588",
	})
	if err != nil || device.RobotID != "XSR3126470000168" {
		t.Fatalf("device=%+v err=%v", device, err)
	}
}
