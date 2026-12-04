package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

const (
	maxControlTelemetryTopics = 8
	controlTelemetryLeaseTTL  = 20 * time.Second
	controlTelemetryThrottle  = 500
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

// ControlSession returns the registration and tunnel session state. Offline
// devices remain a successful query so the UI can distinguish them from missing devices.
func (h *Handler) ControlSession(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	device, err := h.devices.Get(r.Context(), robotID)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}

	response := controlSessionResponse{
		RobotID:       device.RobotID,
		TenantID:      device.TenantID,
		DeviceStatus:  string(device.Status),
		Profile:       device.Profile,
		Availability:  "offline",
		GrantedScopes: []string{},
		ReadTopics:    []string{},
	}
	if device.Status != domain.DeviceActive {
		response.Availability = "disabled"
		apiresp.OK(w, response, traceID)
		return
	}
	if h.monitor == nil {
		apiresp.FromError(w, apperr.Unavailable("robot tunnel status unavailable"), traceID)
		return
	}
	session, err := h.monitor.Session(r.Context(), robotID)
	if err != nil {
		if !errors.Is(err, app.ErrSessionUnavailable) {
			apiresp.FromError(w, apperr.Unavailable("robot tunnel status unavailable"), traceID)
			return
		}
		apiresp.OK(w, response, traceID)
		return
	}
	response.Connected = session.Connected
	response.KeysReady = session.KeysReady
	response.KeySetVersion = session.KeySetVersion
	response.FirmwareVersion = session.FirmwareVersion
	response.FirmwareKnown = session.FirmwareKnown
	response.ROSProfile = session.ROSProfile
	response.ProfileKnown = session.ProfileKnown
	response.ROSDistro = session.ROSDistro
	response.CapabilityRevision = session.CapabilityRevision
	response.GrantedScopes = session.GrantedScopes
	if response.GrantedScopes == nil {
		response.GrantedScopes = []string{}
	}
	response.ReadTopics = session.ReadTopics
	if response.ReadTopics == nil {
		response.ReadTopics = []string{}
	}
	response.Routable = session.Routable
	if !session.UpdatedAt.IsZero() {
		updatedAt := session.UpdatedAt.UTC()
		response.UpdatedAt = &updatedAt
	}
	switch {
	case !session.Connected:
		response.Availability = "offline"
	case !session.Routable:
		response.Availability = "route_unavailable"
	case !session.KeysReady:
		response.Availability = "keys_not_ready"
	default:
		response.Availability = "ready"
	}
	apiresp.OK(w, response, traceID)
}

// ControlTelemetry refreshes the caller's bounded subscription leases and reads
// latest samples. Topic names must be present in the current device read manifest.
func (h *Handler) ControlTelemetry(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	topics, err := parseControlTopics(r.URL.Query().Get("topics"))
	if err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	device, err := h.devices.Get(r.Context(), robotID)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	if device.Status != domain.DeviceActive {
		apiresp.FromError(w, apperr.Conflict("robot device is disabled"), traceID)
		return
	}
	if h.monitor == nil || h.telemetry == nil {
		apiresp.FromError(w, apperr.Unavailable("robot telemetry unavailable"), traceID)
		return
	}
	session, err := h.monitor.Session(r.Context(), robotID)
	if err != nil {
		if errors.Is(err, app.ErrSessionUnavailable) {
			apiresp.FromError(w, apperr.Conflict("robot tunnel session unavailable"), traceID)
			return
		}
		apiresp.FromError(w, apperr.Unavailable("robot tunnel status unavailable"), traceID)
		return
	}
	if !session.Connected || !session.KeysReady || !session.Routable {
		apiresp.FromError(w, apperr.Conflict("robot tunnel session is not ready"), traceID)
		return
	}
	if !hasScope(session.GrantedScopes, "state.subscribe") {
		apiresp.FromError(w, apperr.Forbidden("robot session lacks state.subscribe"), traceID)
		return
	}
	readTopics := make(map[string]struct{}, len(session.ReadTopics))
	for _, topic := range session.ReadTopics {
		readTopics[topic] = struct{}{}
	}
	for _, topic := range topics {
		if _, ok := readTopics[topic]; !ok {
			apiresp.FromError(w, apperr.BadRequest("topic is not in the device read capability manifest"), traceID)
			return
		}
	}
	leaseID := strings.TrimSpace(r.URL.Query().Get("lease_id"))
	if !validLeaseID(leaseID) {
		apiresp.FromError(w, apperr.BadRequest("lease_id must be 32-64 alphanumeric or hyphen characters"), traceID)
		return
	}
	ownerID, ok := controlSubscriptionOwner(r, leaseID)
	if !ok {
		apiresp.FromError(w, apperr.Unauthorized("admin session identity required"), traceID)
		return
	}
	samples, err := h.telemetry.Telemetry(r.Context(), robotID, ownerID, topics)
	if err != nil {
		apiresp.FromError(w, controlTelemetryError(err), traceID)
		return
	}
	response := controlTelemetryResponse{RobotID: robotID, Samples: make([]controlTelemetrySample, 0, len(samples))}
	for _, sample := range samples {
		response.Samples = append(response.Samples, controlTelemetrySample{
			Topic: sample.Topic, Message: json.RawMessage(sample.Message),
			ReceivedAgeMs: sample.ReceivedAgeMs, ReceivedAt: sample.ReceivedAt,
		})
	}
	apiresp.OK(w, response, traceID)
}

