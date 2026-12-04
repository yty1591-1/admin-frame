package internalapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// fakeTunnel 记录动作调用并可按需注入错误。
type fakeTunnel struct {
	mu            sync.Mutex
	revoked       []string
	provisioned   []string
	disconnected  []string
	subscribed    []string
	unsubbed      []string
	published     []string
	called        []string
	sessions      map[string]app.SessionState
	telemetry     map[string][]app.TelemetrySample
	routing       map[string]app.Routing
	activeSubs    map[string]bool
	podName       string
	routeErr      error
	revokeErr     error
	recoverErr    error
	frameErr      error
	disconnectErr error
}

func newFakeTunnel() *fakeTunnel {
	return &fakeTunnel{
		sessions:   map[string]app.SessionState{},
		telemetry:  map[string][]app.TelemetrySample{},
		routing:    map[string]app.Routing{},
		activeSubs: map[string]bool{},
	}
}

func (f *fakeTunnel) Subscribe(_ context.Context, robotID, topic string, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.frameErr != nil {
		return f.frameErr
	}
	f.subscribed = append(f.subscribed, robotID+"|"+topic)
	f.activeSubs[robotID+"|"+topic] = true
	return nil
}

func (f *fakeTunnel) Unsubscribe(_ context.Context, robotID, topic string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.frameErr != nil {
		return f.frameErr
	}
	f.unsubbed = append(f.unsubbed, robotID+"|"+topic)
	delete(f.activeSubs, robotID+"|"+topic)
	return nil
}

func (f *fakeTunnel) Subscriptions(robotID string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var topics []string
	for key, active := range f.activeSubs {
		if !active || !strings.HasPrefix(key, robotID+"|") {
			continue
		}
		topics = append(topics, strings.TrimPrefix(key, robotID+"|"))
	}
	return topics
}

func (f *fakeTunnel) Publish(_ context.Context, robotID, topic string, _ json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.frameErr != nil {
		return f.frameErr
	}
	f.published = append(f.published, robotID+"|"+topic)
	return nil
}

func (f *fakeTunnel) CallService(_ context.Context, robotID, service string, _ json.RawMessage) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.frameErr != nil {
		return f.frameErr
	}
	f.called = append(f.called, robotID+"|"+service)
	return nil
}

func (f *fakeTunnel) Telemetry(robotID string, topics []string) ([]app.TelemetrySample, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.sessions[robotID]; !ok {
		return nil, false
	}
	samples := f.telemetry[robotID]
	if len(topics) == 0 {
		return samples, true
	}
	wanted := make(map[string]struct{}, len(topics))
	for _, topic := range topics {
		wanted[topic] = struct{}{}
	}
	out := make([]app.TelemetrySample, 0, len(samples))
	for _, sample := range samples {
		if _, ok := wanted[sample.Topic]; ok {
			out = append(out, sample)
		}
	}
	return out, true
}

func (f *fakeTunnel) RevokeKeys(_ context.Context, robotID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revokeErr != nil {
		return f.revokeErr
	}
	f.revoked = append(f.revoked, robotID)
	return nil
}

func (f *fakeTunnel) ProvisionKeys(_ context.Context, robotID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.recoverErr != nil {
		return f.recoverErr
	}
	f.provisioned = append(f.provisioned, robotID)
	return nil
}

func (f *fakeTunnel) DisconnectSession(_ context.Context, robotID string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.disconnectErr != nil {
		return "", f.disconnectErr
	}
	f.disconnected = append(f.disconnected, robotID)
	if _, ok := f.sessions[robotID]; !ok {
		return "offline", nil
	}
	delete(f.sessions, robotID)
	return "sent", nil
}

func (f *fakeTunnel) Session(robotID string) (app.SessionState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	state, ok := f.sessions[robotID]
	return state, ok
}

func (f *fakeTunnel) revokeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.revoked)
}

type envelope struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

