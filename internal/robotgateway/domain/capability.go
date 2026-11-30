package domain

import (
	"errors"
	"sort"
	"strings"
)

var (
	ErrUnknownScope = errors.New("robotgateway: unknown scope")
	ErrEmptyScope   = errors.New("robotgateway: empty scope set")
)

// Scope is a capability granted to a client for one robot.
type Scope string

const (
	ScopeStateRead       Scope = "state.read"
	ScopeStateSubscribe  Scope = "state.subscribe"
	ScopeMotionAcquire   Scope = "motion.acquire"
	ScopeMotionCommand   Scope = "motion.command"
	ScopeMotionSpeed     Scope = "motion.speed"
	ScopeControlMode     Scope = "control.mode"
	ScopeNetworkCellular Scope = "network.cellular"
	ScopeNetworkWiFi     Scope = "network.wifi"
	ScopeAuthRevoke      Scope = "auth.revoke"
	ScopeBodyConnect     Scope = "body.connect"
	ScopeBodyStand       Scope = "body.stand"
	ScopeBodyLie         Scope = "body.lie"
	ScopeBodySkill       Scope = "body.skill"
	ScopeNavMission      Scope = "nav.mission"
	ScopeNavCharge       Scope = "nav.charge"
	ScopeVoiceControl    Scope = "voice.control"
	ScopeHMIAlarm        Scope = "hmi.alarm"
)

var scopeCatalog = map[Scope]struct{}{
	ScopeStateRead: {}, ScopeStateSubscribe: {}, ScopeMotionAcquire: {},
	ScopeMotionCommand: {}, ScopeMotionSpeed: {}, ScopeControlMode: {},
	ScopeNetworkCellular: {}, ScopeNetworkWiFi: {}, ScopeAuthRevoke: {},
	ScopeBodyConnect: {}, ScopeBodyStand: {}, ScopeBodyLie: {}, ScopeBodySkill: {},
	ScopeNavMission: {}, ScopeNavCharge: {}, ScopeVoiceControl: {}, ScopeHMIAlarm: {},
}

// scopeOrder 固定 scope 的声明顺序，供 AllScopes 返回确定性结果。
var scopeOrder = []Scope{
	ScopeStateRead, ScopeStateSubscribe, ScopeMotionAcquire, ScopeMotionCommand,
	ScopeMotionSpeed, ScopeControlMode, ScopeNetworkCellular, ScopeNetworkWiFi,
	ScopeAuthRevoke, ScopeBodyConnect, ScopeBodyStand, ScopeBodyLie, ScopeBodySkill,
	ScopeNavMission, ScopeNavCharge, ScopeVoiceControl, ScopeHMIAlarm,
}

// AllScopes 返回全部已声明 scope 的副本（顺序与文档 §4 能力目录一致）。
//
// 它是 scope 目录的唯一真相：权限码映射、种子迁移与文档都由它派生。
// 新增 scope 必须同时出现在这里与 scopeCatalog，否则 ParseScopes 会拒绝。
func AllScopes() []Scope {
	out := make([]Scope, len(scopeOrder))
	copy(out, scopeOrder)
	return out
}

