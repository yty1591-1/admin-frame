package robottunnelclient

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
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
	if decoded, err := hex.DecodeString(gotIdem); err != nil || len(decoded) != 16 {
		t.Fatalf("幂等键应为随机 128 位 token: %q", gotIdem)
	}
}

func TestDisconnectSessionReturnsResult(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"robot_id":"robot-1","result":"sent"}}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	result, err := client.DisconnectSession(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("踢线失败: %v", err)
	}
	if result != "sent" {
		t.Fatalf("result=%q", result)
	}
	if gotPath != "/internal/v1/robots/robot-1/session:disconnect" {
		t.Fatalf("路径错误: %s", gotPath)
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

func TestSubscriptionLeaseRequestsCarryOwnerAndTTL(t *testing.T) {
	var calls []struct {
		method string
		path   string
		body   string
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		calls = append(calls, struct {
			method string
			path   string
			body   string
		}{r.Method, r.URL.Path, string(body)})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	owner := strings.Repeat("a", 64)
	if err := client.AcquireSubscriptionLease(context.Background(), "robot-1", "/battery_state", owner, 500, 20*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := client.ReleaseSubscriptionLease(context.Background(), "robot-1", "/battery_state", owner); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || calls[0].path != "/internal/v1/robots/robot-1/subscriptions:acquire" || calls[1].path != "/internal/v1/robots/robot-1/subscriptions:release" {
		t.Fatalf("lease calls=%+v", calls)
	}
	if !strings.Contains(calls[0].body, `"owner_id":"`+owner+`"`) || !strings.Contains(calls[0].body, `"ttl_seconds":20`) {
		t.Fatalf("acquire body=%s", calls[0].body)
	}
}

func TestCallServiceUsesCallerIdempotencyKey(t *testing.T) {
	// 可读测试向量，避免十六进制字面量触发 gitleaks generic-api-key。
	const key = "idempotency-test-key-01"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Idempotency-Key"); got != key {
			t.Errorf("idempotency key=%q want %q", got, key)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer server.Close()
	client := New(server.URL, "admin-api", server.Client())
	if err := client.CallServiceWithIdempotencyKey(context.Background(), "robot-1", "/stop", nil, key); err != nil {
		t.Fatal(err)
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

// 地址拼装是纯函数：DNS 在前、IP 在后，缺一不可时返回空。
func TestAffinityBases(t *testing.T) {
	cases := []struct {
		name       string
		pod, podIP string
		host, port string
		want       []string
	}{
		{"both", "robot-tunnel-1", "10.0.0.7", "tunnel-headless.af.svc", "8091",
			[]string{"http://robot-tunnel-1.tunnel-headless.af.svc:8091", "http://10.0.0.7:8091"}},
		{"no ip", "robot-tunnel-1", "", "tunnel-headless.af.svc", "8091",
			[]string{"http://robot-tunnel-1.tunnel-headless.af.svc:8091"}},
		{"no pod", "", "10.0.0.7", "tunnel-headless.af.svc", "8091",
			[]string{"http://10.0.0.7:8091"}},
		{"nothing", "", "", "tunnel-headless.af.svc", "8091", nil},
	}
	for _, tc := range cases {
		got := affinityBases(tc.pod, tc.podIP, tc.host, tc.port)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: 期望 %v，实际 %v", tc.name, tc.want, got)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s: 第 %d 项期望 %s，实际 %s", tc.name, i, tc.want[i], got[i])
			}
		}
	}
}

// countingClientMetrics 记录 pod 不可达次数。
type countingClientMetrics struct {
	mu          sync.Mutex
	unreachable int
}

func (m *countingClientMetrics) ObserveAffinityPodUnreachable() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unreachable++
}

func (m *countingClientMetrics) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.unreachable
}

// 两跳：先查 /route，再直连 pod（DNS 不可用时回退 pod_ip）。
func TestAffinityFallsBackToPodIP(t *testing.T) {
	var routeCalls int
	pod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/robots/robot-1/publish" {
			t.Errorf("业务请求路径错误: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer pod.Close()
	podPort := pod.URL[strings.LastIndex(pod.URL, ":")+1:]

	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		routeCalls++
		if r.URL.Path != "/internal/v1/robots/robot-1/route" {
			t.Errorf("应先查路由: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{"robot_id":"robot-1","pod":"robot-tunnel-1","pod_ip":"127.0.0.1"}}`))
	}))
	defer registry.Close()

	client := New(registry.URL, "admin-api", dnsFailureClient()).
		WithAffinity("unresolved.invalid", podPort)
	if err := client.Publish(context.Background(), "robot-1", "/cmd_vel_limited", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("回退 pod_ip 后应成功: %v", err)
	}
	if routeCalls != 1 {
		t.Fatalf("应只查一次路由，实际 %d", routeCalls)
	}
}