func newTestRouter(t *testing.T, tunnel Tunnel, env, allowlist string) http.Handler {
	t.Helper()
	router, err := NewRouter(Options{Tunnel: tunnel, Env: env, Allowlist: allowlist})
	if err != nil {
		t.Fatalf("构造路由失败: %v", err)
	}
	return router
}

func do(t *testing.T, handler http.Handler, method, path, identity, idemKey string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, http.NoBody)
	if identity != "" {
		req.Header.Set(IdentityHeader, identity)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var env envelope
	if rec.Body.Len() > 0 {
		// 405 等由 ServeMux 直接产生的响应是纯文本，不是统一信封；
		// 这里只解析能解析的，断言交给各用例按需进行。
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

func TestNewRouterRequiresTunnel(t *testing.T) {
	if _, err := NewRouter(Options{Env: "local"}); err == nil {
		t.Fatal("缺隧道后端应报错")
	}
}

func TestNewRouterRejectsMalformedAllowlist(t *testing.T) {
	cases := []string{"admin-api", "admin-api:", ":*", "admin-api: ,"}
	for _, raw := range cases {
		if _, err := NewRouter(Options{Tunnel: newFakeTunnel(), Env: "prod", Allowlist: raw}); err == nil {
			t.Fatalf("非法允许清单 %q 应报错", raw)
		}
	}
}

// ADR-0021 决策 2：身份头缺失 → 401，不进入业务逻辑。
func TestGuardRequiresIdentity(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "", "")
	if rec.Code != http.StatusUnauthorized || env.Code != apperr.CodeUnauthorized {
		t.Fatalf("期望 401/40100，实际 %d/%d", rec.Code, env.Code)
	}
	if tunnel.revokeCount() != 0 {
		t.Fatal("未认证请求不得触发吊销")
	}
}

func TestGuardRejectsUnknownIdentity(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "worker", "")
	if rec.Code != http.StatusForbidden || env.Code != apperr.CodeForbidden {
		t.Fatalf("期望 403/40300，实际 %d/%d", rec.Code, env.Code)
	}
	if tunnel.revokeCount() != 0 {
		t.Fatal("未授权身份不得触发吊销")
	}
}

// ADR-0021 决策 2：非本地环境未配置允许清单 → 全拒（fail-closed）。
func TestGuardFailsClosedWithoutAllowlist(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "staging", "")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "")
	if rec.Code != http.StatusForbidden || env.Code != apperr.CodeForbidden {
		t.Fatalf("未配置允许清单应 403，实际 %d/%d", rec.Code, env.Code)
	}
	if tunnel.revokeCount() != 0 {
		t.Fatal("fail-closed 时不得触发吊销")
	}
}

// 本地环境未配置允许清单时放行，供本机冒烟。
func TestGuardAllowsLocalWithoutAllowlist(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "local", "")
	rec, _ := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("本地环境应放行，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if tunnel.revokeCount() != 1 {
		t.Fatalf("应调用一次吊销，实际 %d", tunnel.revokeCount())
	}
}

func TestRevokeKeys(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("期望 200/0，实际 %d/%d", rec.Code, env.Code)
	}
	if !strings.Contains(string(env.Data), `"keys":"revoked"`) || !strings.Contains(string(env.Data), `"robot_id":"robot-1"`) {
		t.Fatalf("响应体错误: %s", env.Data)
	}
}

func TestProvisionKeys(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:provision", "admin-api", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(env.Data), `"keys":"provisioning"`) {
		t.Fatalf("期望 provisioning，实际 %d: %s", rec.Code, env.Data)
	}
}

func TestDisconnectSessionSent(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.sessions["robot-1"] = app.SessionState{RobotID: "robot-1", Connected: true}
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/session:disconnect", "admin-api", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(env.Data), `"result":"sent"`) {
		t.Fatalf("期望 sent，实际 %d: %s", rec.Code, env.Data)
	}
	if _, ok := tunnel.sessions["robot-1"]; ok {
		t.Fatal("踢线后会话应清除")
	}
}

func TestDisconnectSessionOffline(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/session:disconnect", "admin-api", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(env.Data), `"result":"offline"`) {
		t.Fatalf("期望 offline，实际 %d: %s", rec.Code, env.Data)
	}
}

