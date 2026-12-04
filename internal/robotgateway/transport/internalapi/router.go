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
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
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
	// DisconnectSession 踢掉本副本在线会话；返回 sent 或 offline。
	DisconnectSession(ctx context.Context, robotID string) (string, error)
	// Session 返回设备会话快照。
	Session(robotID string) (app.SessionState, bool)
	// Subscribe 订阅只读话题并等待设备确认。
	Subscribe(ctx context.Context, robotID, topic string, throttleMs int) error
	// Unsubscribe 退订并等待设备确认。
	Unsubscribe(ctx context.Context, robotID, topic string) error
	// Subscriptions 返回当前设备会话实际生效的只读话题订阅。
	Subscriptions(robotID string) []string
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
	router.subscriptionLeases = newSubscriptionLeaseRegistry(opts.Tunnel, logger)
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
	mux.Handle("POST /internal/v1/robots/{robot_id}/session:disconnect", router.guard(http.HandlerFunc(router.handleDisconnect)))
	mux.Handle("GET /internal/v1/robots/{robot_id}/route", router.guard(http.HandlerFunc(router.handleRoute)))
	// 话题名与服务名都以 "/" 开头，不能做路径参数（会被当成多段路径），
	// 因此订阅租约/发布/服务调用使用请求体，legacy 退订使用查询参数。
	mux.Handle("POST /internal/v1/robots/{robot_id}/subscriptions", router.guard(http.HandlerFunc(router.handleSubscribe)))
	mux.Handle("DELETE /internal/v1/robots/{robot_id}/subscriptions", router.guard(http.HandlerFunc(router.handleUnsubscribe)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/subscriptions:acquire", router.guard(http.HandlerFunc(router.handleAcquireSubscription)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/subscriptions:release", router.guard(http.HandlerFunc(router.handleReleaseSubscription)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/publish", router.guard(http.HandlerFunc(router.handlePublish)))
	mux.Handle("POST /internal/v1/robots/{robot_id}/services:call", router.guard(http.HandlerFunc(router.handleCallService)))
	mux.Handle("GET /internal/v1/robots/{robot_id}/telemetry", router.guard(http.HandlerFunc(router.handleTelemetry)))
	return mux, nil
}

type router struct {
	tunnel             Tunnel
	allow              allowlist
	local              bool
	logger             *slog.Logger
	now                func() time.Time
	idem               *idempotencyCache
	metrics            AffinityMetrics
	subscriptionLeases *subscriptionLeaseRegistry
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
