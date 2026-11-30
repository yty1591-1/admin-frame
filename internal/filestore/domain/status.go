package domain

import (
	"fmt"
	"strings"
)

// Status 是文件对象的生命周期状态（docs/design/filestore/filestore.md §3.2）。
//
// 状态迁移严格单调：`pending → active|expired`、`active → deleted|quarantined`、
// `quarantined → active|rejected`、`deleted → active|purged`。终态
// `rejected` / `expired` / `purged` 不可再迁移。
type Status string

// 文件对象状态取值。
const (
	// StatusPending 票据已签、元数据未登记（对象可能存在）。
	StatusPending Status = "pending"
	// StatusActive 唯一可下载状态。
	StatusActive Status = "active"
	// StatusQuarantined 内容扫描中（M4 启用后才会出现）。
	StatusQuarantined Status = "quarantined"
	// StatusRejected 扫描拒绝，对象已删除。
	StatusRejected Status = "rejected"
	// StatusDeleted 回收站，对象仍在桶内且仍占配额。
	StatusDeleted Status = "deleted"
	// StatusPurged 物理已删，仅留审计痕迹。
	StatusPurged Status = "purged"
	// StatusExpired 票据超时，对象已尽力删除。
	StatusExpired Status = "expired"
)

// Statuses 返回全部状态（顺序与文档状态机一致）。
func Statuses() []Status {
	return []Status{
		StatusPending, StatusActive, StatusQuarantined,
		StatusRejected, StatusDeleted, StatusPurged, StatusExpired,
	}
}

// Valid 报告状态是否为已知枚举。
func (s Status) Valid() bool {
	for _, known := range Statuses() {
		if s == known {
			return true
		}
	}
	return false
}

// Terminal 报告状态是否为终态（不可再迁移）。
func (s Status) Terminal() bool {
	switch s {
	case StatusRejected, StatusExpired, StatusPurged:
		return true
	default:
		return false
	}
}

// Downloadable 报告该状态是否允许签发下载地址。
//
// 只有 active 可下载：pending 的对象尚未登记（可能是攻击者直接 PUT 的
// 半成品），quarantined / rejected 是待判定或已判定为危险内容，
// deleted 虽在桶里但对业务已不可见。
func (s Status) Downloadable() bool {
	return s == StatusActive
}

// CountsQuota 报告该状态是否计入租户配额。
//
// pending 计入：票据签出即预占，不占配额会让并发签票据集体穿透限额。
// deleted 也计入：软删不删对象，释放配额会让「删了还能恢复」与
// 「配额已退」同时成立，账对不上（docs/design/filestore/filestore.md §5.3）。
func (s Status) CountsQuota() bool {
	switch s {
	case StatusPending, StatusActive, StatusQuarantined, StatusDeleted:
		return true
	default:
		return false
	}
}

// CanTransitionTo 报告状态迁移是否合法。
func (s Status) CanTransitionTo(next Status) bool {
	switch s {
	case StatusPending:
		return next == StatusActive || next == StatusExpired
	case StatusActive:
		return next == StatusDeleted || next == StatusQuarantined
	case StatusQuarantined:
		return next == StatusActive || next == StatusRejected
	case StatusDeleted:
		return next == StatusActive || next == StatusPurged
	default:
		return false
	}
}

// TransitionTo 执行状态迁移；非法迁移返回 ErrConflict（不修改接收者）。
func (s Status) TransitionTo(next Status) (Status, error) {
	if !s.CanTransitionTo(next) {
		return s, fmt.Errorf("%w: cannot move file from %s to %s", ErrConflict, s, next)
	}
	return next, nil
}

// ParseStatus 解析状态字符串（仓储读取用）。
func ParseStatus(value string) (Status, error) {
	status := Status(strings.TrimSpace(value))
	if !status.Valid() {
		return "", fmt.Errorf("%w: unknown file status %q", ErrInvalidArgument, value)
	}
	return status, nil
}

// String 返回状态字面量。
func (s Status) String() string { return string(s) }
