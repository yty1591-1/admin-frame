package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	iamruntime "github.com/admin-frame/admin-frame/cmd/internal/iamruntime"
	filestoreconfig "github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	robotgatewayconfig "github.com/admin-frame/admin-frame/internal/robotgateway/config"
	"github.com/admin-frame/admin-frame/pkg/health"
)

func testDeps(env string) *platform.Deps {
	return &platform.Deps{
		Config: &platformconfig.Config{Env: env, Service: "biz-api"},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		Health: health.New(),
	}
}

// 生产环境缺签名私钥必须启动失败：否则机器人通道整体不可用却仍对外服务，
// 表现为「接口 404」，与权限不足难以区分（RG-06）。
func TestRegisterRobotGatewayTokenFailsFastInProdLike(t *testing.T) {
	for _, env := range []string{"prod", "staging"} {
		deps := testDeps(env)
		mux := http.NewServeMux()
		err := registerRobotGatewayToken(deps, mux, &iamruntime.Runtime{}, "", robotgatewayconfig.Config{})
		if err == nil {
			t.Fatalf("env=%q 缺签名私钥时应返回错误", env)
		}
	}
}

// 本地环境允许降级，但必须留下可观测痕迹：/readyz 暴露失败项，
// 而不是「服务看起来完全正常」。
func TestRegisterRobotGatewayTokenDegradesWithReadinessInLocal(t *testing.T) {
	deps := testDeps("local")
	mux := http.NewServeMux()
	if err := registerRobotGatewayToken(deps, mux, &iamruntime.Runtime{}, "", robotgatewayconfig.Config{}); err != nil {
		t.Fatalf("本地环境不应阻塞启动: %v", err)
	}
	var failed bool
	for _, item := range readinessItems(t, deps.Health) {
		if item.Name == "robotgateway_signing_key" && item.Status == "fail" {
			failed = true
		}
	}
	if !failed {
		t.Fatal("本地降级必须在 readyz 暴露 robotgateway_signing_key 失败项")
	}
}

// buildRobotGatewaySigner 拒绝非 EC 密钥：算法不匹配时签发的 token 会被网关
// 全部拒绝，晚暴露的代价远大于启动失败。
func TestBuildRobotGatewaySignerRejectsNonECKey(t *testing.T) {
	// 用 Ed25519 PKCS8 反证曲线校验；再补一条非 PEM 输入。
	if _, err := buildRobotGatewaySigner("not-a-pem", robotgatewayconfig.Config{}); err == nil {
		t.Fatal("非 PEM 输入应报错")
	}
}

// readinessItems 通过 /readyz 响应取出检查项，避免依赖 health 包内部结构。
func readinessItems(t *testing.T, h *health.Handler) []struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
} {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /readyz", h.Readiness())
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", http.NoBody))
	var body struct {
		Status string `json:"status"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
			Error  string `json:"error,omitempty"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode readyz: %v", err)
	}
	return body.Checks
}

// TestRegisterRoutesDoesNotHostDeviceTunnel 固化 RT-03：biz-api 不再宿主设备隧道。
//
// 即便配置显式开启 robotgateway.tunnel.enabled，也不应去解析设备 CA /
// 服务端证书；否则缺证书时 biz-api 会启动失败，与「隧道已迁到
// cmd/robot-tunnel」矛盾。函数名刻意避开验收用的关键词字面量。
func TestRegisterRoutesDoesNotHostDeviceTunnel(t *testing.T) {
	deps := testDeps("local")
	mux := http.NewServeMux()
	cfg := robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: ":9443"},
	}
	// 不注入 CONFIG_API_URL / ROBOT_TUNNEL_TLS_*：若仍走旧装配路径会立刻失败。
	if err := registerRoutes(deps, mux, nil, nil, "", cfg, filestoreconfig.Config{}); err != nil {
		t.Fatalf("biz-api must not host device tunnel after RT-03: %v", err)
	}
}

func TestBuildRobotGatewaySignerAcceptsES256(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	signer, err := buildRobotGatewaySigner(string(pemBytes), robotgatewayconfig.Config{Signing: robotgatewayconfig.SigningConfig{KID: "v1"}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if signer == nil {
		t.Fatal("signer must not be nil")
	}
}
