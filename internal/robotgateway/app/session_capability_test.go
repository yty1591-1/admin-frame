package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func TestLedgerRecordsLatestPerDevice(t *testing.T) {
	ledger := NewDeviceFirmwareLedger()
	first, err := ledger.Record(context.Background(), FirmwareRecord{RobotID: "robot-2", FirmwareVersion: "0.0.9", ROSProfile: "spike"})
	if err != nil {
		t.Fatalf("记录失败: %v", err)
	}
	if first.ObservedAt.IsZero() {
		t.Fatal("记录应自动补时间戳")
	}
	if _, err := ledger.Record(context.Background(), FirmwareRecord{
		RobotID: "robot-1", FirmwareVersion: "0.1.0", FirmwareKnown: true,
		ROSProfile: "rk3588", ProfileKnown: true, Issues: []string{"ros_distro unknown: melodic"},
	}); err != nil {
		t.Fatalf("记录失败: %v", err)
	}
	// 同一设备再次上报应覆盖，而不是追加。
	if _, err := ledger.Record(context.Background(), FirmwareRecord{RobotID: "robot-2", FirmwareVersion: "0.1.0", FirmwareKnown: true, ROSProfile: "rk3588", ProfileKnown: true}); err != nil {
		t.Fatalf("记录失败: %v", err)
	}

	record, ok := ledger.Get("robot-2")
	if !ok || record.FirmwareVersion != "0.1.0" || !record.FirmwareKnown {
		t.Fatalf("应覆盖为最新上报: %+v ok=%v", record, ok)
	}
	list := ledger.List()
	if len(list) != 2 || list[0].RobotID != "robot-1" || list[1].RobotID != "robot-2" {
		t.Fatalf("列表应按 robot_id 升序: %+v", list)
	}
}

func TestLedgerCopiesIssues(t *testing.T) {
	ledger := NewDeviceFirmwareLedger()
	issues := []string{"firmware_version missing"}
	if _, err := ledger.Record(context.Background(), FirmwareRecord{RobotID: "robot-1", Issues: issues}); err != nil {
		t.Fatalf("记录失败: %v", err)
	}
	issues[0] = "mutated"

	record, _ := ledger.Get("robot-1")
	if record.Issues[0] != "firmware_version missing" {
		t.Fatalf("入参切片不应影响台账: %v", record.Issues)
	}
	record.Issues[0] = "mutated-again"
	again, _ := ledger.Get("robot-1")
	if again.Issues[0] != "firmware_version missing" {
		t.Fatalf("读出的切片不应反向污染台账: %v", again.Issues)
	}
}

func TestNilLedgerIsSafe(t *testing.T) {
	var ledger *DeviceFirmwareLedger
	if _, ok := ledger.Get("robot-1"); ok {
		t.Fatal("nil 台账不应返回记录")
	}
	if list := ledger.List(); list != nil {
		t.Fatalf("nil 台账应返回 nil: %v", list)
	}
}

func TestHelloRecordedKeepsConnection(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	registry.Connected("robot-1")
	info := HelloInfo{
		FirmwareVersion: "0.1.0", FirmwareKnown: true,
		ROSProfile: "rk3588", ProfileKnown: true,
		ROSDistro: "humble", DistroKnown: true,
	}
	if err := registry.HelloRecorded("robot-1", info); err != nil {
		t.Fatalf("记录 hello 失败: %v", err)
	}
	state, ok := registry.Snapshot("robot-1")
	if !ok || !state.Connected {
		t.Fatal("记录 hello 不应改变在线状态")
	}
	if state.FirmwareVersion != "0.1.0" || !state.FirmwareKnown || state.ROSProfile != "rk3588" || state.ROSDistro != "humble" {
		t.Fatalf("版本字段未落库: %+v", state)
	}
}

func TestHelloRecordedRequiresConnectedSession(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	if err := registry.HelloRecorded("robot-1", HelloInfo{}); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("离线会话应报 ErrSessionUnavailable，实际 %v", err)
	}
}