// ReleaseControlTelemetry releases only the current admin session's leases.
func (h *Handler) ReleaseControlTelemetry(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	topics, err := parseControlTopics(r.URL.Query().Get("topics"))
	if err != nil {
		apiresp.FromError(w, apperr.BadRequest(err.Error()), traceID)
		return
	}
	if h.telemetry == nil {
		apiresp.FromError(w, apperr.Unavailable("robot telemetry unavailable"), traceID)
		return
	}
	leaseID := strings.TrimSpace(r.URL.Query().Get("lease_id"))
	if !validLeaseID(leaseID) {
		apiresp.FromError(w, apperr.BadRequest("lease_id must be 32-64 alphanumeric or hyphen characters"), traceID)
		return
	}
	ownerID, ok := controlSubscriptionOwner(r, leaseID)
	if !ok {
		apiresp.FromError(w, apperr.Unauthorized("admin session identity required"), traceID)
		return
	}
	if err := h.telemetry.ReleaseTelemetry(r.Context(), robotID, ownerID, topics); err != nil {
		apiresp.FromError(w, controlTelemetryError(err), traceID)
		return
	}
	apiresp.OK(w, map[string]any{"robot_id": robotID, "released": true}, traceID)
}

// ListControlActions returns the closed action directory filtered by session state.
func (h *Handler) ListControlActions(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	device, err := h.devices.Get(r.Context(), robotID)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]controlActionCatalogItem, 0, len(domain.ControlActions()))
	sessionReady := false
	var granted map[string]struct{}
	if device.Status == domain.DeviceActive && h.monitor != nil {
		if session, sessionErr := h.monitor.Session(r.Context(), robotID); sessionErr == nil &&
			session.Connected && session.KeysReady && session.Routable {
			sessionReady = true
			granted = make(map[string]struct{}, len(session.GrantedScopes))
			for _, scope := range session.GrantedScopes {
				granted[scope] = struct{}{}
			}
		}
	}
	for _, spec := range domain.ControlActions() {
		item := controlActionCatalogItem{
			Action:           spec.Action,
			DangerLevel:      controlActionDanger(spec.Action),
			MotionRestricted: spec.MotionRestricted,
			Kind:             string(spec.Kind),
			Scope:            string(spec.Scope),
			Available:        true,
		}
		switch {
		case device.Status != domain.DeviceActive:
			item.Available = false
			item.UnavailableReason = "device_disabled"
		case !sessionReady:
			item.Available = false
			item.UnavailableReason = "session_unavailable"
		case granted != nil:
			if _, ok := granted[string(spec.Scope)]; !ok {
				item.Available = false
				item.UnavailableReason = "scope_denied"
			}
		}
		items = append(items, item)
	}
	apiresp.OK(w, map[string]any{"robot_id": robotID, "items": items}, traceID)
}

