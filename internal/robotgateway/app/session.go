package app

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var (
	// ErrSessionUnavailable 表示隧道未连接或会话已失效。
	ErrSessionUnavailable = errors.New("robotgateway: session unavailable")
	// ErrKeysNotReady 表示隧道在线但密钥尚未激活。
	ErrKeysNotReady = errors.New("robotgateway: tunnel keys not ready")
)

// SessionState 描述单台机器人在线隧道、密钥就绪与授权状态。
type SessionState struct {
	RobotID       string
	Connected     bool
	KeysReady     bool
	KeySetVersion string
	// FirmwareVersion / ROSProfile / ROSDistro 是登录帧上报的版本矩阵原文。
	FirmwareVersion string
	FirmwareKnown   bool
	ROSProfile      string
	ProfileKnown    bool
	ROSDistro       string
	// CapabilityRevision 是最近一次装载的清单摘要。
	CapabilityRevision string
	// GrantedScopes 是最近一次 ack 下发的能力位；为空表示零权限。
	GrantedScopes []string
	// ReadTopics 是清单中 dir=read 的话题名，订阅闸门的唯一白名单来源。
	ReadTopics []string
	// CapabilitiesNegotiated 表示本次会话已装载过授权。
	CapabilitiesNegotiated bool
	UpdatedAt              time.Time
}

// HelloInfo 是登录帧中与灰度相关的版本信息。
type HelloInfo struct {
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
}

// CapabilityState 是会话当前的授权快照。
type CapabilityState struct {
	// RobotID 是设备 SN。
	RobotID string
	// Revision 是授权对应的清单摘要。
	Revision string
	// Scopes 是已下发的能力位。
	Scopes []string
	// ReadTopics 是清单中 dir=read 的话题名。
	ReadTopics []string
	// Negotiated 表示本次会话已装载过授权；false 等价零权限。
	Negotiated bool
	// UpdatedAt 是最后一次装载时间。
	UpdatedAt time.Time
}

// TunnelSessionRegistry 在进程内跟踪隧道连接与密钥预置进度。
type TunnelSessionRegistry struct {
	mu       sync.RWMutex
	sessions map[string]SessionState
	now      func() time.Time
}

// NewTunnelSessionRegistry 构造隧道会话注册表。
func NewTunnelSessionRegistry() *TunnelSessionRegistry {
	return &TunnelSessionRegistry{sessions: make(map[string]SessionState), now: func() time.Time { return time.Now().UTC() }}
}

// Connected 登记设备隧道已建立连接。
func (r *TunnelSessionRegistry) Connected(robotID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[robotID] = SessionState{RobotID: robotID, Connected: true, UpdatedAt: r.now().UTC()}
}

// Disconnected 移除设备隧道会话登记。
func (r *TunnelSessionRegistry) Disconnected(robotID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, robotID)
}

// KeysProvisioned 标记在线会话已收到指定版本的密钥。
func (r *TunnelSessionRegistry) KeysProvisioned(robotID, version string) error {
	if version == "" {
		return ErrKeysNotReady
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected {
		return ErrSessionUnavailable
	}
	state.KeysReady = true
	state.KeySetVersion = version
	state.UpdatedAt = r.now().UTC()
	r.sessions[robotID] = state
	return nil
}

// KeysReset 标记在线会话的信任密钥未就绪。
//
// 覆盖两种场景：平台下发 auth.revoke_keys 后的「已失效」，以及重新下发
// auth.keys 后的「待回执」。与 Disconnected 的区别是连接仍在，
// 业务入口按 ErrKeysNotReady 拒绝，等回执到达后再置就绪。
func (r *TunnelSessionRegistry) KeysReset(robotID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected {
		return ErrSessionUnavailable
	}
	state.KeysReady = false
	state.KeySetVersion = ""
	state.UpdatedAt = r.now().UTC()
	r.sessions[robotID] = state
	return nil
}

// HelloRecorded 记录登录上报的版本矩阵，不改变在线与密钥状态。
func (r *TunnelSessionRegistry) HelloRecorded(robotID string, info HelloInfo) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected {
		return ErrSessionUnavailable
	}
	state.FirmwareVersion = info.FirmwareVersion
	state.FirmwareKnown = info.FirmwareKnown
	state.ROSProfile = info.ROSProfile
	state.ProfileKnown = info.ProfileKnown
	state.ROSDistro = info.ROSDistro
	state.UpdatedAt = r.now().UTC()
	r.sessions[robotID] = state
	return nil
}

