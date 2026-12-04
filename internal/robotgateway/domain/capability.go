// Package domain 定义机器人网关的能力目录、资源映射与鉴权规则。
package domain

import (
	"errors"
	"sort"
	"strings"
)

var (
	// ErrUnknownScope 表示请求中包含未注册的能力标识。
	ErrUnknownScope = errors.New("robotgateway: unknown scope")
	// ErrEmptyScope 表示未提供任何有效能力标识。
	ErrEmptyScope = errors.New("robotgateway: empty scope set")
)

// Scope 表示授予客户端针对单台机器人的一项能力。
type Scope string

// 网关令牌能力标识，与能力目录文档一致。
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
	ScopeBodyGeneralMode Scope = "body.general_mode"
	ScopeBodyStairEnter  Scope = "body.stair_enter"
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
	ScopeBodyGeneralMode: {}, ScopeBodyStairEnter: {},
	ScopeNavMission: {}, ScopeNavCharge: {}, ScopeVoiceControl: {}, ScopeHMIAlarm: {},
}

// scopeOrder 固定 scope 的声明顺序，供 AllScopes 返回确定性结果。
var scopeOrder = []Scope{
	ScopeStateRead, ScopeStateSubscribe, ScopeMotionAcquire, ScopeMotionCommand,
	ScopeMotionSpeed, ScopeControlMode, ScopeNetworkCellular, ScopeNetworkWiFi,
	ScopeAuthRevoke, ScopeBodyConnect, ScopeBodyStand, ScopeBodyLie, ScopeBodySkill,
	ScopeBodyGeneralMode, ScopeBodyStairEnter,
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

// FilterKnownScopes 保留 values 中已登记的能力位，未知值单独返回。
//
// 与 ParseScopes 的区别：后者用于外部令牌入参，未知值必须整组拒绝
// （fail-closed）；这里用于设备上报的能力清单，契约 §5.4 要求
// 「未知 scope 忽略该条并记日志，其余生效」，因此不能整组拒绝。
// 返回的已知能力位按目录声明顺序排列，未知值按首次出现顺序排列。
func FilterKnownScopes(values []string) (known []Scope, unknown []string) {
	present := make(map[Scope]struct{}, len(values))
	seenUnknown := make(map[string]struct{}, len(values))
	for _, value := range values {
		scope := Scope(strings.TrimSpace(value))
		if scope == "" {
			continue
		}
		if _, ok := scopeCatalog[scope]; ok {
			present[scope] = struct{}{}
			continue
		}
		if _, ok := seenUnknown[string(scope)]; ok {
			continue
		}
		seenUnknown[string(scope)] = struct{}{}
		unknown = append(unknown, string(scope))
	}
	known = make([]Scope, 0, len(present))
	for _, scope := range scopeOrder {
		if _, ok := present[scope]; ok {
			known = append(known, scope)
		}
	}
	return known, unknown
}

// EntryPoint 表示客户端请求网关时的接入路径类型。
type EntryPoint string

// 客户端接入入口：局域网直连或经设备隧道。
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
	"/cmd_vel/set_manual_mode":     {Scope: ScopeMotionCommand},
	"/stop":                        {Scope: ScopeMotionCommand},
	"/emergency_stop":              {Scope: ScopeMotionCommand},
	"/set_emergency_stop":          {Scope: ScopeMotionCommand},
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
	"/cyvet/confirm_safe_release":  {Scope: ScopeBodyConnect, TunnelOnly: true},
	"/stand_up":                    {Scope: ScopeBodyStand},
	"/lie_down":                    {Scope: ScopeBodyLie},
	"/general_mode":                {Scope: ScopeBodyGeneralMode},
	"/stair_enter":                 {Scope: ScopeBodyStairEnter},
	"/jump":                        {Scope: ScopeBodySkill, TunnelOnly: true},
	"/front_jump":                  {Scope: ScopeBodySkill, TunnelOnly: true},
	"/backflip":                    {Scope: ScopeBodySkill, TunnelOnly: true},
	"/crawl_enter":                 {Scope: ScopeBodySkill, TunnelOnly: true},
	"/crawl_exit":                  {Scope: ScopeBodySkill, TunnelOnly: true},
	"/look_up":                     {Scope: ScopeBodySkill, TunnelOnly: true},
	"/shake_hand":                  {Scope: ScopeBodySkill, TunnelOnly: true},
	"/push_up":                     {Scope: ScopeBodySkill, TunnelOnly: true},
	"/navigation/mission/pause":    {Scope: ScopeNavMission},
	"/navigation/mission/resume":   {Scope: ScopeNavMission},
	"/navigation/mission/cancel":   {Scope: ScopeNavMission},
	"/navigation/mission/announce_stop_sources": {Scope: ScopeNavMission},
	"/navigation/mission/request":               {Scope: ScopeNavMission},
	"/cur_goal":                                 {Scope: ScopeNavMission},
	"/navigation/move/web":                      {Scope: ScopeNavMission},
	"/nav/move_command":                         {Scope: ScopeNavMission},
	"/speed":                                    {Scope: ScopeNavMission},
	"/global_path":                              {Scope: ScopeNavMission},
	"/initialpose":                              {Scope: ScopeNavMission},
	"/navigation/charge/start":                  {Scope: ScopeNavCharge},
	"/navigation/charge/cancel":                 {Scope: ScopeNavCharge},
	"/navigation/charge/exit":                   {Scope: ScopeNavCharge},
	"/navigation/charge/power_on":               {Scope: ScopeNavCharge},
	"/navigation/charge/power_off":              {Scope: ScopeNavCharge},
	"/alarm_docking/set_button_enabled":         {Scope: ScopeHMIAlarm},
	"/voice/wake":                               {Scope: ScopeVoiceControl},
	"/voice/end_session":                        {Scope: ScopeVoiceControl},
	"/voice/tts_text":                           {Scope: ScopeVoiceControl},
	"/voice/reload":                             {Scope: ScopeVoiceControl},
}

// ResourceBindingOf 返回资源名对应的能力位与入口限制。
//
// 供平台侧在发帧前做「资源 → 能力位」推导（契约 §7.1 判定链第 ② 步）；
// 名字未登记时返回 false，调用方必须按 deny_scope 处理而不是猜能力位。
func ResourceBindingOf(resource string) (ResourceBinding, bool) {
	binding, ok := resourceCatalog[resource]
	return binding, ok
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
