package persistence

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func ledgerTestEntry() domain.DeviceLedgerEntry {
	return domain.DeviceLedgerEntry{
		RobotID: "robot-1", FirmwareVersion: "0.1.0", FirmwareKnown: true,
		ROSProfile: "rk3588", ProfileKnown: true, ROSDistro: "humble", DistroKnown: true,
		Issues: []string{"ros_distro unknown: melodic"}, ObservedAt: time.Date(2026, 12, 1, 1, 2, 3, 0, time.UTC),
	}
}

// Upsert 必须是一条 ON DUPLICATE KEY UPDATE，避免并发登录下的丢失更新。
func TestDeviceLedgerUpsertUsesSingleStatement(t *testing.T) {
	state := &fakeState{}
	db := newTestDB(t, state)
	repo, err := NewDeviceLedgerRepository(db)
	if err != nil {
		t.Fatalf("构造仓储失败: %v", err)
	}
	if err := repo.Upsert(context.Background(), ledgerTestEntry()); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	query := strings.ToUpper(state.exec)
	for _, want := range []string{"INSERT INTO ROBOT_GATEWAY_DEVICE_LEDGER", "ON DUPLICATE KEY UPDATE", "OBSERVED_AT"} {
		if !strings.Contains(query, want) {
			t.Fatalf("SQL 缺少 %q:/n%s", want, state.exec)
		}
	}
}

func TestDeviceLedgerGetScansRow(t *testing.T) {
	observed := time.Date(2026, 12, 1, 1, 2, 3, 0, time.UTC)
	state := &fakeState{queryRows: &fakeRows{
		columns: []string{"robot_id", "firmware_version", "firmware_known", "ros_profile",
			"profile_known", "ros_distro", "distro_known", "issues", "observed_at"},
		values: [][]driver.Value{{
			"robot-1", "0.1.0", true, "rk3588", true, "humble", true, "a;b", observed,
		}},
	}}
	db := newTestDB(t, state)
	repo, err := NewDeviceLedgerRepository(db)
	if err != nil {
		t.Fatalf("构造仓储失败: %v", err)
	}
	entry, err := repo.Get(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if entry.RobotID != "robot-1" || !entry.FirmwareKnown || entry.ROSDistro != "humble" {
		t.Fatalf("字段扫描错误: %+v", entry)
	}
	if len(entry.Issues) != 2 || entry.Issues[0] != "a" || entry.Issues[1] != "b" {
		t.Fatalf("issues 应还原为切片: %+v", entry.Issues)
	}
}

func TestDeviceLedgerGetNotFound(t *testing.T) {
	state := &fakeState{queryRows: &fakeRows{columns: []string{"robot_id"}}}
	db := newTestDB(t, state)
	repo, err := NewDeviceLedgerRepository(db)
	if err != nil {
		t.Fatalf("构造仓储失败: %v", err)
	}
	if _, err := repo.Get(context.Background(), "robot-404"); !errors.Is(err, domain.ErrLedgerEntryNotFound) {
		t.Fatalf("空结果应映射为 ErrLedgerEntryNotFound，实际 %v", err)
	}
}

// limit<=0 时只发 COUNT 查询，不拉明细（与设备列表同口径）。
func TestDeviceLedgerListCountOnly(t *testing.T) {
	state := &fakeState{queryRows: &fakeRows{columns: []string{"count"}, values: [][]driver.Value{{int64(3)}}}}
	db := newTestDB(t, state)
	repo, err := NewDeviceLedgerRepository(db)
	if err != nil {
		t.Fatalf("构造仓储失败: %v", err)
	}
	entries, total, err := repo.List(context.Background(), domain.DeviceLedgerFilter{Limit: 0})
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if total != 3 || len(entries) != 0 {
		t.Fatalf("total=%d entries=%d", total, len(entries))
	}
	if !strings.Contains(state.query, "COUNT(*)") {
		t.Fatalf("应只发计数查询: %s", state.query)
	}
}

func TestDeviceLedgerDistribution(t *testing.T) {
	state := &fakeState{queryRows: &fakeRows{
		columns: []string{"ros_profile", "firmware_version", "firmware_known", "count"},
		values: [][]driver.Value{
			{"rk3588", "0.1.0", true, int64(7)},
			{"rk3588", "", false, int64(2)},
		},
	}}
	db := newTestDB(t, state)
	repo, err := NewDeviceLedgerRepository(db)
	if err != nil {
		t.Fatalf("构造仓储失败: %v", err)
	}
	buckets, err := repo.Distribution(context.Background())
	if err != nil {
		t.Fatalf("分布查询失败: %v", err)
	}
	if len(buckets) != 2 || buckets[0].Count != 7 || buckets[1].FirmwareKnown {
		t.Fatalf("分布解析错误: %+v", buckets)
	}
	if !strings.Contains(state.query, "GROUP BY") {
		t.Fatalf("应使用聚合查询: %s", state.query)
	}
}
