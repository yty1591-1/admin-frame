package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"log/slog"
	"math/big"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/cmd/internal/robotgatewayruntime"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	robotgatewayconfig "github.com/admin-frame/admin-frame/internal/robotgateway/config"
	rgobs "github.com/admin-frame/admin-frame/internal/robotgateway/observability"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/tunnel"
	"github.com/admin-frame/admin-frame/pkg/secretclient"
)

// TestListenTunnelFailsWhenAddressInUse 覆盖 RT-02 集成验收：
// 先占住端口再 Listen，必须返回错误而不是「启动成功」。
func TestListenTunnelFailsWhenAddressInUse(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy: %v", err)
	}
	defer func() { _ = occupied.Close() }()

	server := newTestTunnelServer(t)

	listener, err := listenTunnelForTest(server, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("first listen: %v", err)
	}
	defer func() { _ = listener.Close() }()

	_, err = listenTunnelForTest(server, listener.Addr().String())
	if err == nil {
		t.Fatal("expected listen error when address is already in use")
	}
	t.Logf("same-addr listen error: %v", err)

	_, err = listenTunnelForTest(server, occupied.Addr().String())
	if err == nil {
		t.Fatal("expected listen error against occupied external port")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "bind") &&
		!strings.Contains(strings.ToLower(err.Error()), "in use") &&
		!strings.Contains(err.Error(), "Only one usage") &&
		!strings.Contains(strings.ToLower(err.Error()), "address already") {
		t.Logf("occupied-port listen error (platform-specific text ok): %v", err)
	}
}

// TestAssembleTunnelFailsWithoutSecrets 覆盖缺密钥子域 / 服务端证书时的启动失败。
func TestAssembleTunnelFailsWithoutSecrets(t *testing.T) {
	t.Setenv("CONFIG_API_URL", "")
	t.Setenv("CONFIG_SERVICE_IDENTITY", "")
	t.Setenv("ROBOT_TUNNEL_TLS_CERT", "")
	t.Setenv("ROBOT_TUNNEL_TLS_KEY", "")
	deps := &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: serviceName, DB: platformconfig.DBConfig{Driver: "memory"}},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
	_, err := assembleTunnel(deps, robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: "127.0.0.1:0"},
	})
	if err == nil {
		t.Fatal("expected assemble failure without secrets")
	}
}

func TestAssembleTunnelRejectsNilDeps(t *testing.T) {
	_, err := assembleTunnel(nil, robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: "127.0.0.1:0"},
	})
	if err == nil {
		t.Fatal("expected error for nil deps")
	}
}

func TestAssembleTunnelRejectsEmptyListenAddr(t *testing.T) {
	deps := &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: serviceName},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
	_, err := assembleTunnel(deps, robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: " "},
	})
	if err == nil {
		t.Fatal("expected ValidateTunnel failure for empty listen addr")
	}
}

// TestAssembleTunnelSuccess 用自签 PKI 桩覆盖完整装配与 Listen 成功路径。
func TestAssembleTunnelSuccess(t *testing.T) {
	restore := stubTunnelSecrets(t)
	defer restore()

	deps := &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: serviceName, DB: platformconfig.DBConfig{Driver: "memory"}},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
	handle, err := assembleTunnel(deps, robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: "127.0.0.1:0"},
	})
	if err != nil {
		t.Fatalf("assembleTunnel: %v", err)
	}
	defer func() { _ = handle.Listener.Close() }()
	if handle.Server == nil || handle.Listener == nil || handle.Ready == nil {
		t.Fatal("handle incomplete")
	}
	if !handle.Ready.Ready() {
		t.Fatal("ready must be true after successful listen")
	}
	if handle.Addr == "" {
		t.Fatal("addr must be set")
	}
}

func TestAssembleTunnelFailsOnBadServerCert(t *testing.T) {
	restore := stubTunnelSecrets(t)
	defer restore()
	resolveServerCert = func() (tls.Certificate, error) {
		return tls.Certificate{}, context.Canceled
	}

	deps := &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: serviceName},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
	_, err := assembleTunnel(deps, robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: "127.0.0.1:0"},
	})
	if err == nil {
		t.Fatal("expected server cert failure")
	}
	if !strings.Contains(err.Error(), "server cert") {
		t.Fatalf("err = %v, want server cert hint", err)
	}
}