// ControlAction executes one of the fixed, reviewed admin operations. It never
// accepts a caller-provided ROS service name; resource mapping is server-side only.
func (h *Handler) ControlAction(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !validControlIdempotencyKey(key) {
		apiresp.FromError(w, apperr.BadRequest("a valid Idempotency-Key is required"), traceID)
		return
	}
	var body controlActionRequest
	if err := decodeJSON(w, r, &body); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	action := strings.TrimSpace(body.Action)
	spec, supported := domain.ControlActionOf(action)
	if !supported {
		apiresp.FromError(w, apperr.BadRequest("unsupported robot control action"), traceID)
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if len([]rune(reason)) < minControlActionReasonLen || len([]rune(reason)) > maxControlActionReasonLen {
		apiresp.FromError(w, apperr.BadRequest("reason must be between 3 and 255 characters"), traceID)
		return
	}
	principal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		apiresp.FromError(w, apperr.Unauthorized("authentication required"), traceID)
		return
	}
	device, err := h.devices.Get(r.Context(), robotID)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	if device.Status != domain.DeviceActive {
		if auditErr := h.emitControlAction(r, principal, robotID, action, reason, audit.OutcomeDenied, "denied"); auditErr != nil {
			apiresp.FromError(w, apperr.Unavailable("control denial could not be audited"), traceID)
			return
		}
		apiresp.FromError(w, apperr.Conflict("robot device is disabled"), traceID)
		return
	}
	if h.monitor == nil {
		if auditErr := h.emitControlAction(r, principal, robotID, action, reason, audit.OutcomeFailure, "unconfigured"); auditErr != nil {
			apiresp.FromError(w, apperr.Unavailable("control failure could not be audited"), traceID)
			return
		}
		apiresp.FromError(w, apperr.Unavailable("robot tunnel status unavailable"), traceID)
		return
	}
	session, sessionErr := h.monitor.Session(r.Context(), robotID)
	if sessionErr != nil || !session.Connected || !session.KeysReady || !session.Routable {
		if auditErr := h.emitControlAction(r, principal, robotID, action, reason, audit.OutcomeDenied, "session_unavailable"); auditErr != nil {
			apiresp.FromError(w, apperr.Unavailable("control denial could not be audited"), traceID)
			return
		}
		if sessionErr != nil && !errors.Is(sessionErr, app.ErrSessionUnavailable) {
			apiresp.FromError(w, apperr.Unavailable("robot tunnel status unavailable"), traceID)
		} else {
			apiresp.FromError(w, apperr.Conflict("robot tunnel session is not ready"), traceID)
		}
		return
	}
	if !hasScope(session.GrantedScopes, string(spec.Scope)) {
		if auditErr := h.emitControlAction(r, principal, robotID, action, reason, audit.OutcomeDenied, "scope_denied"); auditErr != nil {
			apiresp.FromError(w, apperr.Unavailable("control denial could not be audited"), traceID)
			return
		}
		apiresp.FromError(w, apperr.Forbidden("robot session lacks the required action scope"), traceID)
		return
	}
	if h.actions == nil {
		if auditErr := h.emitControlAction(r, principal, robotID, action, reason, audit.OutcomeFailure, "unconfigured"); auditErr != nil {
			apiresp.FromError(w, apperr.Unavailable("control failure could not be audited"), traceID)
			return
		}
		apiresp.FromError(w, apperr.Unavailable("robot control actions are not configured"), traceID)
		return
	}
	payload := controlActionPayload(spec, body.Params)
	var callErr error
	switch spec.Kind {
	case domain.ControlActionKindPublish:
		callErr = h.actions.Publish(r.Context(), robotID, spec.Resource, payload, key)
	default:
		callErr = h.actions.CallService(r.Context(), robotID, spec.Resource, payload, key)
	}
	outcome := audit.OutcomeSuccess
	result := "success"
	if callErr != nil {
		outcome = audit.OutcomeFailure
		result = "failure"
		if errors.Is(callErr, app.ErrActionOutcomeUnknown) {
			result = "unknown"
		} else {
			var appErr *apperr.AppError
			if errors.As(callErr, &appErr) && appErr.Code == apperr.CodeForbidden {
				outcome = audit.OutcomeDenied
				result = "denied"
			}
		}
	}
	if err := h.emitControlAction(r, principal, robotID, action, reason, outcome, result); err != nil {
		apiresp.FromError(w, apperr.Unavailable("control action result could not be audited"), traceID)
		return
	}
	if callErr != nil {
		apiresp.FromError(w, controlActionError(callErr), traceID)
		return
	}
	apiresp.OK(w, controlActionResponse{
		RobotID: robotID, Action: action, Accepted: true, ExecutedAt: h.now().UTC(),
	}, traceID)
}

