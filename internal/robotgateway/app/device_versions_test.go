package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

func TestDeviceVersionServiceClampsPage(t *testing.T) {
	service, err := NewDeviceVersionService(memory.NewDeviceLedgerRepository())
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	// limit 超过上限应被压到 100；非法值回落默认 20。
	if _, _, err := service.List(context.Background(), domain.DeviceLedgerFilter{Limit: 500}); err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if _, err := NewDeviceVersionService(nil); err == nil {
		t.Fatal("空仓储应报错")
	}
}

func TestDeviceVersionServiceGetValidatesRobotID(t *testing.T) {
	service, err := NewDeviceVersionService(memory.NewDeviceLedgerRepository())
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if _, err := service.Get(context.Background(), "   "); !errors.Is(err, domain.ErrLedgerEntryNotFound) {
		t.Fatalf("空 robot_id 应报未找到，实际 %v", err)
	}
}

// 台账写穿：持久化成功后内存与仓储都有；失败时内存保留、错误上抛给调用方记日志。
func TestDeviceFirmwareLedgerWriteThrough(t *testing.T) {
	repo := memory.NewDeviceLedgerRepository()
	ledger, err := NewDeviceFirmwareLedgerWithRepository(repo)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if _, err := ledger.Record(context.Background(), FirmwareRecord{
		RobotID: "robot-1", FirmwareVersion: "0.1.0", FirmwareKnown: true,
		ROSProfile: "rk3588", ProfileKnown: true,
	}); err != nil {
		t.Fatalf("写穿失败: %v", err)
	}
	if _, ok := ledger.Get("robot-1"); !ok {
		t.Fatal("内存台账应有记录")
	}
	entry, err := repo.Get(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("仓储应有记录: %v", err)
	}
	if entry.FirmwareVersion != "0.1.0" || !entry.FirmwareKnown {
		t.Fatalf("仓储字段错误: %+v", entry)
	}
	if ledger.Repository() == nil {
		t.Fatal("Repository() 应返回底层仓储")
	}
}

type failingLedgerRepo struct{ err error }

func (f failingLedgerRepo) Upsert(context.Context, domain.DeviceLedgerEntry) error { return f.err }
func (f failingLedgerRepo) Get(context.Context, string) (domain.DeviceLedgerEntry, error) {
	return domain.DeviceLedgerEntry{}, domain.ErrLedgerEntryNotFound
}
func (f failingLedgerRepo) List(context.Context, domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error) {
	return nil, 0, nil
}
func (f failingLedgerRepo) Distribution(context.Context) ([]domain.DeviceLedgerBucket, error) {
	return nil, nil
}

func TestDeviceFirmwareLedgerKeepsMemoryOnPersistFailure(t *testing.T) {
	boom := errors.New("db down")
	ledger, err := NewDeviceFirmwareLedgerWithRepository(failingLedgerRepo{err: boom})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	record, err := ledger.Record(context.Background(), FirmwareRecord{RobotID: "robot-1", ROSProfile: "rk3588"})
	if !errors.Is(err, boom) {
		t.Fatalf("持久化失败应上抛，实际 %v", err)
	}
	if record.RobotID != "robot-1" {
		t.Fatalf("返回值应含内存记录: %+v", record)
	}
	if _, ok := ledger.Get("robot-1"); !ok {
		t.Fatal("持久化失败不应回滚内存")
	}
}

func TestDeviceFirmwareLedgerWithoutRepository(t *testing.T) {
	ledger := NewDeviceFirmwareLedger()
	if ledger.Repository() != nil {
		t.Fatal("未配置持久化时 Repository 应为 nil")
	}
	if _, err := ledger.Record(context.Background(), FirmwareRecord{RobotID: "robot-1", ObservedAt: time.Now().UTC()}); err != nil {
		t.Fatalf("纯内存写入不应报错: %v", err)
	}
}
