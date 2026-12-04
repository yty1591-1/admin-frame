package main

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync/atomic"

	"github.com/admin-frame/admin-frame/cmd/internal/robotgatewayruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	"github.com/admin-frame/admin-frame/internal/platform"
	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	robotgatewayconfig "github.com/admin-frame/admin-frame/internal/robotgateway/config"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/tunnel"
)

// 密钥解析入口可在测试中替换，避免单测依赖真实 config-api 与挂载证书。
var (
	newSecretClient   = secretruntime.NewFromEnv
	resolveClientCA   = secretruntime.ResolveRobotGatewayClientCA
	resolveServerCert = secretruntime.ResolveRobotTunnelServerCertificateFromEnv
)

// tunnelReady 记录隧道 listener 是否已建立且 accept 循环仍在运行。
//
// /readyz 读这个标志：listener 绑定失败不会进入 Ready；accept 循环异常退出
// 后立即转 not-ready，配合部署侧重启。
type tunnelReady struct {
	ready atomic.Bool
}

func (t *tunnelReady) Set(v bool) { t.ready.Store(v) }

func (t *tunnelReady) Ready() bool {
	return t != nil && t.ready.Load()
}

// tunnelHandle 是已绑定、待 Serve 的隧道句柄。
type tunnelHandle struct {
	Server   *tunnel.Server
	Sessions *app.TunnelSessionRegistry
	Install  *app.InstallService
	Listener net.Listener
	Addr     string
	Ready    *tunnelReady
}

// assembleTunnel 同步装配并绑定隧道监听；任一步失败即返回错误。
//
// 顺序刻意固定：校验 → 设备 CA → 服务端证书 → NewTunnel → Listen。
// Listen 放在最后：证书 / CA 错误不应先占住端口再失败。
func assembleTunnel(deps *platform.Deps, cfg robotgatewayconfig.Config) (*tunnelHandle, error) {
	if deps == nil || deps.Config == nil {
		return nil, fmt.Errorf("%s: platform deps required", serviceName)
	}
	if err := cfg.ValidateTunnel(deps.Config.Env); err != nil {
		return nil, err
	}

	secretClient, err := newSecretClient()
	if err != nil {
		return nil, fmt.Errorf("%s: secretclient: %w", serviceName, err)
	}
	clientCA, err := resolveClientCA(context.Background(), deps.Config.Env, secretClient)
	if err != nil {
		return nil, fmt.Errorf("%s: client CA: %w", serviceName, err)
	}
	serverCert, err := resolveServerCert()
	if err != nil {
		return nil, fmt.Errorf("%s: server cert: %w", serviceName, err)
	}

	gatewayRT, err := robotgatewayruntime.NewTunnel(deps, robotgatewayruntime.Options{
		Tunnel: robotgatewayruntime.TunnelOptions{
			Enable:            true,
			ClientCA:          clientCA,
			ServerCertificate: serverCert,
			Logger:            deps.Logger,
		},
	})
	if err != nil {
		return nil, err
	}
	addr := strings.TrimSpace(cfg.Tunnel.ListenAddr)
	listener, err := gatewayRT.Tunnel.Listen(addr)
	if err != nil {
		return nil, fmt.Errorf("%s: listen %s: %w", serviceName, addr, err)
	}

	ready := &tunnelReady{}
	ready.Set(true)
	return &tunnelHandle{
		Server:   gatewayRT.Tunnel,
		Sessions: gatewayRT.Sessions,
		Install:  gatewayRT.Install,
		Listener: listener,
		Addr:     listener.Addr().String(),
		Ready:    ready,
	}, nil
}

// serveTunnel 在已绑定的 listener 上跑 accept 循环。
//
// 返回时（无论 ctx 取消还是 Accept 错误）都会把 Ready 置 false，
// 让 /readyz 立刻转 503；调用方应随之取消进程 ctx 以触发退出。
func serveTunnel(ctx context.Context, handle *tunnelHandle) error {
	if handle == nil || handle.Server == nil || handle.Listener == nil {
		return fmt.Errorf("%s: tunnel handle incomplete", serviceName)
	}
	defer handle.Ready.Set(false)
	return handle.Server.Serve(ctx, handle.Listener)
}

// listenTunnelForTest 用已装配好的 Server 做绑定，供端口占用集成测试使用。
//
// 生产路径走 assembleTunnel（含 CA / 证书解析）；本函数只覆盖 Listen 失败语义，
// 避免集成测试依赖真实密钥子域。
func listenTunnelForTest(server *tunnel.Server, addr string) (net.Listener, error) {
	return server.Listen(addr)
}
