package app

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

const (
	// DefaultAffinityTTL 是注册表记录的有效期。
	//
	// 取 4 个默认心跳周期（契约 §9.1 的 15s）：少于 2 个周期会在网络抖动时
	// 误判离线，大于 4 个周期会让「设备已迁移、旧记录还在」的可疑窗口过长。
	DefaultAffinityTTL = 60 * time.Second
	// DefaultAffinityRenewEvery 是续期写库的最小间隔。
	//
	// 心跳 15s 一次，若每条都写，写放大是必要值的 4 倍且无收益（TTL 仍有
	// 2 个周期余量）。失败不更新该时间戳，因此下一个心跳会重试。
	DefaultAffinityRenewEvery = 30 * time.Second
)

// ErrAffinityUnavailable 表示本副本未装配会话亲和，无法回答集群位置。
//
// 与 ErrSessionRecordNotFound 分开：前者是部署形态问题（该返 50300），
// 后者是设备确实不在（40900）。
var ErrAffinityUnavailable = errors.New("robotgateway: session affinity not configured")

// Routing 是设备当前所在的副本位置。
type Routing struct {
	// RobotID 是设备 SN。
	RobotID string
	// PodName 是持有该设备连接的 pod 名。
	PodName string
	// PodIP 是 DNS 解析失败时的直连兜底，可能为空。
	PodIP string
	// Generation 是连接令牌，仅用于排障比对。
	Generation int64
	// ExpiresAt 是记录过期时刻。
	ExpiresAt time.Time
}

// SessionAffinity 维护「设备连在哪个副本」的注册表读写。
//
// 只做位置登记，不存会话内容：密钥就绪、能力位、订阅与遥测仍只在进程内存，
// 库旁路会话状态会让内存与库分叉，而设备只认内存状态（ADR-0021 决策 8）。
type SessionAffinity struct {
	repo    domain.TunnelSessionRepository
	podName string
	podIP   string
	ttl     time.Duration
	renew   time.Duration
	now     func() time.Time
	random  io.Reader

	mu    sync.Mutex
	conns map[string]affinityConn
}

type affinityConn struct {
	generation int64
	lastRenew  time.Time
	pending    bool
}

// NewSessionAffinity 构造亲和服务。
//
// podName 为空直接报错：affinity 开启时不带 pod 身份只会写出一批不可路由的
// 记录，比启动失败更难排查。
func NewSessionAffinity(repo domain.TunnelSessionRepository, podName, podIP string) (*SessionAffinity, error) {
	if repo == nil {
		return nil, errors.New("robotgateway: session affinity requires repository")
	}
	if strings.TrimSpace(podName) == "" {
		return nil, errors.New("robotgateway: session affinity requires pod name")
	}
	return &SessionAffinity{
		repo:    repo,
		podName: strings.TrimSpace(podName),
		podIP:   strings.TrimSpace(podIP),
		ttl:     DefaultAffinityTTL,
		renew:   DefaultAffinityRenewEvery,
		now:     func() time.Time { return time.Now().UTC() },
		random:  rand.Reader,
		conns:   make(map[string]affinityConn),
	}, nil
}

// PodName 返回本副本的 pod 名。
func (a *SessionAffinity) PodName() string {
	if a == nil {
		return ""
	}
	return a.podName
}

// Register 登记设备当前连接，返回本次连接的令牌。
//
// 写失败仍返回令牌：调用方据此记日志与计数，但必须继续完成登录——
// 隧道本身有独立价值（密钥下发、LAN 内 ROS、遥测），注册表只影响
// 「平台能否主动调过来」（ADR-0023 决策 6）。令牌写入内存后，后续
// 心跳续期会重试落库，可能自愈。
func (a *SessionAffinity) Register(ctx context.Context, robotID string) (int64, error) {
	if a == nil {
		return 0, errors.New("robotgateway: session affinity is not configured")
	}
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return 0, domain.ErrInvalidSessionRecord
	}
	generation, err := newGeneration(a.random)
	if err != nil {
		return 0, err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	record := domain.TunnelSessionRecord{
		RobotID:    robotID,
		PodName:    a.podName,
		PodIP:      a.podIP,
		Generation: generation,
		ExpiresAt:  now.Add(a.ttl),
		UpdatedAt:  now,
	}
	if err := record.Validate(); err != nil {
		return 0, err
	}
	conn := affinityConn{generation: generation, pending: true}
	err = a.repo.Upsert(ctx, record)
	if err == nil {
		conn.lastRenew = now
		conn.pending = false
	}
	a.conns[robotID] = conn
	return generation, err
}

