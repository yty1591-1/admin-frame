package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"net/http"
	"strings"

	"github.com/admin-frame/admin-frame/cmd/internal/filestoreruntime"
	iamruntime "github.com/admin-frame/admin-frame/cmd/internal/iamruntime"
	identityruntime "github.com/admin-frame/admin-frame/cmd/internal/identityruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/notificationruntime"
	robotgatewayruntime "github.com/admin-frame/admin-frame/cmd/internal/robotgatewayruntime"
	"github.com/admin-frame/admin-frame/cmd/internal/secretruntime"
	filestoreconfig "github.com/admin-frame/admin-frame/internal/filestore/config"
	filestorebiz "github.com/admin-frame/admin-frame/internal/filestore/transport/biz"
	iambiz "github.com/admin-frame/admin-frame/internal/iam/transport/biz"
	identitybiz "github.com/admin-frame/admin-frame/internal/identity/transport/biz"
	notificationbiz "github.com/admin-frame/admin-frame/internal/notification/transport/biz"
	notificationrest "github.com/admin-frame/admin-frame/internal/notification/transport/rest"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformaudit "github.com/admin-frame/admin-frame/internal/platform/audit"
	robotgatewayconfig "github.com/admin-frame/admin-frame/internal/robotgateway/config"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/signing"
	robotgatewaybiz "github.com/admin-frame/admin-frame/internal/robotgateway/transport/biz"
	robotgatewayrest "github.com/admin-frame/admin-frame/internal/robotgateway/transport/rest"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/deployenv"
)

// registerRoutes 装配 B 端依赖并注册本端路由。
//
// rt 由 NewAuthorizer 阶段构造并复用：IAM 自助管理与鉴权中间件必须看到同一份
// 角色 / 绑定数据，否则本地内存模式下会出现「刚授权的角色不生效」。
// identityRT 用于注册身份域（登录 / 刷新 / 登出）路由。
func registerRoutes(deps *platform.Deps, mux *http.ServeMux, rt *iamruntime.Runtime, identityRT *identityruntime.Runtime, privateKeyPEM string, gatewayConfig robotgatewayconfig.Config, filestoreCfg filestoreconfig.Config) error {
	if rt != nil && rt.Handler != nil {
		iambiz.Register(mux, rt.Handler, deps.AuthMW, deps.RequirePermission)
	}
	if identityRT != nil && identityRT.Handler != nil {
		identitybiz.Register(mux, identityRT.Handler, deps.AuthMW)
	}
	if rt != nil && rt.Snapshots != nil {
		if err := registerRobotGatewayToken(deps, mux, rt, privateKeyPEM, gatewayConfig); err != nil {
			return err
		}
	}

	// 机器人网关 mTLS 隧道：只在配置显式启用时启动，且随进程 ctx 优雅关闭。
	// 独立监听端口（默认 :9443）与 HTTP 端口分离，避免 mTLS 与普通 HTTP 混布。
	if gatewayConfig.TunnelEnabled() {
		if err := startRobotGatewayTunnel(deps, gatewayConfig); err != nil {
			return err
		}
	}
	// ENT-10：B 端通知查询（强制 CurrentTenant 隔离，无权限点）。
	if services, err := notificationruntime.NewAdminServices(deps); err != nil {
		return err
	} else if services != nil {
		handler, herr := notificationrest.NewHandler(notificationrest.HandlerConfig{
			Queries: services.Queries,
			Channel: "biz",
		})
		if herr != nil {
			return herr
		}
		notificationbiz.Register(mux, handler, deps.AuthMW)
	}
	// 文件中心：未启用时 Handler 为 nil，路由不注册。
	if err := registerFilestore(deps, mux, filestoreCfg); err != nil {
		deps.Logger.Warn("filestore biz runtime unavailable, file routes disabled", "error", err)
	}
	return nil
}

// registerFilestore 装配 B 端文件中心路由。
func registerFilestore(deps *platform.Deps, mux *http.ServeMux, cfg filestoreconfig.Config) error {
	rt, err := filestoreruntime.New(deps, cfg, filestoreruntime.Options{
		Channel: "biz", Service: "biz-api", BuildHandler: true,
	})
	if err != nil {
		return err
	}
	if rt == nil || rt.Handler == nil {
		return nil
	}
	filestorebiz.Register(mux, rt.Handler, deps.AuthMW, deps.RequirePermission)
	return nil
}