// 命中但连不上：ErrAffinityUnreachable，且计 pod 不可达。
func TestAffinityUnreachable(t *testing.T) {
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close() // 端口关闭，连接必然失败
	deadPort := deadURL[strings.LastIndex(deadURL, ":")+1:]

	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{"pod":"robot-tunnel-9","pod_ip":"127.0.0.1"}}`))
	}))
	defer registry.Close()

	metrics := &countingClientMetrics{}
	client := New(registry.URL, "admin-api", dnsFailureClient()).
		WithAffinity("unresolved.invalid", deadPort).
		WithMetrics(metrics)
	err := client.Publish(context.Background(), "robot-1", "/cmd_vel_limited", json.RawMessage(`{}`))
	if !errors.Is(err, ErrAffinityUnreachable) {
		t.Fatalf("期望 ErrAffinityUnreachable，实际 %v", err)
	}
	if metrics.count() != 1 {
		t.Fatalf("应计一次 pod 不可达，实际 %d", metrics.count())
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 40900 || apiErr.Message != "affinity_unreachable" || apiErr.SessionUnavailable() {
		t.Fatalf("亲和故障必须结构化且不能误判设备离线: %v", err)
	}
	var requestErr *RequestError
	if !errors.As(err, &requestErr) || !requestErr.BeforeSend {
		t.Fatalf("必须保留连接失败原因: %v", err)
	}
}

// 注册表故障（50300）不能被当成设备离线，也不能静默降级成直连。
func TestRouteRegistryUnavailable(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"code":50300,"message":"robot tunnel session registry unavailable"}`))
	}))
	defer registry.Close()

	client := New(registry.URL, "admin-api", registry.Client()).WithAffinity("tunnel-headless.af.svc", "8091")
	err := client.Publish(context.Background(), "robot-1", "/x", json.RawMessage(`{}`))
	if !errors.Is(err, ErrRegistryUnavailable) {
		t.Fatalf("期望 ErrRegistryUnavailable，实际 %v", err)
	}
	if errors.Is(err, ErrSessionUnavailable) || errors.Is(err, ErrDeviceTimeout) {
		t.Fatal("不能映射成设备离线或设备超时")
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 50300 || apiErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("注册表错误应保留结构化码: %v", err)
	}
}

// 路由未命中（40900）沿用「设备离线」语义。
func TestRouteMissMapsSessionUnavailable(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte(`{"code":40900,"message":"robot tunnel session not found in registry"}`))
	}))
	defer registry.Close()

	client := New(registry.URL, "admin-api", registry.Client()).WithAffinity("tunnel-headless.af.svc", "8091")
	err := client.Publish(context.Background(), "robot-1", "/x", json.RawMessage(`{}`))
	if !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("期望 ErrSessionUnavailable，实际 %v", err)
	}
}

// 亲和关闭时不查注册表（部署未扩容时的零开销路径）。
func TestAffinityOffSkipsRouteLookup(t *testing.T) {
	var routeCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/route") {
			routeCalls++
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"code":0,"data":{}}`))
	}))
	defer server.Close()

	client := New(server.URL, "admin-api", server.Client())
	if client.AffinityEnabled() {
		t.Fatal("未配置 headless 时不应启用两跳")
	}
	if err := client.Publish(context.Background(), "robot-1", "/x", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if routeCalls != 0 {
		t.Fatalf("不应查路由，实际 %d 次", routeCalls)
	}
}

func TestAffinityConnectionFailureFallsBackOnce(t *testing.T) {
	var attempts []string
	var keys []string
	pod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(http.StatusOK)
	}))
	defer pod.Close()
	_, port, _ := net.SplitHostPort(pod.Listener.Addr().String())
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"code":0,"data":{"pod":"tunnel-0","pod_ip":"127.0.0.1"}}`))
	}))
	defer registry.Close()
	transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if strings.HasPrefix(address, "tunnel-0.") {
			attempts = append(attempts, "dns-name")
			return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("connection refused")}
		}
		if address == pod.Listener.Addr().String() {
			attempts = append(attempts, "pod-ip")
		}
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	client := New(registry.URL, "admin", &http.Client{Transport: transport, Timeout: time.Second}).WithAffinity("headless.svc", port)
	if err := client.Publish(context.Background(), "robot-1", "/cmd", json.RawMessage(`{}`)); err != nil {
		t.Fatal(err)
	}
	if strings.Join(attempts, ",") != "dns-name,pod-ip" || len(keys) != 1 || keys[0] == "" {
		t.Fatalf("建连失败应只向 IP 发送一次业务请求: attempts=%v keys=%v", attempts, keys)
	}
}