// Renew 续期注册表记录；最小间隔内直接返回，不触碰仓储。
//
// 失败时不更新节流时间戳，下一个心跳会重试；在重试成功的这段窗口里，
// 记录可能过期，表现为 `affinity_unreachable` 而不是静默错路由。
func (a *SessionAffinity) Renew(ctx context.Context, robotID string) error {
	return a.renewGeneration(ctx, robotID, 0)
}

// RenewGeneration 仅续期指定连接，忽略同副本旧连接迟到的心跳。
func (a *SessionAffinity) RenewGeneration(ctx context.Context, robotID string, generation int64) error {
	if generation == 0 {
		return nil
	}
	return a.renewGeneration(ctx, robotID, generation)
}

func (a *SessionAffinity) renewGeneration(ctx context.Context, robotID string, generation int64) error {
	if a == nil {
		return nil
	}
	robotID = strings.TrimSpace(robotID)
	a.mu.Lock()
	defer a.mu.Unlock()
	conn, ok := a.conns[robotID]
	if !ok || (generation != 0 && conn.generation != generation) {
		return nil
	}
	now := a.now()
	if a.renew > 0 && !conn.lastRenew.IsZero() && now.Sub(conn.lastRenew) < a.renew {
		return nil
	}
	record := domain.TunnelSessionRecord{
		RobotID:    robotID,
		PodName:    a.podName,
		PodIP:      a.podIP,
		Generation: conn.generation,
		ExpiresAt:  now.Add(a.ttl),
		UpdatedAt:  now,
	}
	renewed, err := a.repo.Renew(ctx, record)
	if err != nil {
		return err
	}
	if !renewed && conn.pending {
		// 首次写入失败（含结果未知）可补缺，已有所有者时绝不抢占。
		renewed, err = a.repo.InsertIfAbsent(ctx, record)
		if err != nil {
			return err
		}
	}
	if renewed {
		conn.lastRenew = now
	}
	// 一次确定的所有权冲突后，后续心跳不能在新所有者离线时抢回登记。
	conn.pending = false
	a.conns[robotID] = conn
	return nil
}

// Unregister 删除设备登记。
//
// 删除条件带令牌：设备在别的副本重连后已写入新令牌，这里的删除应当无效，
// 返回的 deleted=false 属正常事件，不是错误。
func (a *SessionAffinity) Unregister(ctx context.Context, robotID string, generation int64) error {
	if a == nil {
		return nil
	}
	robotID = strings.TrimSpace(robotID)
	a.mu.Lock()
	defer a.mu.Unlock()
	if conn, ok := a.conns[robotID]; ok && conn.generation == generation {
		delete(a.conns, robotID)
	}
	_, err := a.repo.Delete(ctx, robotID, generation)
	return err
}

// Lookup 查询设备所在副本。
//
// 未命中返回 domain.ErrSessionRecordNotFound，过期返回
// domain.ErrSessionRecordStale（两者必须可区分，路由与指标都依赖它）。
func (a *SessionAffinity) Lookup(ctx context.Context, robotID string) (Routing, error) {
	if a == nil {
		return Routing{}, ErrAffinityUnavailable
	}
	record, err := a.repo.Lookup(ctx, strings.TrimSpace(robotID), a.now())
	routing := Routing{
		RobotID:    record.RobotID,
		PodName:    record.PodName,
		PodIP:      record.PodIP,
		Generation: record.Generation,
		ExpiresAt:  record.ExpiresAt,
	}
	return routing, err
}

// newGeneration 生成 63 位随机连接令牌。
//
// 不用自增序号：删除条件只需要相等比较，自增要在
// ON DUPLICATE KEY UPDATE 后回读，且各副本进程内自增会撞号。
func newGeneration(random io.Reader) (int64, error) {
	var buf [8]byte
	for {
		if _, err := io.ReadFull(random, buf[:]); err != nil {
			return 0, err
		}
		generation := int64(binary.BigEndian.Uint64(buf[:]) & (1<<63 - 1))
		if generation != 0 {
			return generation, nil
		}
	}
}