// registerRobotGatewayToken 装配 B 端 scoped token 签发路由。
//
// 签名私钥缺失时**不再静默跳过**（RG-06）：
//   - 生产 / 预发：直接启动失败。缺私钥意味着机器人通道整体不可用，
//     静默启动会表现为「路由 404」，与「权限不足」难以区分，排障方向被带偏。
//   - 本地 / 开发 / 安装未完成：跳过路由并登记 /readyz 检查项，
//     让环境明确呈现 degraded，而不是看起来一切正常。
func registerRobotGatewayToken(deps *platform.Deps, mux *http.ServeMux, rt *iamruntime.Runtime, privateKeyPEM string, gatewayConfig robotgatewayconfig.Config) error {
	provider := robotgatewayruntime.IAMPermissionProvider{Snapshots: rt.Snapshots}
	if strings.TrimSpace(privateKeyPEM) == "" {
		err := fmt.Errorf("robotgateway signing key is empty")
		if deployenv.IsProdLike(deps.Config.Env) {
			return fmt.Errorf("robotgateway signing key required in env=%s: %w", deps.Config.Env, err)
		}
		deps.Logger.Warn("robotgateway token route disabled: signing key missing",
			"env", deps.Config.Env, "effect", "POST /biz/v1/robots/token unregistered")
		if deps.Health != nil {
			deps.Health.Register("robotgateway_signing_key", func() error { return err })
		}
		return nil
	}
	signer, err := buildRobotGatewaySigner(privateKeyPEM, gatewayConfig)
	if err != nil {
		return err
	}
	gatewayRT, err := robotgatewayruntime.New(deps, robotgatewayruntime.Options{
		PermissionProvider: provider,
		Signer:             signer,
		Issuer:             gatewayConfig.Token.Issuer,
		MaxTokenTTL:        gatewayConfig.Token.MaxTTL,
	})
	if err != nil {
		return err
	}
	handler, err := robotgatewayrest.NewHandler(robotgatewayrest.HandlerOptions{
		Issuer:      gatewayRT.Tokens,
		Permissions: provider,
		Audit:       robotGatewayEmitter(deps),
		IDs:         deps.IDs,
		Service:     deps.Config.Service,
	})
	if err != nil {
		return err
	}
	robotgatewaybiz.Register(mux, handler, deps.AuthMW)
	return nil
}

// buildRobotGatewaySigner 从 PEM 解析 ES256 私钥并构造签名器。
//
// 解析失败一律视为装配错误而非「降级为空签名器」：算法或曲线不匹配时
// 签发出的 token 会被网关全部拒绝，错误暴露得越晚代价越大。
func buildRobotGatewaySigner(privateKeyPEM string, gatewayConfig robotgatewayconfig.Config) (robotgatewayruntime.Signer, error) {
	block, _ := pem.Decode([]byte(privateKeyPEM))
	if block == nil {
		return nil, fmt.Errorf("robotgateway signing key is not PEM encoded")
	}
	parsed, parseErr := x509.ParsePKCS8PrivateKey(block.Bytes)
	if parseErr != nil {
		parsed, parseErr = x509.ParseECPrivateKey(block.Bytes)
	}
	if parseErr != nil {
		return nil, fmt.Errorf("robotgateway signing key: %w", parseErr)
	}
	privateKey, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("robotgateway signing key must be ES256 P-256")
	}
	kid := strings.TrimSpace(gatewayConfig.Signing.KID)
	if kid == "" {
		kid = "v1"
	}
	return signing.NewES256Signer(privateKey, kid)
}

// robotGatewayEmitter 选择机器人网关的审计出口。
//
// 与 notification / featureflag 同口径：有 outbox 走 outbox（与业务事务同源），
// 否则退到审计表 + 结构化日志双出口。签发与密钥治理都属于必审动作（AUD-01）。
func robotGatewayEmitter(deps *platform.Deps) audit.Emitter {
	slogEmitter := platformaudit.SlogEmitter{Log: deps.Logger}
	if deps.Async != nil && deps.Async.Store() != nil {
		return platformaudit.OutboxEmitter{Topic: "robotgateway.audit", Events: deps.Async.Store()}
	}
	if deps.Database != nil {
		return platformaudit.MultiEmitter{
			platformaudit.SQLEmitter{DB: deps.Database.SQL()},
			slogEmitter,
		}
	}
	return slogEmitter
}

// startRobotGatewayTunnel 装配并启动 mTLS 隧道监听。
//
// 监听失败必须让进程启动失败（返回错误），而不是打日志后继续：
// 隧道停摆时设备会不断重连并把「平台不可用」当成设备故障，静默降级会把
// 排障方向带偏。ctx 由平台生命周期管理，取消即关闭 listener。
func startRobotGatewayTunnel(deps *platform.Deps, cfg robotgatewayconfig.Config) error {
	if err := cfg.ValidateTunnel(deps.Config.Env); err != nil {
		return err
	}
	secretClient, err := secretruntime.NewFromEnv()
	if err != nil {
		return fmt.Errorf("robotgateway tunnel secretclient: %w", err)
	}
	clientCA, err := secretruntime.ResolveRobotGatewayClientCA(context.Background(), deps.Config.Env, secretClient)
	if err != nil {
		return fmt.Errorf("robotgateway tunnel client CA: %w", err)
	}
	serverCert, err := secretruntime.ResolveRobotTunnelServerCertificateFromEnv()
	if err != nil {
		return fmt.Errorf("robotgateway tunnel server cert: %w", err)
	}
	gatewayRT, err := robotgatewayruntime.NewTunnel(deps, robotgatewayruntime.Options{
		Tunnel: robotgatewayruntime.TunnelOptions{
			Enable: true, ClientCA: clientCA, ServerCertificate: serverCert,
		},
	})
	if err != nil {
		return err
	}
	addr := strings.TrimSpace(cfg.Tunnel.ListenAddr)
	// 同步 Listen：地址占用等错误在启动期返回，不再吞进 Background。
	// accept 循环仍走 Background（RT-03 将整段摘除并迁到 cmd/robot-tunnel）。
	listener, err := gatewayRT.Tunnel.Listen(addr)
	if err != nil {
		return fmt.Errorf("robotgateway tunnel listen %s: %w", addr, err)
	}
	deps.Background(func(ctx context.Context) error {
		deps.Logger.Info("robotgateway tunnel listening", "addr", addr)
		if serveErr := gatewayRT.Tunnel.Serve(ctx, listener); serveErr != nil {
			deps.Logger.Error("robotgateway tunnel stopped", "addr", addr, "error", serveErr)
			return serveErr
		}
		return nil
	})
	return nil
}
