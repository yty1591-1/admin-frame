package main

import (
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
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/tunnel"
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
