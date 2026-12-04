package admin

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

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