// ADR-0021 决策 5：无在线会话 → 40900，调用方不应重试。
func TestRevokeMapsSessionUnavailable(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.revokeErr = app.ErrSessionUnavailable
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "")
	if rec.Code != http.StatusConflict || env.Code != apperr.CodeConflict {
		t.Fatalf("期望 409/40900，实际 %d/%d", rec.Code, env.Code)
	}
}

func TestProvisionMapsKeysNotReady(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.recoverErr = app.ErrKeysNotReady
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:provision", "admin-api", "")
	if rec.Code != http.StatusConflict || env.Code != apperr.CodeConflict {
		t.Fatalf("期望 409/40900，实际 %d/%d", rec.Code, env.Code)
	}
}

func TestSessionReturnsSnapshot(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.sessions["robot-1"] = app.SessionState{
		RobotID: "robot-1", Connected: true, KeysReady: true, KeySetVersion: "v1",
		FirmwareVersion: "0.1.0", FirmwareKnown: true, ROSProfile: "rk3588", ProfileKnown: true,
		CapabilityRevision: "fnv1a:84ae266a5b320200",
		GrantedScopes:      []string{"state.subscribe"},
		UpdatedAt:          time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC),
	}
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/session", "admin-api", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{`"connected":true`, `"keys_ready":true`, `"firmware_version":"0.1.0"`, `"granted_scopes":["state.subscribe"]`} {
		if !strings.Contains(string(env.Data), want) {
			t.Fatalf("响应缺字段 %s: %s", want, env.Data)
		}
	}
}

func TestSessionNotFound(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-404/session", "admin-api", "")
	if rec.Code != http.StatusNotFound || env.Code != apperr.CodeNotFound {
		t.Fatalf("期望 404/40400，实际 %d/%d", rec.Code, env.Code)
	}
}

// ADR-0021 决策 4：同键重试回放首次结果，不重复下发帧。
func TestIdempotencyReplay(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	first, _ := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "key-1")
	second, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "key-1")
	if first.Code != http.StatusOK || second.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("两次都应成功: %d/%d", first.Code, second.Code)
	}
	if tunnel.revokeCount() != 1 {
		t.Fatalf("同键只应下发一次，实际 %d", tunnel.revokeCount())
	}
}

// 失败不占用幂等键：修好状态后同键重试必须真正执行。
func TestIdempotencyReleasedOnFailure(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.revokeErr = app.ErrSessionUnavailable
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	first, _ := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "key-2")
	if first.Code != http.StatusConflict {
		t.Fatalf("首次应失败，实际 %d", first.Code)
	}
	tunnel.mu.Lock()
	tunnel.revokeErr = nil
	tunnel.mu.Unlock()
	second, _ := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "key-2")
	if second.Code != http.StatusOK || tunnel.revokeCount() != 1 {
		t.Fatalf("重试应真正执行，实际 %d / calls=%d", second.Code, tunnel.revokeCount())
	}
}

func TestAllowlistSupportsPrefixPattern(t *testing.T) {
	list, err := parseAllowlist("biz-api:/internal/v1/robots/*")
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if !list.permits("biz-api", "/internal/v1/robots/robot-1/session", false) {
		t.Fatal("前缀通配应命中")
	}
	if list.permits("biz-api", "/internal/v1/configs/x", false) {
		t.Fatal("前缀通配不应越界到其它端点")
	}
	if list.permits("worker", "/internal/v1/robots/robot-1/session", false) {
		t.Fatal("未登记身份不应放行")
	}
}

func TestNormalizeIdentityTakesLastSegment(t *testing.T) {
	cases := map[string]string{
		"admin-api":                           "admin-api",
		"spiffe://cluster/admin-api":          "admin-api",
		"spiffe://cluster.local/ns/x/biz-api": "biz-api",
		"  ":                                  "",
	}
	for raw, want := range cases {
		if got := normalizeIdentity(raw); got != want {
			t.Fatalf("normalizeIdentity(%q)=%q，期望 %q", raw, got, want)
		}
	}
}

