// Package internalapi 提供机器人隧道的集群内控制接口。
//
// 形态与鉴权按 ADR-0021：路径固定在 /internal/v1/robots/...，挂在隧道进程的
// HTTP 服务上；设备口 :9443 只跑隧道行帧，不承载 HTTP。调用方身份由
// X-Service-Identity 与允许清单共同判定，非本地环境未配置允许清单时一律拒绝
// （fail-closed），与 config-api 的内部接口口径一致。
//
// 本包只做协议与鉴权，不含业务裁决：会话、密钥、授权状态全部在隧道进程内存中，
// 管理面不得绕开本包直接改写（ADR-0021 决策 8）。
package internalapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// AllowlistEnv 是服务身份允许清单的环境变量名。
const AllowlistEnv = "ROBOT_TUNNEL_INTERNAL_ALLOWLIST"

// IdentityHeader 是调用方服务身份请求头（与 config-api 内部接口同名字段）。
const IdentityHeader = "X-Service-Identity"

// ReplicaHeader 回带处理本请求的副本 pod 名，命中与未命中都可追溯（ADR-0023 §5）。
const ReplicaHeader = "X-Robot-Tunnel-Replica"

const (
	// defaultIdempotencyTTL 是幂等窗口默认值（ADR-0021 决策 4）。
	defaultIdempotencyTTL = 5 * time.Minute
	// maxIdempotencyEntries 限制幂等缓存条目数，防止被大量唯一键撑爆内存。
	maxIdempotencyEntries = 1024
)

// Tunnel 是内部 API 需要的隧道能力；*tunnel.Server 直接满足该接口。
type Tunnel interface {
	// RevokeKeys 下发 auth.revoke_keys 并把会话置为密钥未就绪。
	RevokeKeys(ctx context.Context, robotID string) error
	// ProvisionKeys 重新下发 auth.keys。
	ProvisionKeys(ctx context.Context, robotID string) error
	// Session 返回设备会话快照。
	Session(robotID string) (app.SessionState, bool)
	// Subscribe 订阅只读话题并等待设备确认。
	Subscribe(ctx context.Context, robotID, topic string, throttleMs int) error
	// Unsubscribe 退订并等待设备确认。
	Unsubscribe(ctx context.Context, robotID, topic string) error
	// Publish 向设备写话题发布消息。
	Publish(ctx context.Context, robotID, topic string, msg json.RawMessage) error
	// CallService 调用设备白名单服务。
	CallService(ctx context.Context, robotID, service string, args json.RawMessage) error
	// Telemetry 返回本副本的遥测最新值；false 表示本副本无该设备会话。
	Telemetry(robotID string, topics []string) ([]app.TelemetrySample, bool)
	// Route 查询设备所在副本（集群视图）。
	//
	// 与 Session 的区别：Session 只答「本副本有没有」，供排障；Route 答
	// 「集群里在哪」，供两跳路由。混用会让单副本排障把「本机没有」读成
	// 「设备离线」。
	Route(ctx context.Context, robotID string) (app.Routing, error)
	// PodName 返回本副本 pod 名；未装配亲和时为空。
	PodName() string
}

// AffinityMetrics 记录注册表路由查询结果（ADR-0023 §8）。
type AffinityMetrics interface {
	// ObserveAffinityLookup 记录一次查询结果（hit/miss/stale/error）。
	ObserveAffinityLookup(result string)
}

// Options 构造内部 API 路由。
type Options struct {
	// Tunnel 必填；为空时 NewRouter 返回错误。
	Tunnel Tunnel
	// Env 是部署环境（local/dev/test 允许无允许清单放行）。
	Env string
	// Allowlist 是 ROBOT_TUNNEL_INTERNAL_ALLOWLIST 的原始值。
	Allowlist string
	// IdempotencyTTL 覆盖默认 5 分钟幂等窗口（0 表示用默认值）。
	IdempotencyTTL time.Duration
	// Logger 为空时使用 slog.Default()。
	Logger *slog.Logger
	// Metrics 可为空；为空时不上报查询分布。
	Metrics AffinityMetrics
}