// 显式模拟 DNS 故障，不依赖本机 DNS、代理或网络等待。
func dnsFailureClient() *http.Client {
	return &http.Client{Timeout: time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			if strings.Contains(address, "unresolved.invalid") {
				return nil, &net.DNSError{Err: "no such host", Name: address, IsNotFound: true}
			}
			return (&net.Dialer{}).DialContext(ctx, network, address)
		},
	}}
}

func TestPublishLogicalRequestsHaveUniqueKeys(t *testing.T) {
	var keys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		keys = append(keys, r.Header.Get("Idempotency-Key"))
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	client := New(server.URL, "admin-api", server.Client())
	for _, msg := range []string{`{"x":1}`, `{"x":2}`, `{"x":2}`} {
		if err := client.Publish(context.Background(), "robot-1", "/cmd", json.RawMessage(msg)); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for _, key := range keys {
		if key == "" || seen[key] {
			t.Fatalf("不同逻辑请求不得复用幂等键: %v", keys)
		}
		seen[key] = true
	}
}

func TestAffinityDoesNotReplayUnknownOutcome(t *testing.T) {
	for _, failure := range []string{"disconnect", "body", "timeout"} {
		t.Run(failure, func(t *testing.T) {
			var calls atomic.Int32
			pod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.ReadAll(r.Body)
				switch failure {
				case "disconnect":
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					_ = conn.Close()
				case "body":
					w.Header().Set("Content-Length", "100")
					_, _ = w.Write([]byte(`{"code":0}`))
				case "timeout":
					<-r.Context().Done()
				}
			}))
			defer pod.Close()
			_, port, _ := net.SplitHostPort(pod.Listener.Addr().String())
			registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(`{"code":0,"data":{"pod":"tunnel-0","pod_ip":"127.0.0.1"}}`))
			}))
			defer registry.Close()
			transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if strings.HasPrefix(address, "tunnel-0.") {
					address = pod.Listener.Addr().String()
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}}
			metrics := &countingClientMetrics{}
			client := New(registry.URL, "admin-api", &http.Client{Transport: transport, Timeout: 100 * time.Millisecond}).
				WithAffinity("headless.svc", port).WithMetrics(metrics)
			err := client.Publish(context.Background(), "robot-1", "/cmd", json.RawMessage(`{}`))
			if !errors.Is(err, ErrOutcomeUnknown) || errors.Is(err, ErrAffinityUnreachable) {
				t.Fatalf("发送后失败必须表示结果未知: %v", err)
			}
			if calls.Load() != 1 {
				t.Fatalf("业务请求被重发: %d", calls.Load())
			}
			if metrics.count() != 0 {
				t.Fatal("结果未知不能计为未建立连接")
			}
		})
	}
}

func TestClientRejectsRedirectWithoutLeakingIdentity(t *testing.T) {
	var leaked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		leaked.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	shared := server.Client()
	client := New(server.URL, "sensitive-service", shared)
	if err := client.Publish(context.Background(), "robot-1", "/cmd", json.RawMessage(`{}`)); err == nil {
		t.Fatal("redirect 应返回业务失败")
	}
	if leaked.Load() != 0 {
		t.Fatal("不得跟随 redirect 转发身份")
	}
	if shared.CheckRedirect != nil {
		t.Fatal("不能修改调用方共享 Client")
	}
}

