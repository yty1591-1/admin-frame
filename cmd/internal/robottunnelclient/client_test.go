package robottunnelclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientDisabledWithoutURL(t *testing.T) {
	client := New("", "admin-api", nil)
	if client.Enabled() {
		t.Fatal("未配置地址时 Enabled 应为 false")
	}
	if err := client.RevokeKeys(context.Background(), "robot-1"); err == nil {
		t.Fatal("未配置时应返回错误，避免静默跳过")
	}
}

func TestRevokeKeysSendsIdentityAndIdempotencyKey(t *testing.T) {
	var gotPath, gotIdentity, gotIdem string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotIdentity = r.Header.Get("X-Service-Identity")
		gotIdem = r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"message":"ok"}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	if err := client.RevokeKeys(context.Background(), "robot-1"); err != nil {
		t.Fatalf("下发失败: %v", err)
	}
	if gotPath != "/internal/v1/robots/robot-1/keys:revoke" {
		t.Fatalf("路径错误: %s", gotPath)
	}
	if gotIdentity != "admin-api" {
		t.Fatalf("身份头错误: %q", gotIdentity)
	}
	if !strings.HasPrefix(gotIdem, "robot-1:revoke:") {
		t.Fatalf("幂等键格式错误: %q", gotIdem)
	}
}

// 40900 映射为 ErrSessionUnavailable，供调用方区分「设备离线」与「隧道故障」。
func TestRevokeKeysMapsSessionUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":40900,"message":"robot tunnel session unavailable"}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	err := client.RevokeKeys(context.Background(), "robot-1")
	if !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("应映射为 ErrSessionUnavailable，实际 %v", err)
	}
}

// 403 属于配置问题，必须原样暴露状态码，不能被当成「设备离线」。
func TestRevokeKeysSurfacesForbidden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":40300,"message":"service identity not allowed"}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	err := client.RevokeKeys(context.Background(), "robot-1")
	if err == nil || errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("403 不应映射为离线: %v", err)
	}
	if !strings.Contains(err.Error(), "status=403") || !strings.Contains(err.Error(), "40300") {
		t.Fatalf("错误信息应带状态与业务码: %v", err)
	}
}

func TestProvisionKeysPath(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client := New(server.URL+"/", "admin-api", server.Client())
	if err := client.ProvisionKeys(context.Background(), "robot-1"); err != nil {
		t.Fatalf("下发失败: %v", err)
	}
	if gotPath != "/internal/v1/robots/robot-1/keys:provision" {
		t.Fatalf("路径错误: %s", gotPath)
	}
}

func TestClientRejectsEmptyRobotID(t *testing.T) {
	client := New("http://127.0.0.1:1", "admin-api", nil)
	if err := client.RevokeKeys(context.Background(), "  "); err == nil {
		t.Fatal("空 robot_id 应报错")
	}
}
