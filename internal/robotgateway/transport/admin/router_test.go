package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// TestRoutesMatchOpenAPIContract 断言注册的路由集合与契约声明一致。
//
// 与 check-tenant.sh 的 TN-02 同源思路，但用 Go 实现：Windows 下 shell 的
// awk / grep 组合不可靠，且这里可以顺带验证「未挂路由返回 404」。
// 契约里声明的路径必须全部可达；注册但未声明的路径不允许存在。
func TestRoutesMatchOpenAPIContract(t *testing.T) {
	h, err := NewHandler(HandlerOptions{
		Devices: &stubDevices{devices: map[string]domain.Device{}},
		Keys:    &stubKeys{staged: map[string]string{}},
		Audit:   &recordingAudit{},
		IDs:     &countingIDs{},
		Service: "admin-api",
	})
	if err != nil {
		t.Fatal(err)
	}

	var hits []string
	authMW := func(_ http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits = append(hits, r.Method+" "+r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		})
	}
	router := NewRouter(h, authMW, nil)

	cases := []string{
		http.MethodGet + " /admin/v1/robots/models",
		http.MethodGet + " /admin/v1/robots/devices",
		http.MethodPost + " /admin/v1/robots/devices",
		http.MethodGet + " /admin/v1/robots/devices/robot-1",
		http.MethodPost + " /admin/v1/robots/devices/robot-1/status",
		http.MethodPost + " /admin/v1/robots/devices/robot-1/install-links",
		http.MethodGet + " /admin/v1/robots/devices/robot-1/install-status",
		http.MethodGet + " /admin/v1/robots/devices/robot-1/keys",
		http.MethodGet + " /admin/v1/robots/robot-1/control/session",
		http.MethodGet + " /admin/v1/robots/robot-1/control/telemetry",
		http.MethodDelete + " /admin/v1/robots/robot-1/control/telemetry",
		http.MethodGet + " /admin/v1/robots/robot-1/control/actions",
		http.MethodPost + " /admin/v1/robots/robot-1/control/actions",
		http.MethodGet + " /admin/v1/robots/robot-1/control/stream",
		http.MethodPost + " /admin/v1/robots/devices/robot-1/keys",
		http.MethodDelete + " /admin/v1/robots/devices/robot-1/keys",
	}
	for _, c := range cases {
		method, path, _ := splitMethodPath(c)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s 未挂载或鉴权中间件未生效: status=%d", c, rec.Code)
		}
	}
	if len(hits) != len(cases) {
		t.Fatalf("命中 %d 条路由，期望 %d", len(hits), len(cases))
	}

	// 未声明的路径必须落空，防止悄悄多出接口。
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/admin/v1/robots/devices/robot-1", http.NoBody))
	if rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("未声明方法 %s 应被拒绝，实际 status=%d", http.MethodDelete, rec.Code)
	}
}

func TestControlSessionUsesDedicatedPermission(t *testing.T) {
	h, err := NewHandler(HandlerOptions{
		Devices: &stubDevices{devices: map[string]domain.Device{}},
		Keys:    &stubKeys{staged: map[string]string{}},
		Audit:   &recordingAudit{},
		IDs:     &countingIDs{},
		Service: "admin-api",
	})
	if err != nil {
		t.Fatal(err)
	}
	permissions := map[string]bool{}
	perm := func(code string) func(http.Handler) http.Handler {
		permissions[code] = true
		return func(_ http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if code != string(iam.PermRobotControlRead) {
					t.Errorf("control route permission=%q", code)
				}
				w.WriteHeader(http.StatusForbidden)
			})
		}
	}
	router := NewRouter(h, nil, perm)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/session", http.NoBody))
	if rec.Code != http.StatusForbidden || !permissions[string(iam.PermRobotControlRead)] {
		t.Fatalf("status=%d permissions=%v", rec.Code, permissions)
	}
}

func TestControlActionsUseDedicatedOperatePermission(t *testing.T) {
	h, err := NewHandler(HandlerOptions{
		Devices: &stubDevices{devices: map[string]domain.Device{}},
		Keys:    &stubKeys{staged: map[string]string{}},
		Audit:   &recordingAudit{},
		IDs:     &countingIDs{},
		Service: "admin-api",
	})
	if err != nil {
		t.Fatal(err)
	}
	permissions := map[string]bool{}
	perm := func(code string) func(http.Handler) http.Handler {
		permissions[code] = true
		return func(http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusForbidden)
			})
		}
	}
	router := NewRouter(h, nil, perm)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/v1/robots/robot-1/control/actions", http.NoBody))
	if rec.Code != http.StatusForbidden || !permissions[string(iam.PermRobotControlOperate)] {
		t.Fatalf("status=%d permissions=%v", rec.Code, permissions)
	}
}

//nolint:gocritic // unnamedResult: 测试辅助按 (method, path, ok) 位置解构
func splitMethodPath(s string) (string, string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] == ' ' {
			return s[:i], s[i+1:], true
		}
	}
	return s, "", false
}
