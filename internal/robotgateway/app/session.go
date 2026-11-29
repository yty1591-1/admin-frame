package app

import (
	"context"
	"errors"
	"sort"
	"sync"
	"time"
)

var (
	ErrSessionUnavailable = errors.New("robotgateway: session unavailable")
	ErrKeysNotReady       = errors.New("robotgateway: tunnel keys not ready")
)

type SessionState struct {
	RobotID       string
	Connected     bool
	KeysReady     bool
	KeySetVersion string
	UpdatedAt     time.Time
}

type TunnelSessionRegistry struct {
	mu       sync.RWMutex
	sessions map[string]SessionState
	now      func() time.Time
}

func NewTunnelSessionRegistry() *TunnelSessionRegistry {
	return &TunnelSessionRegistry{sessions: make(map[string]SessionState), now: func() time.Time { return time.Now().UTC() }}
}
func (r *TunnelSessionRegistry) Connected(robotID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessions[robotID] = SessionState{RobotID: robotID, Connected: true, UpdatedAt: r.now().UTC()}
}
func (r *TunnelSessionRegistry) Disconnected(robotID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.sessions, robotID)
}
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
