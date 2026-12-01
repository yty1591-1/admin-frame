package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func ledgerEntry(robotID, profile, version string, known bool) domain.DeviceLedgerEntry {
	return domain.DeviceLedgerEntry{
		RobotID: robotID, FirmwareVersion: version, FirmwareKnown: known,
		ROSProfile: profile, ProfileKnown: profile != "", ObservedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
}

func TestDeviceLedgerUpsertOverwrites(t *testing.T) {
	repo := NewDeviceLedgerRepository()
	ctx := context.Background()
	if err := repo.Upsert(ctx, ledgerEntry("robot-1", "spike", "0.0.9", true)); err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	if err := repo.Upsert(ctx, ledgerEntry("robot-1", "rk3588", "0.1.0", true)); err != nil {
		t.Fatalf("覆盖写入失败: %v", err)
	}
	entry, err := repo.Get(ctx, "robot-1")
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if entry.ROSProfile != "rk3588" || entry.FirmwareVersion != "0.1.0" {
		t.Fatalf("应保留最新上报: %+v", entry)
	}
}

func TestDeviceLedgerGetNotFound(t *testing.T) {
	repo := NewDeviceLedgerRepository()
	if _, err := repo.Get(context.Background(), "robot-404"); !errors.Is(err, domain.ErrLedgerEntryNotFound) {
		t.Fatalf("期望 ErrLedgerEntryNotFound，实际 %v", err)
	}
}

func TestDeviceLedgerValidateRejectsEmptyRobotID(t *testing.T) {
	repo := NewDeviceLedgerRepository()
	entry := ledgerEntry("", "rk3588", "0.1.0", true)
	if err := repo.Upsert(context.Background(), entry); !errors.Is(err, domain.ErrInvalidLedgerEntry) {
		t.Fatalf("空 robot_id 应报 ErrInvalidLedgerEntry，实际 %v", err)
	}
}

func TestDeviceLedgerListFiltersAndPages(t *testing.T) {
	repo := NewDeviceLedgerRepository()
	ctx := context.Background()
	for _, entry := range []domain.DeviceLedgerEntry{
		ledgerEntry("robot-1", "rk3588", "0.1.0", true),
		ledgerEntry("robot-2", "rk3588", "0.0.9", true),
		ledgerEntry("robot-3", "spike", "", false),
	} {
		if err := repo.Upsert(ctx, entry); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
	entries, total, err := repo.List(ctx, domain.DeviceLedgerFilter{ROSProfile: "rk3588", Limit: 1})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 2 || len(entries) != 1 || entries[0].RobotID != "robot-1" {
		t.Fatalf("过滤分页错误: total=%d entries=%+v", total, entries)
	}
	entries, total, err = repo.List(ctx, domain.DeviceLedgerFilter{Offset: 1, Limit: 10})
	if err != nil || total != 3 || len(entries) != 2 || entries[0].RobotID != "robot-2" {
		t.Fatalf("偏移错误: total=%d entries=%+v err=%v", total, entries, err)
	}
}

func TestDeviceLedgerDistribution(t *testing.T) {
	repo := NewDeviceLedgerRepository()
	ctx := context.Background()
	for _, entry := range []domain.DeviceLedgerEntry{
		ledgerEntry("robot-1", "rk3588", "0.1.0", true),
		ledgerEntry("robot-2", "rk3588", "0.1.0", true),
		ledgerEntry("robot-3", "rk3588", "", false),
	} {
		if err := repo.Upsert(ctx, entry); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
	buckets, err := repo.Distribution(ctx)
	if err != nil {
		t.Fatalf("分布查询失败: %v", err)
	}
	if len(buckets) != 2 {
		t.Fatalf("应有 2 档，实际 %+v", buckets)
	}
	if buckets[0].FirmwareVersion != "0.1.0" || buckets[0].Count != 2 {
		t.Fatalf("首档应为 0.1.0 ×2: %+v", buckets[0])
	}
	if buckets[1].FirmwareKnown {
		t.Fatalf("未知版本应单独成档: %+v", buckets[1])
	}
}
