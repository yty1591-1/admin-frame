package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

const (
	controlStreamTopic       = "/cmd_vel_limited"
	controlStreamMinInterval = time.Second / 20 // ≤20Hz
	controlStreamIdleTimeout = time.Second
	controlStreamMaxMsgBytes = 4 << 10
)

var controlStreamZeroTwist = json.RawMessage(`{"linear":{"x":0,"y":0,"z":0},"angular":{"x":0,"y":0,"z":0}}`)

type controlStreamTwist struct {
	Linear     *controlStreamVec3 `json:"linear"`
	Angular    *controlStreamVec3 `json:"angular"`
	Generation *int64             `json:"generation,omitempty"`
}

type controlStreamVec3 struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	Z float64 `json:"z"`
}

type controlStreamServerMsg struct {
	OK    bool   `json:"ok,omitempty"`
	Error string `json:"error,omitempty"`
}

// ControlStream upgrades to WebSocket and forwards ≤20Hz Twist frames to /cmd_vel_limited.
//
// Disconnect, idle timeout, or handler exit always publishes a zero twist (fail-safe stop).
func (h *Handler) ControlStream(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return
	}
	principal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		apiresp.FromError(w, apperr.Unauthorized("authentication required"), traceID)
		return
	}
	if err := h.ensureMotionStreamReady(r.Context(), robotID); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}

	// Default AcceptOptions authorize the request host (same-origin / reverse-proxy).
	// Bearer auth already ran in middleware; do not open arbitrary browser origins.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.Close(websocket.StatusNormalClosure, "") }()

	stopped := false
	stop := func() {
		if stopped || h.actions == nil {
			return
		}
		stopped = true
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		_ = h.actions.Publish(ctx, robotID, controlStreamTopic, controlStreamZeroTwist, "")
	}
	defer stop()

	_ = wsjson.Write(r.Context(), conn, controlStreamServerMsg{OK: true})

	var lastPublish time.Time
	for {
		readCtx, cancel := context.WithTimeout(r.Context(), controlStreamIdleTimeout)
		var twist controlStreamTwist
		readErr := wsjson.Read(readCtx, conn, &twist)
		cancel()
		if readErr != nil {
			if errors.Is(readErr, context.DeadlineExceeded) {
				// Idle: zero velocity but keep the socket for the next command.
				stop()
				stopped = false // allow a later disconnect zero as well
				continue
			}
			return
		}
		if twist.Linear == nil || twist.Angular == nil {
			_ = wsjson.Write(r.Context(), conn, controlStreamServerMsg{Error: "linear and angular required"})
			continue
		}
		now := h.now().UTC()
		if !lastPublish.IsZero() && now.Sub(lastPublish) < controlStreamMinInterval {
			// Drop over-rate frames; client should throttle to ≤20Hz.
			continue
		}
		payload, marshalErr := json.Marshal(twist)
		if marshalErr != nil || len(payload) > controlStreamMaxMsgBytes {
			_ = wsjson.Write(r.Context(), conn, controlStreamServerMsg{Error: "invalid twist payload"})
			continue
		}
		if pubErr := h.actions.Publish(r.Context(), robotID, controlStreamTopic, payload, ""); pubErr != nil {
			mapped := controlActionError(pubErr)
			_ = wsjson.Write(r.Context(), conn, controlStreamServerMsg{Error: mapped.Error()})
			var appErr *apperr.AppError
			if errors.As(mapped, &appErr) && (appErr.Code == apperr.CodeConflict || appErr.Code == apperr.CodeForbidden) {
				return
			}
			continue
		}
		lastPublish = now
		stopped = false
	}
}

func (h *Handler) ensureMotionStreamReady(ctx context.Context, robotID string) error {
	device, err := h.devices.Get(ctx, robotID)
	if err != nil {
		return mapError(err)
	}
	if device.Status != domain.DeviceActive {
		return apperr.Conflict("robot device is disabled")
	}
	if h.monitor == nil || h.actions == nil {
		return apperr.Unavailable("robot control stream is not configured")
	}
	session, sessionErr := h.monitor.Session(ctx, robotID)
	if sessionErr != nil || !session.Connected || !session.KeysReady || !session.Routable {
		if sessionErr != nil && !errors.Is(sessionErr, app.ErrSessionUnavailable) {
			return apperr.Unavailable("robot tunnel status unavailable")
		}
		return apperr.Conflict("robot tunnel session is not ready")
	}
	if !hasScope(session.GrantedScopes, string(domain.ScopeMotionCommand)) {
		return apperr.Forbidden("robot session lacks motion.command scope")
	}
	return nil
}
