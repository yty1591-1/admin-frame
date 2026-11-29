package secretruntime

import (
	"crypto/tls"
	"fmt"
	"os"
	"strings"
)

// 隧道服务端证书环境变量（部署身份，不进配置中心）。
//
// 与设备客户端 CA（密钥子域 robotgateway.tunnel.client_ca）分离：
// 服务端证书由平台运维签发并挂载到隧道进程，设备 CA 由产线 / 现场管理。
const (
	RobotTunnelTLSCertEnv = "ROBOT_TUNNEL_TLS_CERT"
	RobotTunnelTLSKeyEnv  = "ROBOT_TUNNEL_TLS_KEY"
)

// ResolveRobotTunnelServerCertificateFromEnv 从环境变量加载隧道服务端证书。
//
// 缺任一路径或加载失败均返回错误：tls.Listen 在 Certificates 为空时拒绝绑定，
// 启动期失败比「进程 Ready 但握手全拒」更可观测。
func ResolveRobotTunnelServerCertificateFromEnv() (tls.Certificate, error) {
	certFile := strings.TrimSpace(os.Getenv(RobotTunnelTLSCertEnv))
	keyFile := strings.TrimSpace(os.Getenv(RobotTunnelTLSKeyEnv))
	if certFile == "" || keyFile == "" {
		return tls.Certificate{}, fmt.Errorf(
			"secretruntime: %s and %s are required for robot-tunnel",
			RobotTunnelTLSCertEnv, RobotTunnelTLSKeyEnv,
		)
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("secretruntime: load robot-tunnel server cert: %w", err)
	}
	return cert, nil
}
