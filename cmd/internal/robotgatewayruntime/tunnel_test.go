package robotgatewayruntime

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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
func testCertPool(t *testing.T) (*x509.CertPool, []byte) {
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
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	return pool, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// 空 CA 池会让 tls.RequireAndVerifyClientCert 拒绝一切客户端，
// 属于「启动成功但永远连不上」，必须在装配期就失败。
func TestNewTunnelRequiresClientCA(t *testing.T) {
	if _, _, err := newTunnelServer(memory.NewDeviceRepository(), memory.NewKeySetRepository(), TunnelOptions{Enable: true}); err == nil {
		t.Fatal("expected error for missing client CA")
	}
	if _, _, err := newTunnelServer(memory.NewDeviceRepository(), memory.NewKeySetRepository(),
		TunnelOptions{Enable: true, ClientCA: x509.NewCertPool()}); err == nil {
		t.Fatal("expected error for empty client CA pool")
	}
}

// NewTunnel 未显式启用时必须拒绝装配，避免「配了 CA 就顺手开了端口」。
func TestNewTunnelRequiresEnableFlag(t *testing.T) {
	deps := testDeps(t)
	pool, _ := testCertPool(t)
	if _, err := NewTunnel(deps, Options{Tunnel: TunnelOptions{ClientCA: pool}}); err == nil {
		t.Fatal("expected error when Tunnel.Enable is false")
	}
}

// 装配成功即证明 mTLS 边界就位：NewServer 会校验
// ClientAuth=RequireAndVerifyClientCert 且协议不低于 TLS 1.3。
func TestNewTunnelAssemblesWithValidCA(t *testing.T) {
	deps := testDeps(t)
	pool, _ := testCertPool(t)

	rt, err := NewTunnel(deps, Options{Tunnel: TunnelOptions{Enable: true, ClientCA: pool}})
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