func TestRouterRejectsUnsupportedMethod(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	rec, _ := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET 动作端点应 405，实际 %d", rec.Code)
	}
}

func TestInternalErrorMapsTo500(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.revokeErr = errors.New("boom")
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodPost, "/internal/v1/robots/robot-1/keys:revoke", "admin-api", "")
	if rec.Code != http.StatusInternalServerError || env.Code != apperr.CodeInternal {
		t.Fatalf("期望 500/50000，实际 %d/%d", rec.Code, env.Code)
	}
	if strings.Contains(env.Message, "boom") {
		t.Fatal("500 响应不得暴露内部错误细节")
	}
}

func doJSON(t *testing.T, handler http.Handler, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(IdentityHeader, "admin-api")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	var env envelope
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &env)
	}
	return rec, env
}

func TestSubscribeEndpoint(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions", `{"topic":"/battery_state","throttle_ms":200}`)
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(tunnel.subscribed) != 1 || tunnel.subscribed[0] != "robot-1|/battery_state" {
		t.Fatalf("订阅参数错误: %v", tunnel.subscribed)
	}
}

func TestSubscribeRequiresTopic(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	rec, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions", `{"throttle_ms":200}`)
	if rec.Code != http.StatusBadRequest || env.Code != apperr.CodeBadRequest {
		t.Fatalf("缺 topic 应 400，实际 %d/%d", rec.Code, env.Code)
	}
}

func TestSubscriptionLeaseEndpoints(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	owner := strings.Repeat("a", 64)
	body := `{"owner_id":"` + owner + `","topic":"/battery_state","throttle_ms":500,"ttl_seconds":20}`
	acquired, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions:acquire", body)
	if acquired.Code != http.StatusOK || env.Code != 0 || len(tunnel.subscribed) != 1 {
		t.Fatalf("acquire status=%d env=%+v subs=%v", acquired.Code, env, tunnel.subscribed)
	}
	released, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions:release",
		`{"owner_id":"`+owner+`","topic":"/battery_state"}`)
	if released.Code != http.StatusOK || env.Code != 0 || len(tunnel.unsubbed) != 1 {
		t.Fatalf("release status=%d env=%+v unsubs=%v", released.Code, env, tunnel.unsubbed)
	}
}

func TestLegacyUnsubscribeKeepsAdminLeaseAlive(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	const topic = "/battery_state"
	owner := strings.Repeat("a", 64)
	legacySub, _ := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions", `{"topic":"`+topic+`"}`)
	if legacySub.Code != http.StatusOK {
		t.Fatalf("legacy subscribe status=%d", legacySub.Code)
	}
	lease, _ := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions:acquire",
		`{"owner_id":"`+owner+`","topic":"`+topic+`","ttl_seconds":20}`)
	if lease.Code != http.StatusOK {
		t.Fatalf("lease acquire status=%d", lease.Code)
	}
	legacyUnsub, _ := do(t, router, http.MethodDelete, "/internal/v1/robots/robot-1/subscriptions?topic="+url.QueryEscape(topic), "admin-api", "")
	if legacyUnsub.Code != http.StatusOK || len(tunnel.unsubbed) != 0 {
		t.Fatalf("legacy unsubscribe removed shared device subscription: status=%d unsubs=%v", legacyUnsub.Code, tunnel.unsubbed)
	}
	leaseRelease, _ := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions:release",
		`{"owner_id":"`+owner+`","topic":"`+topic+`"}`)
	if leaseRelease.Code != http.StatusOK || len(tunnel.unsubbed) != 1 {
		t.Fatalf("last lease release failed: status=%d unsubs=%v", leaseRelease.Code, tunnel.unsubbed)
	}
}