func TestAssembleTunnelFailsOnBadClientCA(t *testing.T) {
	restore := stubTunnelSecrets(t)
	defer restore()
	resolveClientCA = func(context.Context, string, *secretclient.Client) (*x509.CertPool, error) {
		return nil, context.Canceled
	}

	deps := &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: serviceName},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
	_, err := assembleTunnel(deps, robotgatewayconfig.Config{
		Tunnel: robotgatewayconfig.TunnelConfig{Enabled: true, ListenAddr: "127.0.0.1:0"},
	})
	if err == nil {
		t.Fatal("expected client CA failure")
	}
	if !strings.Contains(err.Error(), "client CA") {
		t.Fatalf("err = %v, want client CA hint", err)
	}
}

// TestServeTunnelReturnsNilOnCancel 覆盖 accept 循环在 ctx 取消后退出。
func TestServeTunnelReturnsNilOnCancel(t *testing.T) {
	server := newTestTunnelServer(t)
	listener, err := listenTunnelForTest(server, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ready := &tunnelReady{}
	ready.Set(true)
	handle := &tunnelHandle{Server: server, Listener: listener, Ready: ready, Addr: listener.Addr().String()}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serveTunnel(ctx, handle) }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serveTunnel after cancel: %v", err)
		}
		if ready.Ready() {
			t.Fatal("ready flag must clear after serve returns")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serveTunnel did not return after cancel")
	}
}

func TestServeTunnelRejectsIncompleteHandle(t *testing.T) {
	if err := serveTunnel(context.Background(), nil); err == nil {
		t.Fatal("expected error for nil handle")
	}
	if err := serveTunnel(context.Background(), &tunnelHandle{}); err == nil {
		t.Fatal("expected error for incomplete handle")
	}
}

func TestRefreshTunnelSessionMetricsExits(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		refreshTunnelSessionMetrics(ctx, (*rgobs.TunnelMetrics)(nil), nil)
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh did not exit")
	}
}

func TestTunnelReadyNilSafe(t *testing.T) {
	var ready *tunnelReady
	if ready.Ready() {
		t.Fatal("nil ready must report false")
	}
}

func newTestTunnelServer(t *testing.T) *tunnel.Server {
	t.Helper()
	pool, serverCert := testTunnelPKI(t)
	deps := &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: serviceName, DB: platformconfig.DBConfig{Driver: "memory"}},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
	rt, err := robotgatewayruntime.NewTunnel(deps, robotgatewayruntime.Options{
		Tunnel: robotgatewayruntime.TunnelOptions{
			Enable: true, ClientCA: pool, ServerCertificate: serverCert,
		},
	})
	if err != nil {
		t.Fatalf("NewTunnel: %v", err)
	}
	return rt.Tunnel
}

type stubIDs struct{}

func (stubIDs) Next() (int64, error) { return 1001, nil }

func (stubIDs) NextString() (string, error) { return "1001", nil }

func stubTunnelSecrets(t *testing.T) func() {
	t.Helper()
	pool, serverCert := testTunnelPKI(t)
	prevNew := newSecretClient
	prevCA := resolveClientCA
	prevCert := resolveServerCert
	newSecretClient = func() (*secretclient.Client, error) {
		return secretclient.New(secretclient.Config{
			BaseURL: "http://127.0.0.1:1", ServiceIdentity: "robot-tunnel-test",
		})
	}
	resolveClientCA = func(context.Context, string, *secretclient.Client) (*x509.CertPool, error) {
		return pool, nil
	}
	resolveServerCert = func() (tls.Certificate, error) { return serverCert, nil }
	return func() {
		newSecretClient = prevNew
		resolveClientCA = prevCA
		resolveServerCert = prevCert
	}
}

func testTunnelPKI(t *testing.T) (*x509.CertPool, tls.Certificate) {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "robot-tunnel-test-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(caCert)

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "robot-tunnel-server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return pool, tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
}