// NewRouter 构造内部 API 处理器。
func NewRouter(opts Options) (http.Handler, error) {
	if opts.Tunnel == nil {
		return nil, errors.New("robotgateway internal api: tunnel backend required")
	}
	list, err := parseAllowlist(opts.Allowlist)
	if err != nil {
		return nil, err
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	ttl := opts.IdempotencyTTL
	if ttl <= 0 {
		ttl = defaultIdempotencyTTL
	}
	router := &router{
		tunnel:  opts.Tunnel,
		allow:   list,
		local:   isLocalEnv(opts.Env),
		logger:  logger,
		now:     func() time.Time { return time.Now().UTC() },
		idem:    newIdempotencyCache(ttl, maxIdempotencyEntries),
		metrics: opts.Metrics,
	}
	if !list.configured && !router.local {
		// 不在构造期报错：配置缺失不应让隧道进程起不来（设备入口仍要工作），
		// 但内部接口必须全拒，且启动日志要说清原因。
		logger.Error("robot tunnel internal api allowlist is empty; all internal calls will be rejected",
			"env", opts.Env, "env_var", AllowlistEnv)
	}

	mux := http.NewServeMux()
	mux.Handle("POST /internal/v1/robots/{robot_id}/keys:revoke", router.guard(http.HandlerFunc(router.handleRevoke)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/keys:provision", router.guard(http.HandlerFunc(router.handleProvision)))
	mux.Handle("GET /internal/v1/robots/{robot_id}/session", router.guard(http.HandlerFunc(router.handleSession)))
	mux.Handle("GET /internal/v1/robots/{robot_id}/route", router.guard(http.HandlerFunc(router.handleRoute)))
	// 话题名与服务名都以 "/" 开头，不能做路径参数（会被当成多段路径），
	// 因此订阅/发布用请求体、退订用查询参数，服务调用用 services:call + 请求体。
	mux.Handle("POST /internal/v1/robots/{robot_id}/subscriptions", router.guard(http.HandlerFunc(router.handleSubscribe)))
	mux.Handle("DELETE /internal/v1/robots/{robot_id}/subscriptions", router.guard(http.HandlerFunc(router.handleUnsubscribe)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/publish", router.guard(http.HandlerFunc(router.handlePublish)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/services:call", router.guard(http.HandlerFunc(router.handleCallService)))
	mux.Handle("GET /internal/v1/robots/{robot_id}/telemetry", router.guard(http.HandlerFunc(router.handleTelemetry)))
	return mux, nil
}

type router struct {
	tunnel  Tunnel
	allow   allowlist
	local   bool
	logger  *slog.Logger
	now     func() time.Time
	idem    *idempotencyCache
	metrics AffinityMetrics
}

// guard 校验服务身份后放行。
func (r *router) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		traceID := apiresp.TraceIDFromContext(req.Context())
		identity := normalizeIdentity(req.Header.Get(IdentityHeader))
		if identity == "" {
			apiresp.FromError(w, apperr.Unauthorized("service identity required"), traceID)
			return
		}
		if !r.allow.permits(identity, req.URL.Path, r.local) {
			r.logger.Warn("robot tunnel internal api denied",
				"identity", identity, "path", req.URL.Path, "trace_id", traceID)
			apiresp.FromError(w, apperr.Forbidden("service identity not allowed"), traceID)
			return
		}
		// 命中与未命中都带副本名：排障第一眼要看「请求被哪个副本处理」，
		// 否则两跳失败时分不清是路由错还是目标副本错。
		if pod := r.tunnel.PodName(); pod != "" {
			w.Header().Set(ReplicaHeader, pod)
		}
		next.ServeHTTP(w, req)
	})
}

// handleRevoke 处理 POST /internal/v1/robots/{robot_id}/keys:revoke。
func (r *router) handleRevoke(w http.ResponseWriter, req *http.Request) {
	r.handleKeyAction(w, req, "revoked", r.tunnel.RevokeKeys)
}

// handleProvision 处理 POST /internal/v1/robots/{robot_id}/keys:provision。
func (r *router) handleProvision(w http.ResponseWriter, req *http.Request) {
	r.handleKeyAction(w, req, "provisioning", r.tunnel.ProvisionKeys)
}

func (r *router) handleKeyAction(w http.ResponseWriter, req *http.Request, state string, action func(context.Context, string) error) {
	robotID, ok := robotIDFrom(req, w, apiresp.TraceIDFromContext(req.Context()))
	if !ok {
		return
	}
	r.runIdempotent(w, req, func() error { return action(req.Context(), robotID) }, func(traceID string) {
		r.respondAction(w, robotID, state, traceID)
	})
}

// runIdempotent 包裹写操作：同键窗口内回放、处理中拒重、失败释放键。
func (r *router) runIdempotent(w http.ResponseWriter, req *http.Request, action func() error, reply func(traceID string)) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	key := strings.TrimSpace(req.Header.Get("Idempotency-Key"))
	if key != "" {
		switch r.idem.tryStart(key) {
		case idemReplay:
			reply(traceID)
			return
		case idemBusy:
			// 40900 在此同时表达「会话不可用」与「同键请求处理中」，
			// 调用方处置一致：不要重试，稍后按 GET /session 核对。
			apiresp.FromError(w, apperr.Conflict("duplicate request in progress"), traceID)
			return
		}
	}
	if err := action(); err != nil {
		if key != "" {
			r.idem.abandon(key)
		}
		r.respondError(w, err, traceID)
		return
	}
	if key != "" {
		r.idem.commit(key)
	}
	reply(traceID)
}

