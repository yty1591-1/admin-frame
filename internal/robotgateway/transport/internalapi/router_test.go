package internalapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// fakeTunnel 记录动作调用并可按需注入错误。
type fakeTunnel struct {
	mu          sync.Mutex
	revoked     []string
	provisioned []string
	sessions    map[string]app.SessionState
	revokeErr   error
	recoverErr  error
}

func newFakeTunnel() *fakeTunnel {
	return &fakeTunnel{sessions: map[string]app.SessionState{}}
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
