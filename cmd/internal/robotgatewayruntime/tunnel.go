package robotgatewayruntime

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/tunnel"
)

// newTunnelServer 装配 mTLS 隧道监听。
//
// 三项依赖缺一不可：验证客户端证书的 CA、把证书身份映射到设备的认证器、
// 以及在 auth.keys.ack 后才激活公钥的 provisioner。
func newTunnelServer(
	devices domain.DeviceRepository,
	keys app.ProvisionableKeySetProvider,
	ledger domain.DeviceLedgerRepository,
	sessionRepo domain.TunnelSessionRepository,
	opts TunnelOptions,
) (*tunnel.Server, *app.TunnelSessionRegistry, error) {
	if !certPoolNonEmpty(opts.ClientCA) {
		return nil, nil, errors.New("robotgateway tunnel requires a non-empty client CA pool")
	}
	if len(opts.ServerCertificate.Certificate) == 0 {
		return nil, nil, errors.New("robotgateway tunnel requires a server certificate")
	}
	authenticator, err := app.NewTunnelAuthenticator(devices)
	if err != nil {
		return nil, nil, err
	}
	sessions := app.NewTunnelSessionRegistry()
	provisioner, err := app.NewKeySetProvisioner(devices, keys, sessions)
	if err != nil {
		return nil, nil, err
	}
	deviceLedger, err := app.NewDeviceFirmwareLedgerWithRepository(ledger)
	if err != nil {
		return nil, nil, err
	}
	affinity, err := buildSessionAffinity(sessionRepo)
	if err != nil {
		return nil, nil, err
	}
	server, err := tunnel.NewServer(tunnel.Options{
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{opts.ServerCertificate},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    opts.ClientCA,
			MinVersion:   tls.VersionTLS13,
		},
		Authenticator: authenticator,
		Provisioner:   provisioner,
		Sessions:      sessions,
		Ledger:        deviceLedger,
		Affinity:      affinity,
		Logger:        opts.Logger,
		ReadTimeout:   opts.ReadTimeout,
		WriteTimeout:  opts.WriteTimeout,
	})
	if err != nil {
		return nil, nil, err
	}
	return server, sessions, nil
}

// certPoolNonEmpty 探测自定义 CA 池是否非空。
//
//nolint:staticcheck // SA1019: 自定义 CertPool 尚无 Subjects 替代 API，仅作非空校验
func certPoolNonEmpty(pool *x509.CertPool) bool {
	return pool != nil && len(pool.Subjects()) > 0
}

// AffinityEnv 是会话亲和的开关变量（on/off，缺省 off）。
//
// 只控制「读路径是否按注册表直连 pod」：注册表写入始终进行，否则扩容
// 那一刻表是空的，要等一轮重连才生效（ADR-0023 迁移第 1 条）。
const AffinityEnv = "ROBOT_TUNNEL_AFFINITY"

// affinityRequested 表示部署显式要求路由亲和。
func affinityRequested() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv(AffinityEnv)), "on")
}

// buildSessionAffinity 构造会话位置登记服务。
//
// pod 名优先取 downward API 注入的 POD_NAME，缺失时退回 os.Hostname()
// （k8s 里 hostname 默认就是 pod 名）。两者都拿不到时：
//   - 显式开启亲和 → 启动失败。否则会写出一批没有 pod 身份、永远路由不到的记录；
//   - 未开启 → 返回 nil，本副本只服务设备连接，不参与平台主动调用路由。
func buildSessionAffinity(repo domain.TunnelSessionRepository) (*app.SessionAffinity, error) {
	if repo == nil {
		return nil, nil
	}
	mode := strings.ToLower(strings.TrimSpace(os.Getenv(AffinityEnv)))
	if mode != "" && mode != "on" && mode != "off" {
		return nil, fmt.Errorf("robotgateway: %s must be on or off", AffinityEnv)
	}
	podName := strings.TrimSpace(os.Getenv("POD_NAME"))
	podIP := strings.TrimSpace(os.Getenv("POD_IP"))
	if affinityRequested() && (podName == "" || net.ParseIP(podIP) == nil) {
		return nil, fmt.Errorf("robotgateway: %s=on requires POD_NAME and a valid POD_IP from downward API", AffinityEnv)
	}
	if podName == "" {
		podName, _ = os.Hostname()
	}
	if podName == "" {
		if affinityRequested() {
			return nil, fmt.Errorf("robotgateway: %s=on requires POD_NAME or a hostname", AffinityEnv)
		}
		return nil, nil
	}
	return app.NewSessionAffinity(repo, podName, os.Getenv("POD_IP"))
}