const maxInternalBodyBytes = 64 << 10

type subscribeRequest struct {
	Topic      string `json:"topic"`
	ThrottleMs int    `json:"throttle_ms"`
}

type publishRequest struct {
	Topic string          `json:"topic"`
	Msg   json.RawMessage `json:"msg"`
}

type callServiceRequest struct {
	Service string          `json:"service"`
	Args    json.RawMessage `json:"args"`
}

// handleSubscribe 处理 POST /internal/v1/robots/{robot_id}/subscriptions。
func (r *router) handleSubscribe(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body subscribeRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid subscribe body"), traceID)
		return
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" {
		apiresp.FromError(w, apperr.BadRequest("topic required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.tunnel.Subscribe(req.Context(), robotID, topic, body.ThrottleMs)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "subscribed": true}, traceID)
	})
}

// handleUnsubscribe 处理 DELETE /internal/v1/robots/{robot_id}/subscriptions?topic=。
func (r *router) handleUnsubscribe(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	topic := strings.TrimSpace(req.URL.Query().Get("topic"))
	if topic == "" {
		apiresp.FromError(w, apperr.BadRequest("topic query required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.tunnel.Unsubscribe(req.Context(), robotID, topic)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "subscribed": false}, traceID)
	})
}

// handlePublish 处理 POST /internal/v1/robots/{robot_id}/publish。
func (r *router) handlePublish(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body publishRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid publish body"), traceID)
		return
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" || len(body.Msg) == 0 {
		apiresp.FromError(w, apperr.BadRequest("topic and msg required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.tunnel.Publish(req.Context(), robotID, topic, body.Msg)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "published": true}, traceID)
	})
}

// handleCallService 处理 POST /internal/v1/robots/{robot_id}/services:call。
func (r *router) handleCallService(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body callServiceRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid service call body"), traceID)
		return
	}
	service := strings.TrimSpace(body.Service)
	if service == "" {
		apiresp.FromError(w, apperr.BadRequest("service required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.tunnel.CallService(req.Context(), robotID, service, body.Args)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "service": service, "called": true}, traceID)
	})
}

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

// decodeBody 解析请求体并限制大小。
func decodeBody(w http.ResponseWriter, req *http.Request, target any) error {
	req.Body = http.MaxBytesReader(w, req.Body, maxInternalBodyBytes)
	return json.NewDecoder(req.Body).Decode(target)
}

func (r *router) respondAction(w http.ResponseWriter, robotID, state, traceID string) {
	apiresp.OK(w, map[string]string{"robot_id": robotID, "keys": state}, traceID)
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

// respondError 把隧道侧错误映射到稳定业务码（ADR-0021 决策 5）。
func (r *router) respondError(w http.ResponseWriter, err error, traceID string) {
	switch {
	case errors.Is(err, app.ErrSessionUnavailable):
		apiresp.FromError(w, apperr.Conflict("robot tunnel session unavailable"), traceID)
	case errors.Is(err, app.ErrKeysNotReady):
		apiresp.FromError(w, apperr.Conflict("robot tunnel keys not ready"), traceID)
	case errors.Is(err, app.ErrProvisionDenied):
		apiresp.FromError(w, apperr.Conflict("robot tunnel provisioning denied"), traceID)
	case errors.Is(err, app.ErrScopeDenied):
		apiresp.FromError(w, apperr.Forbidden("device does not grant the required scope"), traceID)
	case errors.Is(err, app.ErrResourceNotFound):
		apiresp.FromError(w, apperr.NotFound("resource not in device capability manifest"), traceID)
	case errors.Is(err, app.ErrDeviceTimeout):
		// 超时不等于未执行：503 提示「结果未知」，调用方不得自动重发。
		apiresp.FromError(w, apperr.Unavailable("device response timeout; result unknown"), traceID)
	case isDeviceReject(err):
		apiresp.FromError(w, deviceRejectError(err), traceID)
	default:
		r.logger.Error("robot tunnel internal api action failed", "error", err, "trace_id", traceID)
		apiresp.FromError(w, apperr.Internal("robot tunnel internal error", err), traceID)
	}
}

// isDeviceReject 判断是否为设备业务拒绝。
func isDeviceReject(err error) bool {
	var reject *app.DeviceRejectError
	return errors.As(err, &reject)
}

// deviceRejectError 把设备失败码映射到稳定业务码（ADR-0021 §5 落地口径）。
func deviceRejectError(err error) error {
	var reject *app.DeviceRejectError
	if !errors.As(err, &reject) {
		return apperr.Internal("robot tunnel internal error", err)
	}
	message := reject.Op + " rejected by device: " + reject.Code
	switch reject.Code {
	case "deny_scope":
		return apperr.Forbidden(message)
	case "not_found":
		return apperr.NotFound(message)
	case "quota":
		return apperr.TooManyRequests(message)
	case "unauthenticated":
		return apperr.Unauthorized(message)
	default:
		// mode_locked / lease_invalid / unsupported_op / internal 统一按冲突处理：
		// 调用方处置都是「不要原样重试」。
		return apperr.Conflict(message)
	}
}

// allowlist 是「服务身份 → 允许路径模式」的集合。
type allowlist struct {
	entries    map[string][]string
	configured bool
}

// parseAllowlist 解析 `admin-api:*;biz-api:*/internal/v1/robots/*` 形式的清单。
//
// 模式只支持精确匹配与后缀通配（`*` 结尾），不支持中间通配：
// 中间通配会让「允许 robots 前缀」变成意外放行其它端点，收益不足以抵风险。
func parseAllowlist(raw string) (allowlist, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return allowlist{}, nil
	}
	entries := make(map[string][]string)
	for _, group := range strings.Split(raw, ";") {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		identity, patterns, ok := strings.Cut(group, ":")
		identity = strings.TrimSpace(identity)
		if !ok || identity == "" {
			return allowlist{}, errors.New("robotgateway internal api: allowlist entry must be service:pattern")
		}
		parsed := make([]string, 0, 2)
		for _, pattern := range strings.Split(patterns, ",") {
			pattern = strings.TrimSpace(pattern)
			if pattern == "" {
				continue
			}
			parsed = append(parsed, pattern)
		}
		if len(parsed) == 0 {
			return allowlist{}, errors.New("robotgateway internal api: allowlist entry has no pattern")
		}
		entries[identity] = append(entries[identity], parsed...)
	}
	if len(entries) == 0 {
		return allowlist{}, nil
	}
	return allowlist{entries: entries, configured: true}, nil
}

// permits 判断某身份是否可访问某路径。
//
// 未配置清单时：本地/开发/测试环境放行（本机冒烟），其余环境全拒。
func (a allowlist) permits(identity, path string, local bool) bool {
	if !a.configured {
		return local
	}
	patterns, ok := a.entries[identity]
	if !ok {
		return false
	}
	for _, pattern := range patterns {
		if matchPath(pattern, path) {
			return true
		}
	}
	return false
}

func matchPath(pattern, path string) bool {
	if pattern == "*" {
		return true
	}
	if trimmed := strings.TrimSuffix(pattern, "*"); trimmed != pattern {
		return strings.HasPrefix(path, trimmed)
	}
	return pattern == path
}

// normalizeIdentity 取服务身份的末段：兼容 spiffe://cluster/admin-api 这类
// 证书 SAN 形态，与 config-api 的取值口径保持一致。
func normalizeIdentity(raw string) string {
	identity := strings.TrimSpace(raw)
	if identity == "" {
		return ""
	}
	if idx := strings.LastIndex(identity, "/"); idx >= 0 {
		identity = identity[idx+1:]
	}
	return strings.TrimSpace(identity)
}

func isLocalEnv(env string) bool {
	switch strings.TrimSpace(env) {
	case "local", "test", "dev":
		return true
	}
	return false
}

// idemOutcome 是幂等键的三态结果。
type idemOutcome int

const (
	// idemExecute 表示首次请求，需要真正执行动作。
	idemExecute idemOutcome = iota
	// idemReplay 表示窗口内已成功执行，直接回放结果。
	idemReplay
	// idemBusy 表示同键请求正在处理中。
	idemBusy
)

// idempotencyCache 是进程内的幂等窗口。
//
// 不落库：窗口只有 5 分钟且短于人工重试节奏，落库收益不抵成本（ADR-0021 决策 4）。
type idempotencyCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	now     func() time.Time
	entries map[string]*idemEntry
}

