package secretruntime

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/admin-frame/admin-frame/pkg/secretclient"
)

// RobotGatewayClientCASecretName 是设备证书信任根在密钥子域的键名。
//
// 该 CA 只用于验证隧道客户端证书，与平台自身的服务间 mTLS CA 分离：
// 设备证书由产线 / 现场签发，轮换节奏与服务网格完全不同。
const RobotGatewayClientCASecretName = "robotgateway.tunnel.client_ca"

// RobotTunnelClientCAFileEnv 指向已挂载的设备 CA 证书文件（PEM）。
//
// 为什么除了密钥子域还要支持文件：设备 CA 是运维/现场提供的证书内容，
// 在很多部署里由 Secret 直接挂载成文件（K8s 的常规做法），而密钥子域需要
// 先有人把它录进去——两者都要求「显式提供 CA」，不存在跳过校验的路径。
// 设了该变量即优先生效，文件缺失或解析不出证书都按启动失败处理。
const RobotTunnelClientCAFileEnv = "ROBOT_TUNNEL_CLIENT_CA_FILE"

// ResolveRobotGatewayClientCA 解析设备 CA 证书池。
//
// 返回值用于 tls.Config.ClientCAs；空池会让 tls.RequireAndVerifyClientCert
// 变成「拒绝一切客户端」，因此这里把空池当作错误而非降级。
//
// 来源优先级：ROBOT_TUNNEL_CLIENT_CA_FILE（文件）> 密钥子域。
func ResolveRobotGatewayClientCA(ctx context.Context, env string, client *secretclient.Client) (*x509.CertPool, error) {
	if path := strings.TrimSpace(os.Getenv(RobotTunnelClientCAFileEnv)); path != "" {
		// path 来自部署侧显式配置的环境变量（Secret 挂载路径），不是外部输入。
		raw, err := os.ReadFile(path) //nolint:gosec // G304: 路径由受控环境变量提供
		if err != nil {
			return nil, fmt.Errorf("secretruntime: read %s=%s: %w", RobotTunnelClientCAFileEnv, path, err)
		}
		pool, err := ParseCertPool(raw)
		if err != nil {
			return nil, fmt.Errorf("secretruntime: parse %s=%s: %w", RobotTunnelClientCAFileEnv, path, err)
		}
		return pool, nil
	}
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
