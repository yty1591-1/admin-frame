package secretruntime

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeTestCA 生成一张自签 CA 证书并写入 dir，返回文件路径。
//
// 刻意现场生成而不是读仓库里的证书：单测不应依赖 var/ 目录或被 gitignore
// 的本地文件，否则换一台机器就红。
func writeTestCA(t *testing.T, dir string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "device-ca-test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("签发自签证书失败: %v", err)
	}
	path := filepath.Join(dir, "device-ca.crt")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatalf("写证书失败: %v", err)
	}
	return path
}

// 设了文件来源时不应再要求 secret client：这是演练 / 单机部署能起隧道的前提。
func TestResolveClientCAFromFile(t *testing.T) {
	path := writeTestCA(t, t.TempDir())
	t.Setenv(RobotTunnelClientCAFileEnv, path)

	pool, err := ResolveRobotGatewayClientCA(context.Background(), "prod", nil)
	if err != nil {
		t.Fatalf("文件来源应成功: %v", err)
	}
	// ParseCertPool 在没有任何 CERTIFICATE 块时就会返回错误，因此这里
	// 只要 err 为 nil，池里必定已有证书；不再用已废弃的 Subjects() 复查。
	if pool == nil {
		t.Fatal("证书池不应为 nil")
	}
}

func TestResolveClientCAFileMissing(t *testing.T) {
	t.Setenv(RobotTunnelClientCAFileEnv, filepath.Join(t.TempDir(), "absent.crt"))
	_, err := ResolveRobotGatewayClientCA(context.Background(), "prod", nil)
	if err == nil {
		t.Fatal("文件缺失应报错")
	}
	if !strings.Contains(err.Error(), "read") {
		t.Fatalf("错误应指明读取失败: %v", err)
	}
}

// 文件存在但不是证书：必须报解析错误，不能返回空池当作可用。
func TestResolveClientCAFileWithoutCertificate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "garbage.pem")
	if err := os.WriteFile(path, []byte("not a certificate\n"), 0o600); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}
	t.Setenv(RobotTunnelClientCAFileEnv, path)
	if _, err := ResolveRobotGatewayClientCA(context.Background(), "prod", nil); err == nil {
		t.Fatal("无 CERTIFICATE 块应报错")
	}
}

// 未配文件且没有 secret client：保持原有报错，语义不变。
func TestResolveClientCARequiresClientWithoutFile(t *testing.T) {
	t.Setenv(RobotTunnelClientCAFileEnv, "")
	if _, err := ResolveRobotGatewayClientCA(context.Background(), "prod", nil); err == nil {
		t.Fatal("既无文件也无 secret client 应报错")
	}
}