// ParseScopes validates an externally supplied scope set. Unknown values reject
// the entire set to match the gateway's fail-closed token policy.
func ParseScopes(values []string) ([]Scope, error) {
	if len(values) == 0 {
		return nil, ErrEmptyScope
	}
	seen := make(map[Scope]struct{}, len(values))
	out := make([]Scope, 0, len(values))
	for _, value := range values {
		scope := Scope(strings.TrimSpace(value))
		if _, ok := scopeCatalog[scope]; !ok {
			return nil, ErrUnknownScope
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	if len(out) == 0 {
		return nil, ErrEmptyScope
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

// IntersectScopes returns only capabilities present in both requested and
// server-authorized sets. Invalid values fail closed instead of being ignored.
func IntersectScopes(requested, authorized []string) ([]Scope, error) {
	requestedScopes, err := ParseScopes(requested)
	if err != nil {
		return nil, err
	}
	authorizedScopes, err := ParseScopes(authorized)
	if err != nil {
		return nil, err
	}
	allowed := make(map[Scope]struct{}, len(authorizedScopes))
	for _, scope := range authorizedScopes {
		allowed[scope] = struct{}{}
	}
	result := make([]Scope, 0, len(requestedScopes))
	for _, scope := range requestedScopes {
		if _, ok := allowed[scope]; ok {
			result = append(result, scope)
		}
	}
	if len(result) == 0 {
		return nil, ErrEmptyScope
	}
	return result, nil
}

type EntryPoint string

const (
	EntryPointLAN    EntryPoint = "lan"
	EntryPointTunnel EntryPoint = "tunnel"
)

// ResourceBinding maps an exact gateway resource to the required capability
// and whether it is restricted to the device tunnel.
type ResourceBinding struct {
	Scope      Scope
	TunnelOnly bool
}

var resourceCatalog = map[string]ResourceBinding{
	"/control/lease/acquire":       {Scope: ScopeMotionAcquire},
	"/control/lease/release":       {Scope: ScopeMotionAcquire},
	"/cmd_vel_limited":             {Scope: ScopeMotionCommand},
	"/cmd_vel/zero":                {Scope: ScopeMotionCommand},
	"/stop":                        {Scope: ScopeMotionCommand},
	"/zsibot/speed/low":            {Scope: ScopeMotionSpeed},
	"/zsibot/speed/medium":         {Scope: ScopeMotionSpeed},
	"/zsibot/speed/high":           {Scope: ScopeMotionSpeed},
	"/control/mode":                {Scope: ScopeControlMode, TunnelOnly: true},
	"/network/cellular_policy/set": {Scope: ScopeNetworkCellular, TunnelOnly: true},
	"/network/wifi/configure":      {Scope: ScopeNetworkWiFi, TunnelOnly: true},
	"/auth/revoke":                 {Scope: ScopeAuthRevoke, TunnelOnly: true},
	"/connect":                     {Scope: ScopeBodyConnect, TunnelOnly: true},
	"/disconnect":                  {Scope: ScopeBodyConnect, TunnelOnly: true},
	"/zsibot/set_control_channel":  {Scope: ScopeBodyConnect, TunnelOnly: true},
	"/stand_up":                    {Scope: ScopeBodyStand},
	"/lie_down":                    {Scope: ScopeBodyLie},
	"/jump":                        {Scope: ScopeBodySkill, TunnelOnly: true},
	"/front_jump":                  {Scope: ScopeBodySkill, TunnelOnly: true},
	"/backflip":                    {Scope: ScopeBodySkill, TunnelOnly: true},
	"/crawl_enter":                 {Scope: ScopeBodySkill, TunnelOnly: true},
	"/crawl_exit":                  {Scope: ScopeBodySkill, TunnelOnly: true},
	"/look_up":                     {Scope: ScopeBodySkill, TunnelOnly: true},
	"/shake_hand":                  {Scope: ScopeBodySkill, TunnelOnly: true},
	"/push_up":                     {Scope: ScopeBodySkill, TunnelOnly: true},
	"/voice/wake":                  {Scope: ScopeVoiceControl},
	"/voice/end_session":           {Scope: ScopeVoiceControl},
}

// AuthorizeResource checks exact resource mapping, entry restriction, and token
// scopes. Profile allowlists and arbitration state must be checked separately.
func AuthorizeResource(resource string, entry EntryPoint, scopes []Scope) error {
	for _, scope := range scopes {
		if _, known := scopeCatalog[scope]; !known {
			return ErrUnknownScope
		}
	}
	binding, ok := resourceCatalog[resource]
	if !ok {
		return ErrResourceNotFound
	}
	if binding.TunnelOnly && entry != EntryPointTunnel {
		return ErrEntryPointDenied
	}
	for _, scope := range scopes {
		if scope == binding.Scope {
			return nil
		}
	}
	return ErrScopeDenied
}
