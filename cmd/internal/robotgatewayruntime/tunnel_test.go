package robotgatewayruntime

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

func TestAffinityRequiresDownwardIdentityWhenEnabled(t *testing.T) {
	t.Setenv(AffinityEnv, "on")
	t.Setenv("POD_NAME", "")
	t.Setenv("POD_IP", "")
	if _, err := buildSessionAffinity(memory.NewTunnelSessionRepository()); err == nil {
		t.Fatal("开启亲和必须有 downward API 身份")
	}
	t.Setenv("POD_NAME", "robot-tunnel-0")
	t.Setenv("POD_IP", "10.0.0.1")
	if _, err := buildSessionAffinity(memory.NewTunnelSessionRepository()); err != nil {
		t.Fatal(err)
	}
	t.Setenv(AffinityEnv, "invalid")
	if _, err := buildSessionAffinity(memory.NewTunnelSessionRepository()); err == nil {
		t.Fatal("非法开关不能静默关闭亲和")
	}
}

// testDeps 构造最小 platform.Deps：本地环境 + 无数据库（退回内存仓储）。
func testDeps(t *testing.T) *platform.Deps {
	t.Helper()
	return &platform.Deps{
		Config: &platformconfig.Config{Env: "local", Service: "test"},
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
		IDs:    stubIDs{},
	}
}

// stubIDs 提供稳定的十进制 ID，避免测试依赖雪花时钟。
type stubIDs struct{}

func (stubIDs) Next() (int64, error) { return 1001, nil }

func (stubIDs) NextString() (string, error) { return "1001", nil }

// testCertPool 生成一张自签 CA 并返回其证书池（同时返回 PEM 便于断言）。
func testCertPool(t *testing.T) (pool *x509.CertPool, pemBytes []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "robot-device-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	pool.AddCert(cert)
	return pool, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// testServerCertificate 生成一张自签服务端叶证书，满足 tls.Listen 对 Certificates 的要求。
func testServerCertificate(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "robot-tunnel-server"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

// 空 CA 池会让 tls.RequireAndVerifyClientCert 拒绝一切客户端，
// 属于「启动成功但永远连不上」，必须在装配期就失败。
func TestNewTunnelRequiresClientCA(t *testing.T) {
	serverCert := testServerCertificate(t)
	if _, _, err := newTunnelServer(memory.NewDeviceRepository(), memory.NewKeySetRepository(), memory.NewDeviceLedgerRepository(), memory.NewTunnelSessionRepository(),
		TunnelOptions{Enable: true, ServerCertificate: serverCert}); err == nil {
		t.Fatal("expected error for missing client CA")
	}
	if _, _, err := newTunnelServer(memory.NewDeviceRepository(), memory.NewKeySetRepository(), memory.NewDeviceLedgerRepository(), memory.NewTunnelSessionRepository(),
		TunnelOptions{Enable: true, ClientCA: x509.NewCertPool(), ServerCertificate: serverCert}); err == nil {
		t.Fatal("expected error for empty client CA pool")
	}
}

// 缺服务端证书时 tls.Listen 会拒绝绑定；必须在装配期失败，不能拖到 Listen。
func TestNewTunnelRequiresServerCertificate(t *testing.T) {
	pool, _ := testCertPool(t)
	if _, _, err := newTunnelServer(memory.NewDeviceRepository(), memory.NewKeySetRepository(), memory.NewDeviceLedgerRepository(), memory.NewTunnelSessionRepository(),
		TunnelOptions{Enable: true, ClientCA: pool}); err == nil {
		t.Fatal("expected error for missing server certificate")
	}
}

// NewTunnel 未显式启用时必须拒绝装配，避免「配了 CA 就顺手开了端口」。
func TestNewTunnelRequiresEnableFlag(t *testing.T) {
	deps := testDeps(t)
	pool, _ := testCertPool(t)
	if _, err := NewTunnel(deps, Options{Tunnel: TunnelOptions{
		ClientCA: pool, ServerCertificate: testServerCertificate(t),
	}}); err == nil {
		t.Fatal("expected error when Tunnel.Enable is false")
	}
}

// 装配成功即证明 mTLS 边界就位：NewServer 会校验
// ClientAuth=RequireAndVerifyClientCert 且协议不低于 TLS 1.3。
func TestNewTunnelAssemblesWithValidCA(t *testing.T) {
	deps := testDeps(t)
	pool, _ := testCertPool(t)

	rt, err := NewTunnel(deps, Options{Tunnel: TunnelOptions{
		Enable: true, ClientCA: pool, ServerCertificate: testServerCertificate(t),
	}})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rt == nil || rt.Tunnel == nil || rt.Sessions == nil {
		t.Fatal("隧道运行时装配不完整")
	}
	if rt.Tokens != nil {
		t.Fatal("隧道运行时不应装配 token 签发（不得持有签名私钥）")
	}
	if rt.DeviceAdmin == nil || rt.KeyAdmin == nil {
		t.Fatal("隧道运行时仍应提供设备与公钥用例")
	}
}