func TestAffinityRejectsInvalidAddresses(t *testing.T) {
	for _, tc := range []struct{ pod, ip string }{
		{"pod@attacker", "127.0.0.1"}, {"pod/../evil", ""}, {"pod:80", ""},
		{"pod?x", ""}, {"pod", "127.0.0.1:9000"}, {"pod", "attacker.example"},
		{"pod", "127.0.0.1/path"}, {"", ""},
	} {
		t.Run(tc.pod+tc.ip, func(t *testing.T) {
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if !strings.HasSuffix(r.URL.Path, "/route") {
					t.Error("非法路由不能发业务请求")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"pod": tc.pod, "pod_ip": tc.ip}})
			}))
			defer server.Close()
			client := New(server.URL, "admin", server.Client()).WithAffinity("headless.svc", "8091")
			if err := client.RevokeKeys(context.Background(), "robot-1"); !errors.Is(err, ErrInvalidRoute) {
				t.Fatalf("应拒绝不可信地址: %v", err)
			}
			if calls != 1 {
				t.Fatalf("只应查询路由一次: %d", calls)
			}
		})
	}
	for _, tc := range []struct{ host, port string }{
		{"", "8091"}, {"http://headless", "8091"}, {"headless@evil", "8091"},
		{"headless", "0"}, {"headless", "65536"}, {"headless", "80/path"},
	} {
		client := New("http://127.0.0.1:1", "admin", nil).WithAffinity(tc.host, tc.port)
		if err := client.RevokeKeys(context.Background(), "robot-1"); !errors.Is(err, ErrInvalidConfiguration) {
			t.Fatalf("配置 %q %q 必须请求前失败: %v", tc.host, tc.port, err)
		}
	}
	ipv6 := affinityBases("pod", "::1", "headless.svc", "8091")
	if len(ipv6) != 2 || ipv6[1] != "http://[::1]:8091" {
		t.Fatalf("IPv6 地址错误: %v", ipv6)
	}
}

func TestAffinityOnMissingHeadlessDoesNotDegrade(t *testing.T) {
	t.Setenv(URLEnv, "http://127.0.0.1:1")
	t.Setenv(AffinityEnv, "on")
	t.Setenv(HeadlessEnv, "")
	t.Setenv(PortEnv, "")
	client := NewFromEnv("admin")
	if !client.AffinityEnabled() {
		t.Fatal("开关不能因配置缺失被关闭")
	}
	if err := client.RevokeKeys(context.Background(), "robot-1"); !errors.Is(err, ErrInvalidConfiguration) {
		t.Fatalf("缺 headless 必须明确不可用: %v", err)
	}
}

func TestAllMethodsUseAffinity(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			var routes, direct, podCalls int
			pod := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				podCalls++
				if host, _, err := net.SplitHostPort(r.Host); err != nil || host != "tunnel-0.headless.svc" {
					t.Errorf("请求目标不为 pod DNS: %s", r.Host)
				}
				_, _ = w.Write([]byte(`{"code":0,"data":{"samples":[],"robot_id":"robot-1","pod":"tunnel-0","routable":true}}`))
			}))
			defer pod.Close()
			_, port, _ := net.SplitHostPort(pod.Listener.Addr().String())
			registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/route") {
					routes++
					_, _ = w.Write([]byte(`{"code":0,"data":{"pod":"tunnel-0","pod_ip":"127.0.0.1"}}`))
					return
				}
				direct++
				_, _ = w.Write([]byte(`{"code":0,"data":{"samples":[]}}`))
			}))
			defer registry.Close()
			transport := &http.Transport{DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
				if strings.HasPrefix(address, "tunnel-0.") {
					address = pod.Listener.Addr().String()
				}
				return (&net.Dialer{}).DialContext(ctx, network, address)
			}}
			client := New(registry.URL, "admin", &http.Client{Transport: transport, Timeout: time.Second})
			if enabled {
				client.WithAffinity("headless.svc", port)
			}
			ctx := context.Background()
			calls := []func() error{
				func() error { return client.RevokeKeys(ctx, "robot-1") },
				func() error { return client.ProvisionKeys(ctx, "robot-1") },
				func() error { return client.Subscribe(ctx, "robot-1", "/topic", 0) },
				func() error { return client.Unsubscribe(ctx, "robot-1", "/topic") },
				func() error { return client.Publish(ctx, "robot-1", "/cmd", json.RawMessage(`{}`)) },
				func() error { return client.CallService(ctx, "robot-1", "/svc", nil) },
				func() error { _, err := client.Telemetry(ctx, "robot-1", nil); return err },
				func() error { _, err := client.Session(ctx, "robot-1"); return err },
			}
			for _, call := range calls {
				if err := call(); err != nil {
					t.Fatal(err)
				}
			}
			if enabled && (routes != len(calls) || podCalls != len(calls) || direct != 0) {
				t.Fatalf("两跳不完整: route=%d pod=%d direct=%d", routes, podCalls, direct)
			}
			if !enabled && (routes != 0 || podCalls != 0 || direct != len(calls)) {
				t.Fatalf("off 不应查路由: route=%d pod=%d direct=%d", routes, podCalls, direct)
			}
		})
	}
}
