package robottunnelclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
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

// 数据面方法：路径、方法、请求体都要符合内部 API 契约。
func TestDataPlanePaths(t *testing.T) {
	type call struct{ method, path, body string }
	calls := make([]call, 0, 4)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, _ := io.ReadAll(r.Body)
		calls = append(calls, call{method: r.Method, path: r.URL.RequestURI(), body: string(payload)})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	ctx := context.Background()
	if err := client.Subscribe(ctx, "robot-1", "/battery_state", 200); err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if err := client.Unsubscribe(ctx, "robot-1", "/battery_state"); err != nil {
		t.Fatalf("退订失败: %v", err)
	}
	if err := client.Publish(ctx, "robot-1", "/cmd_vel_limited", json.RawMessage(`{"linear":{"x":0.1}}`)); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if err := client.CallService(ctx, "robot-1", "/stand_up", nil); err != nil {
		t.Fatalf("服务调用失败: %v", err)
	}
	if len(calls) != 4 {
		t.Fatalf("请求数错误: %d", len(calls))
	}
	if calls[0].method != http.MethodPost || calls[0].path != "/internal/v1/robots/robot-1/subscriptions" {
		t.Fatalf("订阅请求错误: %+v", calls[0])
	}
	if !strings.Contains(calls[0].body, `"throttle_ms":200`) {
		t.Fatalf("订阅体错误: %s", calls[0].body)
	}
	// 话题名含 "/"，必须走查询参数且被转义。
	if calls[1].method != http.MethodDelete || !strings.HasPrefix(calls[1].path, "/internal/v1/robots/robot-1/subscriptions?topic=") {
		t.Fatalf("退订请求错误: %+v", calls[1])
	}
	if !strings.Contains(calls[1].path, "%2Fbattery_state") {
		t.Fatalf("话题应被转义: %s", calls[1].path)
	}
	if calls[3].path != "/internal/v1/robots/robot-1/services:call" || !strings.Contains(calls[3].body, `"args":{}`) {
		t.Fatalf("服务调用请求错误: %+v", calls[3])
	}
}

func TestTelemetryParsesSamples(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, "topics=") {
			t.Errorf("应带 topics 查询: %s", r.URL.RawQuery)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{"samples":[{"topic":"/battery_state","msg":{"percentage":0.86},"received_age_ms":120}]}}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	samples, err := client.Telemetry(context.Background(), "robot-1", []string{"/battery_state"})
	if err != nil {
		t.Fatalf("读取失败: %v", err)
	}
	if len(samples) != 1 || samples[0].Topic != "/battery_state" || samples[0].ReceivedAgeMs != 120 {
		t.Fatalf("解析错误: %+v", samples)
	}
}

// 业务码到哨兵的映射必须一一对应，调用方靠 errors.Is 分流。
func TestAPIErrorMapping(t *testing.T) {
	cases := []struct {
		status int
		code   int
		want   error
	}{
		{http.StatusConflict, 40900, ErrSessionUnavailable},
		{http.StatusForbidden, 40300, ErrScopeDenied},
		{http.StatusNotFound, 40400, ErrResourceNotFound},
		{http.StatusTooManyRequests, 42900, ErrQuotaExceeded},
		{http.StatusServiceUnavailable, 50300, ErrDeviceTimeout},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(`{"code":` + strconv.Itoa(tc.code) + `,"message":"x"}`))
		}))
		client := New(server.URL, "admin-api", server.Client())
		err := client.Publish(context.Background(), "robot-1", "/cmd_vel_limited", json.RawMessage(`{}`))
		server.Close()
		if !errors.Is(err, tc.want) {
			t.Fatalf("code=%d 应映射为 %v，实际 %v", tc.code, tc.want, err)
		}
	}
}
