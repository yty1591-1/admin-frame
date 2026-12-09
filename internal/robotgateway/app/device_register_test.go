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

func newTestDeviceService(t *testing.T) (*DeviceService, *memory.DeviceRepository) {
	t.Helper()
	devices := memory.NewDeviceRepository()
	catalog, err := memory.NewModelCatalog(nil)
	if err != nil {
		t.Fatal(err)
	}
	service, err := NewDeviceService(devices, &deviceSeqIDs{}, memory.NewSNAllocator(), catalog)
	if err != nil {
		t.Fatal(err)
	}
	return service, devices
}

func TestDeviceServiceRegistersByModelCode(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestDeviceService(t)
	service.now = func() time.Time { return time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC) } // ISO week 2647

	first, err := service.Register(ctx, DeviceRegistration{ModelCode: "q21", TenantID: "tenant-1"})
	if err != nil {
		t.Fatal(err)
	}
	wantFirst, err := domain.BuildSN("Q21", "2647", 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.RobotID != wantFirst || first.Profile != domain.DefaultDeviceProfile {
		t.Fatalf("first device=%+v want robot_id=%s", first, wantFirst)
	}
	second, err := service.Register(ctx, DeviceRegistration{ModelCode: "Q21", Profile: "spike"})
	if err != nil {
		t.Fatal(err)
	}
	wantSecond, err := domain.BuildSN("Q21", "2647", 2)
	if err != nil {
		t.Fatal(err)
	}
	if second.RobotID != wantSecond || second.Profile != "spike" {
		t.Fatalf("second device=%+v want robot_id=%s", second, wantSecond)
	}
}

func TestDeviceServiceRegisterRejectsUnregisteredModel(t *testing.T) {
	service, _ := newTestDeviceService(t)
	_, err := service.Register(context.Background(), DeviceRegistration{ModelCode: "R31"})
	if !errors.Is(err, domain.ErrModelNotFound) {
		t.Fatalf("unregistered model err=%v", err)
	}
}

func TestDeviceServiceListModelsReturnsBuiltin(t *testing.T) {
	service, _ := newTestDeviceService(t)
	models, err := service.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 3 {
		t.Fatalf("models=%d", len(models))
	}
	if models[0].Code != "Q21" || models[0].Name != "四足导盲" {
		t.Fatalf("first model=%+v", models[0])
	}
}

func TestDeviceServiceRegisterRejectsAmbiguousIdentity(t *testing.T) {
	service, _ := newTestDeviceService(t)
	_, err := service.Register(context.Background(), DeviceRegistration{ModelCode: "Q21", RobotID: "robot-1", Profile: "rk3588"})
	if !errors.Is(err, ErrInvalidDeviceRequest) {
		t.Fatalf("both model and robot_id err=%v", err)
	}
	_, err = service.Register(context.Background(), DeviceRegistration{ModelCode: "DEV"})
	if !errors.Is(err, domain.ErrModelNotFound) && !errors.Is(err, ErrInvalidDeviceRequest) {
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
	service, _ := newTestDeviceService(t)
	device, err := service.Register(context.Background(), DeviceRegistration{
		RobotID: "XS-R31-2647-00001-68", Profile: "rk3588",
	})
	if err != nil || device.RobotID != "XSR3126470000168" {
		t.Fatalf("device=%+v err=%v", device, err)
	}
}

func TestDeviceServiceListFiltersByModelCode(t *testing.T) {
	ctx := context.Background()
	service, _ := newTestDeviceService(t)
	service.now = func() time.Time { return time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC) }
	if _, err := service.Register(ctx, DeviceRegistration{ModelCode: "Q21"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Register(ctx, DeviceRegistration{ModelCode: "Q31"}); err != nil {
		t.Fatal(err)
	}
	items, total, err := service.List(ctx, DeviceListQuery{ModelCode: "q31", Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 {
		t.Fatalf("filtered=%d total=%d items=%+v", len(items), total, items)
	}
	code, ok := domain.ModelCodeFromRobotID(items[0].RobotID)
	if !ok || code != "Q31" {
		t.Fatalf("robot_id=%s code=%s", items[0].RobotID, code)
	}
	if _, _, err := service.List(ctx, DeviceListQuery{ModelCode: "ZZZ", Limit: 20}); !errors.Is(err, ErrInvalidDeviceRequest) {
		t.Fatalf("bad model_code err=%v", err)
	}
}