// 契约 §5.4：未装载授权前零权限；HasScope 是唯一判定入口。
func TestHasScopeBeforeNegotiationIsFalse(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	registry.Connected("robot-1")
	if registry.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("未协商授权时不应持有任何能力位")
	}
	if err := registry.CapabilitiesGranted("robot-1", "fnv1a:0000000000000001", []string{"state.subscribe"}, []string{"/battery_state"}); err != nil {
		t.Fatalf("写入授权失败: %v", err)
	}
	if !registry.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("授权后应持有 state.subscribe")
	}
	if registry.HasScope("robot-1", domain.ScopeMotionCommand) {
		t.Fatal("未授权的能力位不应通过")
	}
}

func TestCapabilitySnapshotIsCopy(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	registry.Connected("robot-1")
	if err := registry.CapabilitiesGranted("robot-1", "rev", []string{"state.subscribe"}, []string{"/battery_state"}); err != nil {
		t.Fatalf("写入授权失败: %v", err)
	}
	state, _ := registry.Capability("robot-1")
	state.Scopes[0] = "motion.command"
	again, _ := registry.Capability("robot-1")
	if again.Scopes[0] != "state.subscribe" {
		t.Fatalf("快照应隔离内部切片: %v", again.Scopes)
	}
}

// 平台下发吊销后：连接仍在、密钥未就绪、业务入口按 ErrKeysNotReady 拒绝。
func TestKeysResetKeepsSessionButBlocksReady(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	registry.Connected("robot-1")
	if err := registry.KeysProvisioned("robot-1", "v1"); err != nil {
		t.Fatalf("标记密钥就绪失败: %v", err)
	}
	if _, err := registry.Ready("robot-1"); err != nil {
		t.Fatalf("就绪后 Ready 应成功: %v", err)
	}
	if err := registry.KeysReset("robot-1"); err != nil {
		t.Fatalf("重置密钥状态失败: %v", err)
	}
	if _, err := registry.Ready("robot-1"); !errors.Is(err, ErrKeysNotReady) {
		t.Fatalf("重置后应报 ErrKeysNotReady，实际 %v", err)
	}
	if _, online := registry.Snapshot("robot-1"); !online {
		t.Fatal("重置密钥不应移除会话")
	}
	if err := registry.KeysReset("robot-404"); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("离线设备应报 ErrSessionUnavailable，实际 %v", err)
	}
}

func TestKeysProvisionedRequiresVersion(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	registry.Connected("robot-1")
	if err := registry.KeysProvisioned("robot-1", ""); !errors.Is(err, ErrKeysNotReady) {
		t.Fatalf("空版本应报 ErrKeysNotReady，实际 %v", err)
	}
	if err := registry.KeysProvisioned("robot-404", "v1"); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("离线设备应报 ErrSessionUnavailable，实际 %v", err)
	}
	if err := registry.RequireProvisioned(context.Background(), "robot-1", "v1"); !errors.Is(err, ErrKeysNotReady) {
		t.Fatalf("未就绪时应报 ErrKeysNotReady，实际 %v", err)
	}
}

func TestDisconnectedDropsAllState(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	registry.Connected("robot-1")
	if err := registry.HelloRecorded("robot-1", HelloInfo{FirmwareVersion: "0.1.0", FirmwareKnown: true}); err != nil {
		t.Fatalf("记录 hello 失败: %v", err)
	}
	if err := registry.CapabilitiesGranted("robot-1", "rev", []string{"state.subscribe"}, []string{"/battery_state"}); err != nil {
		t.Fatalf("写入授权失败: %v", err)
	}
	registry.Disconnected("robot-1")
	if registry.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("断开后不应残留授权")
	}
	if _, ok := registry.Snapshot("robot-1"); ok {
		t.Fatal("断开后应清理会话")
	}
}

func TestSessionUpdatedAtAdvances(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	registry.now = func() time.Time { return base }
	registry.Connected("robot-1")
	first, _ := registry.Snapshot("robot-1")
	registry.now = func() time.Time { return base.Add(time.Minute) }
	if err := registry.HelloRecorded("robot-1", HelloInfo{FirmwareVersion: "0.1.0"}); err != nil {
		t.Fatalf("记录 hello 失败: %v", err)
	}
	second, _ := registry.Snapshot("robot-1")
	if !second.UpdatedAt.After(first.UpdatedAt) {
		t.Fatalf("更新后时间戳应前进: %v -> %v", first.UpdatedAt, second.UpdatedAt)
	}
}
