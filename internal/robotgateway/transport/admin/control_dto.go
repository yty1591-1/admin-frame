package admin

import (
	"encoding/json"
	"time"
)

const (
	maxControlTelemetryTopics = 8
	minControlActionReasonLen = 3
	maxControlActionReasonLen = 255
)

const (
	// ControlActionMotionStop stops robot motion.
	ControlActionMotionStop = "motion.stop"
	// ControlActionNavigationPause pauses the active navigation mission.
	ControlActionNavigationPause = "navigation.pause"
	// ControlActionNavigationCancel cancels the active navigation mission.
	ControlActionNavigationCancel = "navigation.cancel"
)

type controlSessionResponse struct {
	RobotID            string     `json:"robot_id"`
	TenantID           string     `json:"tenant_id"`
	DeviceStatus       string     `json:"device_status"`
	Profile            string     `json:"profile"`
	Availability       string     `json:"availability"`
	Connected          bool       `json:"connected"`
	KeysReady          bool       `json:"keys_ready"`
	KeySetVersion      string     `json:"keyset_version,omitempty"`
	FirmwareVersion    string     `json:"firmware_version,omitempty"`
	FirmwareKnown      bool       `json:"firmware_known"`
	ROSProfile         string     `json:"ros_profile,omitempty"`
	ProfileKnown       bool       `json:"profile_known"`
	ROSDistro          string     `json:"ros_distro,omitempty"`
	CapabilityRevision string     `json:"capability_revision,omitempty"`
	GrantedScopes      []string   `json:"granted_scopes"`
	ReadTopics         []string   `json:"read_topics"`
	Routable           bool       `json:"routable"`
	UpdatedAt          *time.Time `json:"updated_at,omitempty"`
}

type controlTelemetrySample struct {
	Topic         string          `json:"topic"`
	Message       json.RawMessage `json:"msg"`
	ReceivedAgeMs int64           `json:"received_age_ms"`
	ReceivedAt    time.Time       `json:"received_at"`
}

type controlTelemetryResponse struct {
	RobotID string                   `json:"robot_id"`
	Samples []controlTelemetrySample `json:"samples"`
}

type controlActionRequest struct {
	Action string          `json:"action"`
	Reason string          `json:"reason"`
	Params json.RawMessage `json:"params,omitempty"`
}

type controlActionCatalogItem struct {
	Action            string `json:"action"`
	Available         bool   `json:"available"`
	UnavailableReason string `json:"unavailable_reason,omitempty"`
	DangerLevel       string `json:"danger_level"`
	MotionRestricted  bool   `json:"motion_restricted"`
	Kind              string `json:"kind"`
	Scope             string `json:"scope"`
}

type controlActionResponse struct {
	RobotID    string    `json:"robot_id"`
	Action     string    `json:"action"`
	Accepted   bool      `json:"accepted"`
	ExecutedAt time.Time `json:"executed_at"`
}
