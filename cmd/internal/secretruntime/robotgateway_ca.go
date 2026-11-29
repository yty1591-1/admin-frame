package secretruntime

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/pkg/secretclient"
)

// RobotGatewayClientCASecretName 是设备证书信任根在密钥子域的键名。
//
// 该 CA 只用于验证隧道客户端证书，与平台自身的服务间 mTLS CA 分离：
// 设备证书由产线 / 现场签发，轮换节奏与服务网格完全不同。
const RobotGatewayClientCASecretName = "robotgateway.tunnel.client_ca"

// ResolveRobotGatewayClientCA 解析设备 CA 证书池。
//
// 返回值用于 tls.Config.ClientCAs；空池会让 tls.RequireAndVerifyClientCert
// 变成「拒绝一切客户端」，因此这里把空池当作错误而非降级。
func ResolveRobotGatewayClientCA(ctx context.Context, env string, client *secretclient.Client) (*x509.CertPool, error) {
	if client == nil || strings.TrimSpace(env) == "" {
		return nil, errors.New("secretruntime: robotgateway client CA requires secret client and env")
	}
	value, err := client.Resolve(ctx, strings.TrimSpace(env), "robotgateway", RobotGatewayClientCASecretName)
	if err != nil {
		return nil, fmt.Errorf("secretruntime: resolve %s: %w", RobotGatewayClientCASecretName, err)
	}
	pool, err := ParseCertPool([]byte(value))
	if err != nil {
		return nil, fmt.Errorf("secretruntime: parse %s: %w", RobotGatewayClientCASecretName, err)
	}
	return pool, nil
}

// ParseCertPool 把 PEM 证书串解析为证书池（支持多个 CA 证书拼接）。
func ParseCertPool(raw []byte) (*x509.CertPool, error) {
	pool := x509.NewCertPool()
	rest := raw
	added := 0
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("invalid certificate in pool: %w", err)
		}
		pool.AddCert(cert)
		added++
	}
	if added == 0 {
		return nil, errors.New("no CERTIFICATE block found")
	}
	return pool, nil
}
