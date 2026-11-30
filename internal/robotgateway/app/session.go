package app

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	// ErrSessionUnavailable 表示隧道未连接或会话已失效。
	ErrSessionUnavailable = errors.New("robotgateway: session unavailable")
	// ErrKeysNotReady 表示隧道在线但密钥尚未激活。
	ErrKeysNotReady = errors.New("robotgateway: tunnel keys not ready")
)

// SessionState 描述单台机器人在线隧道与密钥就绪状态。
type SessionState struct {
	RobotID       string
	Connected     bool
	KeysReady     bool
	KeySetVersion string
	UpdatedAt     time.Time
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
	return state, ok
}

// List 返回全部在线会话，按 robot_id 升序。
func (r *TunnelSessionRegistry) List() []SessionState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]SessionState, 0, len(r.sessions))
	for _, state := range r.sessions {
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