func TestSubscriptionLeaseRejectsInvalidOwnerAndTTL(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	for _, body := range []string{
		`{"owner_id":"short","topic":"/battery_state","ttl_seconds":20}`,
		`{"owner_id":"` + strings.Repeat("a", 64) + `","topic":"/battery_state","ttl_seconds":90}`,
	} {
		rec, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions:acquire", body)
		if rec.Code != http.StatusBadRequest || env.Code != apperr.CodeBadRequest {
			t.Fatalf("invalid lease should be rejected, got status=%d code=%d", rec.Code, env.Code)
		}
	}
}

// 话题名含 "/"，退订走查询参数而不是路径参数。
func TestUnsubscribeViaQuery(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	if rec, _ := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/subscriptions", `{"topic":"/battery_state"}`); rec.Code != http.StatusOK {
		t.Fatalf("subscribe status=%d: %s", rec.Code, rec.Body.String())
	}
	rec, _ := do(t, router, http.MethodDelete, "/internal/v1/robots/robot-1/subscriptions?topic=/battery_state", "admin-api", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(tunnel.unsubbed) != 1 || tunnel.unsubbed[0] != "robot-1|/battery_state" {
		t.Fatalf("退订参数错误: %v", tunnel.unsubbed)
	}
}

func TestPublishEndpoint(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, _ := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/publish",
		`{"topic":"/cmd_vel_limited","msg":{"linear":{"x":0.1},"generation":2}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(tunnel.published) != 1 || tunnel.published[0] != "robot-1|/cmd_vel_limited" {
		t.Fatalf("发布参数错误: %v", tunnel.published)
	}
}

func TestCallServiceEndpoint(t *testing.T) {
	tunnel := newFakeTunnel()
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, _ := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/services:call", `{"service":"/stand_up","args":{}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if len(tunnel.called) != 1 || tunnel.called[0] != "robot-1|/stand_up" {
		t.Fatalf("服务调用参数错误: %v", tunnel.called)
	}
}

// ADR-0021 §5 落地口径：设备 deny_scope → 40300，not_found → 40400，quota → 42900。
func TestDeviceRejectionMapping(t *testing.T) {
	cases := []struct {
		code    string
		status  int
		bizCode int
	}{
		{"deny_scope", http.StatusForbidden, apperr.CodeForbidden},
		{"not_found", http.StatusNotFound, apperr.CodeNotFound},
		{"quota", http.StatusTooManyRequests, apperr.CodeTooManyRequests},
		{"mode_locked", http.StatusConflict, apperr.CodeConflict},
		{"lease_invalid", http.StatusConflict, apperr.CodeConflict},
	}
	for _, tc := range cases {
		tunnel := newFakeTunnel()
		tunnel.frameErr = &app.DeviceRejectError{Op: "publish", Code: tc.code, Message: "device said no"}
		router := newTestRouter(t, tunnel, "prod", "admin-api:*")
		rec, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/publish",
			`{"topic":"/cmd_vel_limited","msg":{}}`)
		if rec.Code != tc.status || env.Code != tc.bizCode {
			t.Fatalf("%s 期望 %d/%d，实际 %d/%d", tc.code, tc.status, tc.bizCode, rec.Code, env.Code)
		}
		if !strings.Contains(env.Message, tc.code) {
			t.Fatalf("消息应含设备码 %s: %q", tc.code, env.Message)
		}
	}
}

// 平台侧前置判定：授权不足 40300、清单外资源 40400。
func TestPlatformSideGateMapping(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.frameErr = app.ErrScopeDenied
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/publish",
		`{"topic":"/cmd_vel_limited","msg":{}}`)
	if rec.Code != http.StatusForbidden || env.Code != apperr.CodeForbidden {
		t.Fatalf("deny 期望 403，实际 %d/%d", rec.Code, env.Code)
	}

	tunnel2 := newFakeTunnel()
	tunnel2.frameErr = app.ErrResourceNotFound
	router2 := newTestRouter(t, tunnel2, "prod", "admin-api:*")
	rec2, env2 := doJSON(t, router2, http.MethodPost, "/internal/v1/robots/robot-1/services:call", `{"service":"/nope"}`)
	if rec2.Code != http.StatusNotFound || env2.Code != apperr.CodeNotFound {
		t.Fatalf("not_found 期望 404，实际 %d/%d", rec2.Code, env2.Code)
	}
}