func controlActionPayload(spec domain.ControlActionSpec, params json.RawMessage) []byte {
	if len(params) > 0 && string(params) != "null" {
		return params
	}
	switch spec.Action {
	case "motion.zero":
		return []byte(`{"linear":{"x":0,"y":0,"z":0},"angular":{"x":0,"y":0,"z":0}}`)
	case "navigation.move_command_stop":
		return []byte(`{"data":"STOP"}`)
	default:
		return []byte(`{}`)
	}
}

func controlActionDanger(action string) string {
	switch {
	case strings.HasPrefix(action, "safety."), action == "motion.stop", strings.HasPrefix(action, "nav.charge_power_"):
		return "high"
	case strings.HasPrefix(action, "motion."), strings.HasPrefix(action, "navigation."), strings.HasPrefix(action, "body."):
		return "medium"
	default:
		return "low"
	}
}

func (h *Handler) emitControlAction(r *http.Request, principal auth.Principal, robotID, action, reason string, outcome audit.Outcome, result string) error {
	eventID, err := h.ids.NextString()
	if err != nil {
		return err
	}
	return h.audit.Emit(r.Context(), audit.Event{
		EventID: eventID, Action: audit.ActionRobotControlAction,
		ActorID: principal.SubjectID, ActorType: "user", Channel: string(principal.Channel),
		MerchantID: principal.MerchantID, ResourceType: "robot", ResourceID: robotID,
		Outcome: outcome, OccurredAt: h.now().UTC(), TraceID: apiresp.TraceIDFromContext(r.Context()),
		Service: h.service, Reason: reason, Attrs: map[string]string{"action": action, "result": result},
	})
}

func controlActionError(err error) error {
	var appErr *apperr.AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return apperr.Unavailable("robot control action failed")
}

func validControlIdempotencyKey(key string) bool {
	if len(key) < 16 || len(key) > 128 {
		return false
	}
	for _, ch := range key {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') &&
			(ch < '0' || ch > '9') && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

func controlTelemetryError(err error) error {
	var appErr *apperr.AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return apperr.Unavailable("robot telemetry request failed")
}

func parseControlTopics(raw string) ([]string, error) {
	seen := make(map[string]struct{})
	var topics []string
	for _, item := range strings.Split(raw, ",") {
		topic := strings.TrimSpace(item)
		if topic == "" {
			continue
		}
		if _, exists := seen[topic]; exists {
			continue
		}
		seen[topic] = struct{}{}
		topics = append(topics, topic)
	}
	if len(topics) == 0 || len(topics) > maxControlTelemetryTopics {
		return nil, errors.New("topics must contain between 1 and 8 values")
	}
	sort.Strings(topics)
	return topics, nil
}

func hasScope(scopes []string, target string) bool {
	for _, scope := range scopes {
		if scope == target {
			return true
		}
	}
	return false
}

func controlSubscriptionOwner(r *http.Request, leaseID string) (string, bool) {
	principal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		return "", false
	}
	sessionID := principal.SessionID
	if sessionID == "" {
		sessionID = principal.TokenID
	}
	if sessionID == "" {
		sessionID = principal.SubjectID
	}
	material := string(principal.Channel) + "\x00" + principal.SubjectID + "\x00" + sessionID + "\x00" + leaseID
	sum := sha256.Sum256([]byte(material))
	return hex.EncodeToString(sum[:]), true
}

func validLeaseID(value string) bool {
	if len(value) < 32 || len(value) > 64 {
		return false
	}
	for _, ch := range value {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') &&
			(ch < '0' || ch > '9') && ch != '-' {
			return false
		}
	}
	return true
}
