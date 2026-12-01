package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	// ErrInvalidLedgerEntry 表示台账条目字段不合法。
	ErrInvalidLedgerEntry = errors.New("robotgateway: invalid device ledger entry")
	// ErrLedgerEntryNotFound 表示台账中不存在该设备。
	ErrLedgerEntryNotFound = errors.New("robotgateway: device ledger entry not found")
)

// DeviceLedgerEntry 是设备版本台账的一行（每设备仅保留最新一次上报）。
type DeviceLedgerEntry struct {
	// RobotID 是设备 SN。
	RobotID string
	// FirmwareVersion 是固件版本上报原文，未上报为空串。
	FirmwareVersion string
	// FirmwareKnown 表示版本可解析为三段式，不参与鉴权判定。
	FirmwareKnown bool
	// ROSProfile 是设备上报的 profile 原文。
	ROSProfile string
	// ProfileKnown 表示 profile 属于已知集合。
	ProfileKnown bool
	// ROSDistro 是 ROS 发行版原文，未编译 ROS 后端时为空。
	ROSDistro string
	// DistroKnown 表示发行版属于已知集合。
	DistroKnown bool
	// Issues 是契约偏差清单，分号分隔后落库。
	Issues []string
	// ObservedAt 是最近一次上报时间（UTC）。
	ObservedAt time.Time
}

// Validate 校验台账条目。
//
// 只校验「能不能落库」，不校验版本内容：未知版本是合法状态
// （旧固件不报版本），台账必须能记录它。
func (e DeviceLedgerEntry) Validate() error {
	if strings.TrimSpace(e.RobotID) == "" || len(strings.TrimSpace(e.RobotID)) > 128 {
		return ErrInvalidLedgerEntry
	}
	if len(e.FirmwareVersion) > 64 || len(e.ROSProfile) > 64 || len(e.ROSDistro) > 32 {
		return ErrInvalidLedgerEntry
	}
	if e.ObservedAt.IsZero() {
		return ErrInvalidLedgerEntry
	}
	return nil
}

// IssuesText 把偏差清单编码为落库字符串；空清单返回空串。
func (e DeviceLedgerEntry) IssuesText() string {
	return strings.Join(e.Issues, ";")
}

// DeviceLedgerFilter 是台账列表的过滤条件。
type DeviceLedgerFilter struct {
	// ROSProfile 非空时只返回该 profile 的设备。
	ROSProfile string
	// FirmwareVersion 非空时只返回该固件版本的设备。
	FirmwareVersion string
	// Limit 必须为正且不超过调用方上限。
	Limit int
	// Offset 为 0-based。
	Offset int
}

// DeviceLedgerBucket 是版本分布的一档（profile × 固件版本）。
type DeviceLedgerBucket struct {
	// ROSProfile 是 profile 原文，未上报为空串。
	ROSProfile string
	// FirmwareVersion 是固件版本原文，未上报为空串。
	FirmwareVersion string
	// FirmwareKnown 表示该版本可解析。
	FirmwareKnown bool
	// Count 是该组合的设备数。
	Count int
}

// DeviceLedgerRepository 读写设备版本台账。
type DeviceLedgerRepository interface {
	// Upsert 覆盖写入设备的最近一次版本信息。
	Upsert(ctx context.Context, entry DeviceLedgerEntry) error
	// Get 按 robot_id 查询台账条目。
	Get(ctx context.Context, robotID string) (DeviceLedgerEntry, error)
	// List 按过滤条件分页查询；返回的 total 不受分页限制。
	List(ctx context.Context, filter DeviceLedgerFilter) ([]DeviceLedgerEntry, int, error)
	// Distribution 返回 profile × 固件版本的设备数分布。
	Distribution(ctx context.Context) ([]DeviceLedgerBucket, error)
}