// 超时（结果未知）→ 503，提示调用方不要自动重发。
func TestDeviceTimeoutMapping(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.frameErr = app.ErrDeviceTimeout
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := doJSON(t, router, http.MethodPost, "/internal/v1/robots/robot-1/publish",
		`{"topic":"/cmd_vel_limited","msg":{}}`)
	if rec.Code != http.StatusServiceUnavailable || env.Code != apperr.CodeServiceUnavailable {
		t.Fatalf("超时期望 503，实际 %d/%d", rec.Code, env.Code)
	}
	if !strings.Contains(env.Message, "result unknown") {
		t.Fatalf("应提示结果未知: %q", env.Message)
	}
}

func TestTelemetrySnapshot(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.sessions["robot-1"] = app.SessionState{RobotID: "robot-1", Connected: true}
	tunnel.telemetry["robot-1"] = []app.TelemetrySample{
		{Topic: "/battery_state", Payload: json.RawMessage(`{"percentage":0.86}`), ReceivedAgeMs: 120},
		{Topic: "/zsibot/stand_status", Payload: json.RawMessage(`{"data":true}`), ReceivedAgeMs: 90},
	}
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")

	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/telemetry", "admin-api", "")
	if rec.Code != http.StatusOK || !strings.Contains(string(env.Data), `"/battery_state"`) {
		t.Fatalf("期望含快照，实际 %d: %s", rec.Code, env.Data)
	}
	rec, env = do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/telemetry?topics=/battery_state", "admin-api", "")
	if rec.Code != http.StatusOK || strings.Contains(string(env.Data), "stand_status") {
		t.Fatalf("topics 过滤失败: %s", env.Data)
	}
	if !strings.Contains(string(env.Data), `"received_age_ms":120`) {
		t.Fatalf("应返回投递龄期字段: %s", env.Data)
	}
}

// 查错副本：40900 + replica_miss，绝不返回空数组（ADR-0022 决策 3）。
func TestTelemetryReplicaMiss(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/telemetry", "admin-api", "")
	if rec.Code != http.StatusConflict || env.Code != apperr.CodeConflict {
		t.Fatalf("期望 409，实际 %d/%d", rec.Code, env.Code)
	}
	if !strings.Contains(env.Message, "replica_miss") {
		t.Fatalf("消息应含 replica_miss: %q", env.Message)
	}
}

// 业务端点同样受允许清单约束。
func TestBusinessEndpointsRequireIdentity(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	// doJSON 会注入 admin-api 身份；这里改用未登记身份验证拒绝。
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/robots/robot-1/publish", strings.NewReader(`{"topic":"/x","msg":{}}`))
	req.Header.Set(IdentityHeader, "worker")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("未登记身份应 403，实际 %d", rec.Code)
	}
}

func (f *fakeTunnel) Route(_ context.Context, robotID string) (app.Routing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.routeErr != nil {
		return app.Routing{}, f.routeErr
	}
	routing, ok := f.routing[robotID]
	if !ok {
		return app.Routing{}, domain.ErrSessionRecordNotFound
	}
	return routing, nil
}

func (f *fakeTunnel) PodName() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.podName
}

// recordingAffinityMetrics 锁定查询结果的四态标签。
type recordingAffinityMetrics struct {
	mu      sync.Mutex
	results []string
}

func (m *recordingAffinityMetrics) ObserveAffinityLookup(result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.results = append(m.results, result)
}

func (m *recordingAffinityMetrics) last() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.results) == 0 {
		return ""
	}
	return m.results[len(m.results)-1]
}

func TestRouteHitReturnsPod(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.routing["robot-1"] = app.Routing{
		RobotID: "robot-1", PodName: "robot-tunnel-1", PodIP: "10.0.0.7", Generation: 42,
	}
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/route", "admin-api", "")
	if rec.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(env.Data), `"pod":"robot-tunnel-1"`) {
		t.Fatalf("应返回 pod: %s", env.Data)
	}
}

