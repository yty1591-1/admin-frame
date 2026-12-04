package domain

// ControlActionKind distinguishes service calls from topic publishes.
type ControlActionKind string

const (
	// ControlActionKindService 表示经 tunnel CallService 下发。
	ControlActionKindService ControlActionKind = "service"
	// ControlActionKindPublish 表示经 tunnel Publish 下发。
	ControlActionKindPublish ControlActionKind = "publish"
)

// ControlActionSpec maps a closed admin action to a tunnel resource.
type ControlActionSpec struct {
	Action   string
	Resource string
	Scope    Scope
	Kind     ControlActionKind
	// MotionRestricted marks actions that require robot:control:motion on A 端.
	MotionRestricted bool
}

// controlActionCatalog is the closed A-end action directory.
// Every Resource must exist in resourceCatalog (enforced by tests).
var controlActionCatalog = []ControlActionSpec{
	{Action: "motion.stop", Resource: "/stop", Scope: ScopeMotionCommand, Kind: ControlActionKindService},
	{Action: "motion.zero", Resource: "/cmd_vel/zero", Scope: ScopeMotionCommand, Kind: ControlActionKindPublish},
	{Action: "motion.cmd_vel_limited", Resource: "/cmd_vel_limited", Scope: ScopeMotionCommand, Kind: ControlActionKindPublish, MotionRestricted: true},
	{Action: "motion.set_manual_mode", Resource: "/cmd_vel/set_manual_mode", Scope: ScopeMotionCommand, Kind: ControlActionKindService, MotionRestricted: true},
	{Action: "motion.speed_low", Resource: "/zsibot/speed/low", Scope: ScopeMotionSpeed, Kind: ControlActionKindService},
	{Action: "motion.speed_medium", Resource: "/zsibot/speed/medium", Scope: ScopeMotionSpeed, Kind: ControlActionKindService},
	{Action: "motion.speed_high", Resource: "/zsibot/speed/high", Scope: ScopeMotionSpeed, Kind: ControlActionKindService},
	{Action: "motion.lease_acquire", Resource: "/control/lease/acquire", Scope: ScopeMotionAcquire, Kind: ControlActionKindService, MotionRestricted: true},
	{Action: "motion.lease_release", Resource: "/control/lease/release", Scope: ScopeMotionAcquire, Kind: ControlActionKindService, MotionRestricted: true},
	{Action: "navigation.pause", Resource: "/navigation/mission/pause", Scope: ScopeNavMission, Kind: ControlActionKindService},
	{Action: "navigation.resume", Resource: "/navigation/mission/resume", Scope: ScopeNavMission, Kind: ControlActionKindService},
	{Action: "navigation.cancel", Resource: "/navigation/mission/cancel", Scope: ScopeNavMission, Kind: ControlActionKindService},
	{Action: "navigation.announce_stop_sources", Resource: "/navigation/mission/announce_stop_sources", Scope: ScopeNavMission, Kind: ControlActionKindService},
	{Action: "navigation.mission_submit", Resource: "/navigation/mission/request", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "navigation.set_cur_goal", Resource: "/cur_goal", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "navigation.move_web", Resource: "/navigation/move/web", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "navigation.move_command_stop", Resource: "/nav/move_command", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "navigation.set_speed", Resource: "/speed", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "navigation.publish_global_path", Resource: "/global_path", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "localization.set_initialpose", Resource: "/initialpose", Scope: ScopeNavMission, Kind: ControlActionKindPublish},
	{Action: "nav.charge_start", Resource: "/navigation/charge/start", Scope: ScopeNavCharge, Kind: ControlActionKindService},
	{Action: "nav.charge_cancel", Resource: "/navigation/charge/cancel", Scope: ScopeNavCharge, Kind: ControlActionKindService},
	{Action: "nav.charge_exit", Resource: "/navigation/charge/exit", Scope: ScopeNavCharge, Kind: ControlActionKindService},
	{Action: "nav.charge_power_on", Resource: "/navigation/charge/power_on", Scope: ScopeNavCharge, Kind: ControlActionKindService},
	{Action: "nav.charge_power_off", Resource: "/navigation/charge/power_off", Scope: ScopeNavCharge, Kind: ControlActionKindService},
	{Action: "body.stand", Resource: "/stand_up", Scope: ScopeBodyStand, Kind: ControlActionKindService},
	{Action: "body.lie", Resource: "/lie_down", Scope: ScopeBodyLie, Kind: ControlActionKindService},
	{Action: "body.connect", Resource: "/connect", Scope: ScopeBodyConnect, Kind: ControlActionKindService},
	{Action: "body.disconnect", Resource: "/disconnect", Scope: ScopeBodyConnect, Kind: ControlActionKindService},
	{Action: "body.confirm_safe_release", Resource: "/cyvet/confirm_safe_release", Scope: ScopeBodyConnect, Kind: ControlActionKindService},
	{Action: "body.general_mode", Resource: "/general_mode", Scope: ScopeBodyGeneralMode, Kind: ControlActionKindService},
	{Action: "body.stair_enter", Resource: "/stair_enter", Scope: ScopeBodyStairEnter, Kind: ControlActionKindService},
	{Action: "hmi.alarm_button_enable", Resource: "/alarm_docking/set_button_enabled", Scope: ScopeHMIAlarm, Kind: ControlActionKindService},
	{Action: "voice.speak", Resource: "/voice/tts_text", Scope: ScopeVoiceControl, Kind: ControlActionKindPublish},
	{Action: "voice.reload", Resource: "/voice/reload", Scope: ScopeVoiceControl, Kind: ControlActionKindService},
	{Action: "safety.emergency_stop", Resource: "/emergency_stop", Scope: ScopeMotionCommand, Kind: ControlActionKindService},
	{Action: "safety.set_emergency_stop", Resource: "/set_emergency_stop", Scope: ScopeMotionCommand, Kind: ControlActionKindService},
}

// ControlActions returns a copy of the closed A-end action directory.
func ControlActions() []ControlActionSpec {
	out := make([]ControlActionSpec, len(controlActionCatalog))
	copy(out, controlActionCatalog)
	return out
}

// ControlActionOf looks up one closed action by name.
func ControlActionOf(action string) (ControlActionSpec, bool) {
	for _, spec := range controlActionCatalog {
		if spec.Action == action {
			return spec, true
		}
	}
	return ControlActionSpec{}, false
}
