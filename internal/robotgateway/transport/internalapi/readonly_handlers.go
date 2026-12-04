package internalapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// handleTelemetry 处理 GET /internal/v1/robots/{robot_id}/telemetry?topics=。
//
// 本副本无该设备会话时返回 40900 并带 replica_miss 标记，绝不返回空数组
// （ADR-0022 决策 3）。
func (r *router) handleTelemetry(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	topics := splitTopics(req.URL.Query().Get("topics"))
	samples, found := r.tunnel.Telemetry(robotID, topics)
	if !found {
		apiresp.FromError(w, apperr.Conflict("robot tunnel session not found on this replica (replica_miss)"), traceID)
		return
	}
	items := make([]telemetrySampleResponse, 0, len(samples))
	for _, sample := range samples {
		items = append(items, telemetrySampleResponse{
			Topic: sample.Topic, Msg: sample.Payload,
			ReceivedAt: sample.ReceivedAt, ReceivedAgeMs: sample.ReceivedAgeMs,
		})
	}
	apiresp.OK(w, telemetryResponse{RobotID: robotID, Count: len(items), Samples: items}, traceID)
}

type telemetrySampleResponse struct {
	Topic string          `json:"topic"`
	Msg   json.RawMessage `json:"msg"`
	// ReceivedAgeMs 是平台侧投递龄期，区别于设备侧样本龄期 age_ms。
	ReceivedAgeMs int64     `json:"received_age_ms"`
	ReceivedAt    time.Time `json:"received_at"`
}

type telemetryResponse struct {
	RobotID string                    `json:"robot_id"`
	Count   int                       `json:"count"`
	Samples []telemetrySampleResponse `json:"samples"`
}

func splitTopics(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		topic := strings.TrimSpace(part)
		if topic == "" {
			continue
		}
		if _, dup := seen[topic]; dup {
			continue
		}
		seen[topic] = struct{}{}
		out = append(out, topic)
	}
	return out
}

// handleRoute 处理 GET /internal/v1/robots/{robot_id}/route。
//
// 集群视图：任何副本都能回答「设备在哪个 pod」。未命中与过期都是 40900
// （设备确实不在），仓储故障是 50300——把数据库抖动报成「设备离线」会让
// 运维去查设备，方向错误（ADR-0023 §5）。
func (r *router) handleRoute(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	routing, err := r.route(req.Context(), robotID)
	switch {
	case err == nil:
		r.observeLookup("hit")
		apiresp.OK(w, routeResponse{
			RobotID:    routing.RobotID,
			Pod:        routing.PodName,
			PodIP:      routing.PodIP,
			Generation: routing.Generation,
			ExpiresAt:  routing.ExpiresAt,
		}, traceID)
	case errors.Is(err, domain.ErrSessionRecordStale):
		r.observeLookup("stale")
		apiresp.FromError(w, apperr.Conflict("robot tunnel session record stale (expired); device may be offline"), traceID)
	case errors.Is(err, domain.ErrSessionRecordNotFound):
		r.observeLookup("miss")
		apiresp.FromError(w, apperr.Conflict("robot tunnel session not found in registry"), traceID)
	default:
		r.observeLookup("error")
		r.logger.ErrorContext(req.Context(), "robot tunnel session registry lookup failed",
			"robot_id", robotID, "error", err, "trace_id", traceID)
		apiresp.FromError(w, apperr.Unavailable("robot tunnel session registry unavailable"), traceID)
	}
}

type routeResponse struct {
	RobotID string `json:"robot_id"`
	Pod     string `json:"pod"`
	PodIP   string `json:"pod_ip,omitempty"`
	// Generation 是连接令牌，仅用于排障比对，不是版本号。
	Generation int64     `json:"generation"`
	ExpiresAt  time.Time `json:"expires_at"`
}

// route 限制观测查询耗时，数据库抖动不能占满内部 HTTP 连接。
func (r *router) route(ctx context.Context, robotID string) (app.Routing, error) {
	lookupCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	return r.tunnel.Route(lookupCtx, robotID)
}

func (r *router) observeLookup(result string) {
	if r.metrics == nil {
		return
	}
	r.metrics.ObserveAffinityLookup(result)
}

// handleSession 处理 GET /internal/v1/robots/{robot_id}/session。
//
// 用于调用方前置快速失败与运维排障；不存在的设备按 40400 处理，不区分
// 「从未注册」与「已下线」，避免内部接口变成设备存在性探测面。
func (r *router) handleSession(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	state, found := r.tunnel.Session(robotID)
	if !found {
		apiresp.FromError(w, apperr.NotFound("robot tunnel session not found"), traceID)
		return
	}
	pod := r.tunnel.PodName()
	// routable 表示「注册表指向本副本且未过期」：在线但注册表写失败时它是
	// false，让「在线却调不到」可见，而不是等调用方遇到莫名的 40900。
	routable := false
	if pod != "" {
		if routing, routeErr := r.route(req.Context(), robotID); routeErr == nil && routing.PodName == pod {
			routable = true
		} else if routeErr != nil {
			r.logger.DebugContext(req.Context(), "robot tunnel session routable check failed",
				"robot_id", robotID, "error", routeErr)
		}
	}
	if state.GrantedScopes == nil {
		state.GrantedScopes = []string{}
	}
	if state.ReadTopics == nil {
		state.ReadTopics = []string{}
	}
	apiresp.OK(w, sessionResponse{
		RobotID:            state.RobotID,
		Connected:          state.Connected,
		KeysReady:          state.KeysReady,
		KeySetVersion:      state.KeySetVersion,
		FirmwareVersion:    state.FirmwareVersion,
		FirmwareKnown:      state.FirmwareKnown,
		ROSProfile:         state.ROSProfile,
		ProfileKnown:       state.ProfileKnown,
		ROSDistro:          state.ROSDistro,
		CapabilityRevision: state.CapabilityRevision,
		GrantedScopes:      state.GrantedScopes,
		ReadTopics:         state.ReadTopics,
		Pod:                pod,
		Routable:           routable,
		UpdatedAt:          state.UpdatedAt,
	}, traceID)
}

type sessionResponse struct {
	RobotID            string   `json:"robot_id"`
	Connected          bool     `json:"connected"`
	KeysReady          bool     `json:"keys_ready"`
	KeySetVersion      string   `json:"keyset_version,omitempty"`
	FirmwareVersion    string   `json:"firmware_version,omitempty"`
	FirmwareKnown      bool     `json:"firmware_known"`
	ROSProfile         string   `json:"ros_profile,omitempty"`
	ProfileKnown       bool     `json:"profile_known"`
	ROSDistro          string   `json:"ros_distro,omitempty"`
	CapabilityRevision string   `json:"capability_revision,omitempty"`
	GrantedScopes      []string `json:"granted_scopes"`
	ReadTopics         []string `json:"read_topics"`
	// Pod 是处理本请求的副本名；空表示未装配会话亲和。
	Pod string `json:"pod,omitempty"`
	// Routable 表示注册表指向本副本且记录未过期。
	Routable  bool      `json:"routable"`
	UpdatedAt time.Time `json:"updated_at"`
}

func robotIDFrom(req *http.Request, w http.ResponseWriter, traceID string) (robotID string, ok bool) {
	robotID = strings.TrimSpace(req.PathValue("robot_id"))
	if robotID == "" {
		apiresp.FromError(w, apperr.BadRequest("robot_id required"), traceID)
		return "", false
	}
	return robotID, true
}
