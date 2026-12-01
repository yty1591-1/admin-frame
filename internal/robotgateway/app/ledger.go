package app

import (
	"sort"
	"sync"
	"time"
)

// FirmwareRecord 是一台设备最近一次上报的版本矩阵信息。
//
// 台账服务于两件事：灰度决策（哪些设备还在旧固件）与排障
// （设备自称的版本与平台预期是否一致）。它不参与鉴权判定。
type FirmwareRecord struct {
	// RobotID 是设备 SN。
	RobotID string
	// FirmwareVersion 是设备上报原文。
	FirmwareVersion string
	// FirmwareKnown 表示版本可解析为三段式。
	FirmwareKnown bool
	// ROSProfile 是设备上报的 profile 原文。
	ROSProfile string
	// ProfileKnown 表示 profile 属于已知集合。
	ProfileKnown bool
	// ROSDistro 是 ROS 发行版原文，可空。
	ROSDistro string
	// DistroKnown 表示发行版属于已知集合。
	DistroKnown bool
	// Issues 是本次上报的契约偏差，按固定顺序排列。
	Issues []string
	// ObservedAt 是平台记录该次上报的时间。
	ObservedAt time.Time
}

// DeviceFirmwareLedger 在进程内维护设备版本矩阵。
//
// 只落内存：当前没有跨重启追溯需求，持久化与分布指标见
// docs/plans/robotgateway/contract-alignment-plan.md GA-10。
type DeviceFirmwareLedger struct {
	mu      sync.RWMutex
	entries map[string]FirmwareRecord
	now     func() time.Time
}

// NewDeviceFirmwareLedger 构造空台账。
func NewDeviceFirmwareLedger() *DeviceFirmwareLedger {
	return &DeviceFirmwareLedger{
		entries: make(map[string]FirmwareRecord),
		now:     func() time.Time { return time.Now().UTC() },
	}
}

// Record 覆盖写入一台设备的版本信息并返回落库后的记录。
//
// 覆盖而不是追加：灰度关心的是「设备现在是什么版本」，
// 历史版本由日志保留，台账只维护最新态。
func (l *DeviceFirmwareLedger) Record(record FirmwareRecord) FirmwareRecord {
	if l == nil {
		return record
	}
	if record.ObservedAt.IsZero() {
		record.ObservedAt = l.now().UTC()
	}
	if record.Issues != nil {
		issues := make([]string, len(record.Issues))
		copy(issues, record.Issues)
		record.Issues = issues
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries[record.RobotID] = record
	return record
}

// Get 返回指定设备的版本记录。
func (l *DeviceFirmwareLedger) Get(robotID string) (FirmwareRecord, bool) {
	if l == nil {
		return FirmwareRecord{}, false
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	record, ok := l.entries[robotID]
	if !ok {
		return FirmwareRecord{}, false
	}
	return copyRecord(record), true
}

// copyRecord 复制一份记录，隔离 Issues 切片，避免调用方改写出参污染台账。
func copyRecord(record FirmwareRecord) FirmwareRecord {
	if record.Issues != nil {
		issues := make([]string, len(record.Issues))
		copy(issues, record.Issues)
		record.Issues = issues
	}
	return record
}

// List 返回全部记录，按 robot_id 升序。
func (l *DeviceFirmwareLedger) List() []FirmwareRecord {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]FirmwareRecord, 0, len(l.entries))
	for _, record := range l.entries {
		out = append(out, copyRecord(record))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RobotID < out[j].RobotID })
	return out
}