// CapabilitiesGranted 覆盖式记录本次授权结果。
//
// 覆盖语义与契约 §5.4 一致：每次 ack 都覆盖上一次，空集等价全部吊销。
func (r *TunnelSessionRegistry) CapabilitiesGranted(robotID, revision string, scopes, readTopics []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected {
		return ErrSessionUnavailable
	}
	granted := make([]string, len(scopes))
	copy(granted, scopes)
	topics := make([]string, len(readTopics))
	copy(topics, readTopics)
	state.CapabilityRevision = revision
	state.GrantedScopes = granted
	state.ReadTopics = topics
	state.CapabilitiesNegotiated = true
	state.UpdatedAt = r.now().UTC()
	r.sessions[robotID] = state
	return nil
}

// Capability 返回会话授权快照。
func (r *TunnelSessionRegistry) Capability(robotID string) (CapabilityState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected {
		return CapabilityState{}, ErrSessionUnavailable
	}
	scopes := make([]string, len(state.GrantedScopes))
	copy(scopes, state.GrantedScopes)
	topics := make([]string, len(state.ReadTopics))
	copy(topics, state.ReadTopics)
	return CapabilityState{
		RobotID:    state.RobotID,
		Revision:   state.CapabilityRevision,
		Scopes:     scopes,
		ReadTopics: topics,
		Negotiated: state.CapabilitiesNegotiated,
		UpdatedAt:  state.UpdatedAt,
	}, nil
}

// HasReadTopic 判断话题是否在该设备清单的只读集合内。
//
// 订阅闸门必须同时满足「持有 state.subscribe」与「话题在清单内」：
// 只查能力位会让平台订阅清单外的话题，设备回 not_found，排障成本更高。
func (r *TunnelSessionRegistry) HasReadTopic(robotID, topic string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected || !state.CapabilitiesNegotiated {
		return false
	}
	for _, name := range state.ReadTopics {
		if name == topic {
			return true
		}
	}
	return false
}

// HasScope 判断会话是否持有指定能力位。
//
// 未装载授权时恒为 false：这是「不 ack 就零权限」的唯一实现点，
// 数据面入口必须走这里，不能绕开去查清单候选集。
func (r *TunnelSessionRegistry) HasScope(robotID string, scope domain.Scope) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected || !state.CapabilitiesNegotiated {
		return false
	}
	for _, granted := range state.GrantedScopes {
		if granted == string(scope) {
			return true
		}
	}
	return false
}

// RequireProvisioned 要求会话在线且密钥版本与期望一致。
func (r *TunnelSessionRegistry) RequireProvisioned(ctx context.Context, robotID, version string) error {
	state, err := r.Ready(robotID)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if state.KeySetVersion != version {
		return ErrKeysNotReady
	}
	return nil
}

// Snapshot 返回该设备的会话状态副本（含未就绪的隧道）。
//
// 与 Ready 的区别：Ready 要求密钥已激活，用于「能否下发业务指令」；
// Snapshot 只回答「隧道是否在线」，供运维视图与健康检查使用。
func (r *TunnelSessionRegistry) Snapshot(robotID string) (SessionState, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	state, ok := r.sessions[robotID]
	if !ok {
		return SessionState{}, false
	}
	scopes := make([]string, len(state.GrantedScopes))
	copy(scopes, state.GrantedScopes)
	state.GrantedScopes = scopes
	topics := make([]string, len(state.ReadTopics))
	copy(topics, state.ReadTopics)
	state.ReadTopics = topics
	return state, true
}

// List 返回全部在线会话，按 robot_id 升序。
func (r *TunnelSessionRegistry) List() []SessionState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SessionState, 0, len(r.sessions))
	for _, state := range r.sessions {
		scopes := make([]string, len(state.GrantedScopes))
		copy(scopes, state.GrantedScopes)
		state.GrantedScopes = scopes
		topics := make([]string, len(state.ReadTopics))
		copy(topics, state.ReadTopics)
		state.ReadTopics = topics
		out = append(out, state)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].RobotID < out[j].RobotID })
	return out
}

// Ready 返回密钥已就绪的隧道会话状态。
func (r *TunnelSessionRegistry) Ready(robotID string) (SessionState, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	state, ok := r.sessions[robotID]
	if !ok || !state.Connected {
		return SessionState{}, ErrSessionUnavailable
	}
	if !state.KeysReady {
		return SessionState{}, ErrKeysNotReady
	}
	return state, nil
}
