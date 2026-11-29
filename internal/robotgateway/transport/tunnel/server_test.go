package tunnel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

func TestNewServerRequiresVerifiedMutualTLS(t *testing.T) {
	if _, err := NewServer(Options{}); err == nil {
		t.Fatal("expected TLS dependency rejection")
	}
	cfg := &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: x509.NewCertPool()}
	if _, err := NewServer(Options{TLSConfig: cfg}); err == nil {
		t.Fatal("expected dependencies rejection")
	}
}

// TestListenFailsWhenAddressInUse 覆盖 RT-02：绑定失败必须同步返回错误。
func TestListenFailsWhenAddressInUse(t *testing.T) {
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	defer func() { _ = occupied.Close() }()

	server := mustTestServer(t)
	_, err = server.Listen(occupied.Addr().String())
	if err == nil {
		t.Fatal("expected listen error when address is already in use")
	}
}

// TestServeReturnsNilOnContextCancel 覆盖 RT-02：ctx 取消后 Serve 返回 nil。
func TestServeReturnsNilOnContextCancel(t *testing.T) {
	server := mustTestServer(t)
	listener, err := server.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer func() { _ = listener.Close() }()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, listener) }()

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve after cancel: %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return after context cancel")
	}
}

// TestListenAndServeReturnsNilOnContextCancel 保持薄封装的历史语义。
func TestListenAndServeReturnsNilOnContextCancel(t *testing.T) {
	server := mustTestServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe(ctx, "127.0.0.1:0") }()
	// 给 Listen 一点时间完成绑定，再取消。
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListenAndServe after cancel: %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ListenAndServe did not return after context cancel")
	}
}

func mustTestServer(t *testing.T) *Server {
	t.Helper()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "tunnel-test-ca"},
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
		Subject:      pkix.Name{CommonName: "tunnel-test-server"},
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
	serverCert := tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}

	devices := memory.NewDeviceRepository()
	keys := memory.NewKeySetRepository()
	authenticator, err := app.NewTunnelAuthenticator(devices)
	if err != nil {
		t.Fatal(err)
	}
	sessions := app.NewTunnelSessionRegistry()
	provisioner, err := app.NewKeySetProvisioner(devices, keys, sessions)
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(Options{
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{serverCert},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    pool,
			MinVersion:   tls.VersionTLS13,
		},
		Authenticator: authenticator,
		Provisioner:   provisioner,
		Sessions:      sessions,
	})
	if err != nil {
		t.Fatal(err)
	}
	return server
}