type idemEntry struct {
	expiresAt time.Time
	pending   bool
	succeeded bool
}

func newIdempotencyCache(ttl time.Duration, maxSize int) *idempotencyCache {
	return &idempotencyCache{
		ttl: ttl, maxSize: maxSize,
		now:     func() time.Time { return time.Now().UTC() },
		entries: make(map[string]*idemEntry),
	}
}

func (c *idempotencyCache) tryStart(key string) idemOutcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if entry, ok := c.entries[key]; ok {
		switch {
		case !entry.expiresAt.IsZero() && now.After(entry.expiresAt):
			delete(c.entries, key)
		case entry.succeeded:
			return idemReplay
		case entry.pending:
			return idemBusy
		}
	}
	if len(c.entries) >= c.maxSize {
		c.evictLocked(now)
	}
	c.entries[key] = &idemEntry{pending: true}
	return idemExecute
}

func (c *idempotencyCache) commit(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = &idemEntry{succeeded: true, expiresAt: c.now().Add(c.ttl)}
}

// abandon 在动作失败后释放占位，让同一键可以重试。
func (c *idempotencyCache) abandon(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// evictLocked 清理过期条目；仍然超限时删掉任意一条以保证有界。
func (c *idempotencyCache) evictLocked(now time.Time) {
	for key, entry := range c.entries {
		if entry.expiresAt.IsZero() || now.After(entry.expiresAt) {
			delete(c.entries, key)
		}
	}
	if len(c.entries) < c.maxSize {
		return
	}
	for key := range c.entries {
		delete(c.entries, key)
		break
	}
}
