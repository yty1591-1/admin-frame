package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	// ErrInvalidSessionRecord 表示注册表记录字段不合法。
	ErrInvalidSessionRecord = errors.New("robotgateway: invalid tunnel session record")
	// ErrSessionRecordNotFound 表示注册表中没有该设备（从未登录或已被清理）。
	ErrSessionRecordNotFound = errors.New("robotgateway: tunnel session record not found")
	// ErrSessionRecordStale 表示有记录但已过期（设备掉线未及删除）。
	//
	// 与 NotFound 分开：过期说明「曾经连过、现在大概率掉线」，未命中说明
	// 「从来没见过」。运维判断方向不同，指标 hit/miss/stale 三态也依赖它。
	ErrSessionRecordStale = errors.New("robotgateway: tunnel session record expired")
)

// TunnelSessionRecord 是注册表的一行：设备当前连在哪个副本。
type TunnelSessionRecord struct {
	// RobotID 是设备 SN。
	RobotID string
	// PodName 是持有该设备连接的 pod 名（StatefulSet ordinal 稳定）。
	PodName string
	// PodIP 是 DNS 解析失败时的直连兜底，空表示未采集。
	PodIP string
	// Generation 是连接令牌（随机 63 位），仅用于相等比较。
	Generation int64
	// ExpiresAt 是最近一次心跳续期后的过期时刻。
	ExpiresAt time.Time
	// UpdatedAt 是最后写入时刻。
	UpdatedAt time.Time
}

// Validate 校验记录能否落库。
func (r TunnelSessionRecord) Validate() error {
	if strings.TrimSpace(r.RobotID) == "" || len(strings.TrimSpace(r.RobotID)) > 128 {
		return ErrInvalidSessionRecord
	}
	if strings.TrimSpace(r.PodName) == "" || len(r.PodName) > 253 {
		return ErrInvalidSessionRecord
	}
	if len(r.PodIP) > 64 {
		return ErrInvalidSessionRecord
	}
	if r.Generation == 0 {
		return ErrInvalidSessionRecord
	}
	if r.ExpiresAt.IsZero() {
		return ErrInvalidSessionRecord
	}
	return nil
}

// Expired 判断记录在 now 时刻是否已过期。
func (r TunnelSessionRecord) Expired(now time.Time) bool {
	return !r.ExpiresAt.After(now)
}

// TunnelSessionRepository 读写隧道会话位置注册表。
type TunnelSessionRepository interface {
	// Upsert 覆盖写入设备的当前会话位置。
	Upsert(ctx context.Context, record TunnelSessionRecord) error
	// Renew 仅更新 generation 匹配的现有记录，不插入缺失记录。
	Renew(ctx context.Context, record TunnelSessionRecord) (bool, error)
	// InsertIfAbsent 仅在设备尚无记录时插入，用于失败登记的安全重试。
	InsertIfAbsent(ctx context.Context, record TunnelSessionRecord) (bool, error)
	// Delete 仅在 generation 匹配时删除；返回是否真的删掉了一行。
	//
	// 返回 false 有两种含义：记录已过期被清理，或设备已在别的副本重新登录
	// （token 不同）。两者都不该报错——迟到删除是正常事件。
	Delete(ctx context.Context, robotID string, generation int64) (bool, error)
	// Lookup 查询设备当前位置；未命中与过期分别返回 NotFound / Stale。
	Lookup(ctx context.Context, robotID string, now time.Time) (TunnelSessionRecord, error)
	// SweepExpired 按过期时间、设备 ID 升序批量删除 ExpiresAt <= before 的记录。
	SweepExpired(ctx context.Context, before time.Time, limit int) (int, error)
}