// 未命中必须是 40900（设备不在任何副本），不能是 40400（那是本副本视图）。
func TestRouteMissReturnsConflict(t *testing.T) {
	router := newTestRouter(t, newFakeTunnel(), "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-404/route", "admin-api", "")
	if rec.Code != http.StatusConflict || env.Code != apperr.CodeConflict {
		t.Fatalf("期望 409/40900，实际 %d/%d", rec.Code, env.Code)
	}
	if !strings.Contains(env.Message, "not found") {
		t.Fatalf("文案应说明未命中: %q", env.Message)
	}
}

func TestRouteStaleIsDistinguishable(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.routeErr = domain.ErrSessionRecordStale
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/route", "admin-api", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("过期应 409，实际 %d", rec.Code)
	}
	if !strings.Contains(env.Message, "expired") {
		t.Fatalf("过期文案应与未命中区分: %q", env.Message)
	}
}

// 注册表故障必须 50300：报成 40900 会让运维去查设备，方向错误。
func TestRouteRegistryErrorReturns503(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.routeErr = errors.New("db down")
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")
	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/route", "admin-api", "")
	if rec.Code != http.StatusServiceUnavailable || env.Code != apperr.CodeServiceUnavailable {
		t.Fatalf("期望 503/50300，实际 %d/%d", rec.Code, env.Code)
	}
}

func TestRouteLookupMetrics(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.routing["robot-1"] = app.Routing{RobotID: "robot-1", PodName: "robot-tunnel-1"}
	metrics := &recordingAffinityMetrics{}
	router, err := NewRouter(Options{Tunnel: tunnel, Env: "prod", Allowlist: "admin-api:*", Metrics: metrics})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/route", "admin-api", "")
	do(t, router, http.MethodGet, "/internal/v1/robots/robot-404/route", "admin-api", "")
	tunnel.routeErr = domain.ErrSessionRecordStale
	do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/route", "admin-api", "")
	if metrics.last() != "stale" {
		t.Fatalf("最后一次应为 stale，实际 %q", metrics.last())
	}
}

// /session 保持本副本语义（40400），同时给出 pod 与 routable。
func TestSessionReportsPodAndRoutable(t *testing.T) {
	tunnel := newFakeTunnel()
	tunnel.podName = "robot-tunnel-1"
	tunnel.sessions["robot-1"] = app.SessionState{RobotID: "robot-1", Connected: true}
	tunnel.routing["robot-1"] = app.Routing{RobotID: "robot-1", PodName: "robot-tunnel-1"}
	router := newTestRouter(t, tunnel, "prod", "admin-api:*")

	rec, env := do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/session", "admin-api", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(string(env.Data), `"pod":"robot-tunnel-1"`) || !strings.Contains(string(env.Data), `"routable":true`) {
		t.Fatalf("应带 pod 与 routable: %s", env.Data)
	}
	if rec.Header().Get(ReplicaHeader) != "robot-tunnel-1" {
		t.Fatalf("应回带副本头，实际 %q", rec.Header().Get(ReplicaHeader))
	}

	// 注册表指向别的副本时 routable=false。
	tunnel.routing["robot-1"] = app.Routing{RobotID: "robot-1", PodName: "robot-tunnel-9"}
	_, env = do(t, router, http.MethodGet, "/internal/v1/robots/robot-1/session", "admin-api", "")
	if !strings.Contains(string(env.Data), `"routable":false`) {
		t.Fatalf("指向别的副本时应 routable=false: %s", env.Data)
	}

	// 本副本没有会话时仍是 40400（排障视图语义不变）。
	rec, env = do(t, router, http.MethodGet, "/internal/v1/robots/robot-2/session", "admin-api", "")
	if rec.Code != http.StatusNotFound || env.Code != apperr.CodeNotFound {
		t.Fatalf("本副本无会话应 404/40400，实际 %d/%d", rec.Code, env.Code)
	}
}
