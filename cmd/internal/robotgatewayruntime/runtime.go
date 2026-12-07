// Package robotgatewayruntime assembles robot device persistence, key governance
// and token issuing.
//
// 两个入口刻意分开：
//   - New   装配完整运行时（仓储 + token 签发），需要签名私钥，供 biz-api 使用；
//   - NewAdmin 只装配设备与公钥治理，不需要签名私钥，供 admin-api 使用。
//
// 这样签发私钥不会出现在管理面进程的配置里：需求文档 §7 明确要求
// 私钥由 KMS/HSM 保护，不能因为「同一个仓库」就顺带暴露给另一个进程。
package robotgatewayruntime

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/platform"
	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/signing"
	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/tunnel"
)

// Options 控制机器人网关运行时的仓储、签名与隧道装配。
type Options struct {
	Issuer             string
	KID                string
	PrivateKeyPEM      string
	MaxTokenTTL        time.Duration
	PermissionProvider app.DevicePermissionProvider
	Signer             app.TokenSigner
	DeviceRepository   domain.DeviceRepository
	KeySetRepository   app.ProvisionableKeySetProvider
	// DeviceLedgerRepository 覆盖设备版本台账仓储（默认按环境装配）。
	DeviceLedgerRepository domain.DeviceLedgerRepository
	// TunnelSessionRepository 覆盖隧道会话位置注册表（默认按环境装配）。
	TunnelSessionRepository domain.TunnelSessionRepository
	// InstallLinkRepository 覆盖安装链接仓储（默认按环境装配）。
	InstallLinkRepository domain.InstallLinkRepository
	// InstallProgressRepository 覆盖安装进度仓储（默认按环境装配）。
	InstallProgressRepository domain.InstallProgressRepository
	// IssuedTokenRepository 覆盖签发台账仓储（默认按环境装配）。
	IssuedTokenRepository domain.IssuedTokenRepository
	// JTIStore 覆盖 jti 防重放存储（默认按环境装配）。
	JTIStore domain.JTIStore
	// SNAllocator 覆盖型号段发号器（默认按环境装配）。
	SNAllocator domain.SNAllocator
	// ModelCatalog 覆盖型号目录（默认内置四足导盲/展示/消防；后续可换 CRUD 持久化）。
	ModelCatalog domain.ModelCatalog
	// InstallPublicBaseURL 是机端可访问的安装基址（如 https://tunnel:8091）。
	InstallPublicBaseURL string
	// InstallMirrorBase 非空时改写 manifest.artifact_url（混合发版镜像）。
	InstallMirrorBase string
	// InstallArtifact 覆盖发版元数据（默认从环境变量装配）。
	InstallArtifact *app.InstallArtifactConfig
	// Tunnel 非零时装配 mTLS 隧道服务（通常只由隧道专属进程启用）。
	Tunnel TunnelOptions
}

// Signer 是 token 签名器别名，便于 cmd 层在不引入 app 包的前提下声明类型。
type Signer = app.TokenSigner

// Runtime 是装配完成的机器人网关运行时依赖集合。
type Runtime struct {
	Devices domain.DeviceRepository
	Keys    app.ProvisionableKeySetProvider
	Tokens  *app.TokenService
	// DeviceAdmin 是设备注册表管理用例（A 端）。
	DeviceAdmin *app.DeviceService
	// KeyAdmin 是公钥治理用例（A 端）。
	KeyAdmin *app.KeySetAdminService
	// DeviceLedger 是设备版本台账仓储（隧道侧写、管理面读）。
	DeviceLedger domain.DeviceLedgerRepository
	// DeviceVersions 是版本台账只读用例（A 端）。
	DeviceVersions *app.DeviceVersionService
	// Install 是一次性安装链接签发/兑换用例。
	Install *app.InstallService
	// Tunnel 是 mTLS 隧道服务；仅在 Options.EnableTunnel 时装配。
	Tunnel *tunnel.Server
	// Sessions 是隧道会话注册表，供运维查询在线隧道。
	Sessions *app.TunnelSessionRegistry
}

// TunnelOptions 控制隧道监听装配。
type TunnelOptions struct {
	// Enable 为 true 时装配隧道服务；否则 Tunnel 保持 nil。
	Enable bool
	// ClientCA 是设备证书信任根；必填，空值视为装配错误。
	ClientCA *x509.CertPool
	// ServerCertificate 是隧道侧出示的服务端证书；必填。
	//
	// Go 的 tls.Listen 在 Certificates / GetCertificate / GetConfigForClient
	// 全空时直接拒绝绑定；缺服务端证书会出现「装配成功但 Listen 失败」——
	// 必须拦在 NewTunnel，而不是等到 Listen 才暴露。
	ServerCertificate tls.Certificate
	// ReadTimeout / WriteTimeout 覆盖默认帧读写超时（0 表示用默认值）。
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	// Logger 为空时隧道进程使用 slog 默认 logger。
	Logger *slog.Logger
}

// New 装配需要签发能力的运行时（biz-api）。
func New(deps *platform.Deps, opts Options) (*Runtime, error) {
	rt, err := newBase(deps, &opts)
	if err != nil {
		return nil, err
	}
	if opts.PermissionProvider == nil {
		return nil, errors.New("robotgateway runtime requires a permission provider")
	}
	issuer := opts.Issuer
	if issuer == "" {
		issuer = deps.Config.Service
	}
	if opts.MaxTokenTTL <= 0 {
		opts.MaxTokenTTL = 5 * time.Minute
	}
	signer, err := resolveSigner(opts)
	if err != nil {
		return nil, err
	}
	if opts.IssuedTokenRepository == nil || opts.JTIStore == nil {
		return nil, errors.New("robotgateway runtime requires issued token repository and jti store for token issuing")
	}
	tokens, err := app.NewTokenService(
		rt.Devices, opts.PermissionProvider, signer, deps.IDs, issuer, opts.MaxTokenTTL,
		opts.IssuedTokenRepository, opts.JTIStore,
	)
	if err != nil {
		return nil, err
	}
	rt.Tokens = tokens
	return rt, nil
}

// NewAdmin 装配设备与公钥治理运行时（admin-api），不需要签名私钥。
func NewAdmin(deps *platform.Deps, opts Options) (*Runtime, error) {
	return newBase(deps, &opts)
}

// NewTunnel 装配隧道监听运行时（仅设备通道），不需要 token 签发能力。
//
// 与 New 分开的意义：隧道进程既不需要签发私钥，也不需要权限快照——
// 设备的信任来自 mTLS 客户端证书而不是 IAM；把两者拆开可让隧道进程
// 不持有签名私钥（需求文档 §7：私钥只在签发侧）。
func NewTunnel(deps *platform.Deps, opts Options) (*Runtime, error) {
	if !opts.Tunnel.Enable {
		return nil, errors.New("robotgateway: tunnel assembly requires Tunnel.Enable")
	}
	return newBase(deps, &opts)
}

// newBase 装配共享部分：设备仓储、公钥仓储与两个管理用例。
func newBase(deps *platform.Deps, opts *Options) (*Runtime, error) {
	if opts == nil {
		return nil, errors.New("robotgateway runtime options required")
	}
	if deps == nil || deps.Config == nil || deps.IDs == nil {
		return nil, errors.New("robotgateway runtime requires platform config and ID generator")
	}

	devices := opts.DeviceRepository
	keys := opts.KeySetRepository
	ledger := opts.DeviceLedgerRepository
	sessionRepo := opts.TunnelSessionRepository
	installLinks := opts.InstallLinkRepository
	installProgress := opts.InstallProgressRepository
	issuedTokens := opts.IssuedTokenRepository
	jtiStore := opts.JTIStore
	snAllocator := opts.SNAllocator
	switch {
	case devices != nil && keys != nil:
		// 调用方已注入仓储，跳过默认装配。
	case deps.Database != nil:
		sqlDB := deps.Database.SQL()
		if ledger == nil {
			repository, err := persistence.NewDeviceLedgerRepository(sqlDB)
			if err != nil {
				return nil, err
			}
			ledger = repository
		}
		if sessionRepo == nil {
			repository, err := persistence.NewTunnelSessionRepository(sqlDB)
			if err != nil {
				return nil, err
			}
			sessionRepo = repository
		}
		if devices == nil {
			repository, err := persistence.NewDeviceRepository(sqlDB)
			if err != nil {
				return nil, err
			}
			devices = repository
		}
		if keys == nil {
			repository, err := persistence.NewKeySetRepository(sqlDB, deps.IDs)
			if err != nil {
				return nil, err
			}
			keys = repository
		}
		if installLinks == nil {
			repository, err := persistence.NewInstallLinkRepository(sqlDB)
			if err != nil {
				return nil, err
			}
			installLinks = repository
		}
		if installProgress == nil {
			repository, err := persistence.NewInstallProgressRepository(sqlDB)
			if err != nil {
				return nil, err
			}
			installProgress = repository
		}
		if issuedTokens == nil {
			repository, err := persistence.NewIssuedTokenRepository(sqlDB)
			if err != nil {
				return nil, err
			}
			issuedTokens = repository
		}
		if jtiStore == nil {
			store, err := persistence.NewJTIStore(sqlDB)
			if err != nil {
				return nil, err
			}
			jtiStore = store
		}
		if snAllocator == nil {
			allocator, err := persistence.NewSNAllocator(sqlDB)
			if err != nil {
				return nil, err
			}
			snAllocator = allocator
		}
	case devEnv(deps.Config.Env, deps.Config.DB.Driver):
		if devices == nil {
			devices = memory.NewDeviceRepository()
		}
		if keys == nil {
			keys = memory.NewKeySetRepository()
		}
		if ledger == nil {
			ledger = memory.NewDeviceLedgerRepository()
		}
		if sessionRepo == nil {
			sessionRepo = memory.NewTunnelSessionRepository()
		}
		if installLinks == nil {
			installLinks = memory.NewInstallLinkRepository()
		}
		if installProgress == nil {
			installProgress = memory.NewInstallProgressRepository()
		}
		if issuedTokens == nil {
			issuedTokens = memory.NewIssuedTokenRepository()
		}
		if jtiStore == nil {
			jtiStore = memory.NewJTIStore()
		}
		if snAllocator == nil {
			snAllocator = memory.NewSNAllocator()
		}
	default:
		return nil, fmt.Errorf("robotgateway runtime: persistent database required in env=%s", deps.Config.Env)
	}
	if installLinks == nil {
		installLinks = memory.NewInstallLinkRepository()
	}
	if installProgress == nil {
		installProgress = memory.NewInstallProgressRepository()
	}
	if issuedTokens == nil {
		issuedTokens = memory.NewIssuedTokenRepository()
	}
	if jtiStore == nil {
		jtiStore = memory.NewJTIStore()
	}
	if snAllocator == nil {
		snAllocator = memory.NewSNAllocator()
	}
	modelCatalog := opts.ModelCatalog
	if modelCatalog == nil {
		catalog, err := memory.NewModelCatalog(nil)
		if err != nil {
			return nil, err
		}
		modelCatalog = catalog
	}
	opts.IssuedTokenRepository = issuedTokens
	opts.JTIStore = jtiStore
	opts.SNAllocator = snAllocator
	opts.ModelCatalog = modelCatalog

	deviceAdmin, err := app.NewDeviceService(devices, deps.IDs, snAllocator, modelCatalog)
	if err != nil {
		return nil, err
	}
	keyAdmin, err := app.NewKeySetAdminService(devices, keys, deps.IDs)
	if err != nil {
		return nil, err
	}
	if ledger == nil {
		// 调用方只注入了设备与公钥仓储时，台账退回内存：它是观测数据，
		// 缺持久化不影响鉴权，但接口因此不可用时排障会失明。
		ledger = memory.NewDeviceLedgerRepository()
	}
	if sessionRepo == nil {
		// 注册表是纯位置信息，同样退化为内存实现：单副本进程内等价可用。
		sessionRepo = memory.NewTunnelSessionRepository()
	}
	versions, err := app.NewDeviceVersionService(ledger)
	if err != nil {
		return nil, err
	}
	installOpts := installOptionsFrom(*opts)
	installOpts.Progress = installProgress
	install, err := app.NewInstallService(devices, installLinks, deps.IDs, installOpts)
	if err != nil {
		return nil, err
	}
	rt := &Runtime{
		Devices: devices, Keys: keys, DeviceAdmin: deviceAdmin, KeyAdmin: keyAdmin,
		DeviceLedger: ledger, DeviceVersions: versions, Install: install,
	}

	if opts.Tunnel.Enable {
		server, sessions, err := newTunnelServer(devices, keys, ledger, sessionRepo, opts.Tunnel)
		if err != nil {
			return nil, err
		}
		rt.Tunnel = server
		rt.Sessions = sessions
	}
	return rt, nil
}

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

// resolveSigner 优先使用注入的 Signer（KMS/HSM），否则从 PEM 解析 ES256 私钥。
func resolveSigner(opts Options) (app.TokenSigner, error) {
	if opts.Signer != nil {
		return opts.Signer, nil
	}
	if strings.TrimSpace(opts.PrivateKeyPEM) == "" {
		return nil, errors.New("robotgateway runtime requires an explicit KMS/HSM-backed signer or resolved private key")
	}
	block, _ := pem.Decode([]byte(opts.PrivateKeyPEM))
	if block == nil {
		return nil, errors.New("robotgateway runtime: signing key is not PEM encoded")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		parsed, err = x509.ParseECPrivateKey(block.Bytes)
	}
	if err != nil {
		return nil, fmt.Errorf("robotgateway runtime: parse signing key: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("robotgateway runtime: configured signing key must be ES256 P-256")
	}
	kid := strings.TrimSpace(opts.KID)
	if kid == "" {
		kid = "v1"
	}
	return signing.NewES256Signer(key, kid)
}

// devEnv 判断是否允许退回内存仓储。
//
// 与既有装配口径一致：显式 memory 驱动，或本地 / 测试 / 开发环境；
// 其余环境必须拿到持久化数据库，否则密钥版本会随进程重启丢失。
func devEnv(env, driver string) bool {
	switch env {
	case "local", "test", "dev":
		return true
	}
	return driver == "memory"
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

func installOptionsFrom(opts Options) app.InstallOptions {
	baseURL := strings.TrimSpace(opts.InstallPublicBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("ROBOT_INSTALL_PUBLIC_BASE_URL"))
	}
	mirror := strings.TrimSpace(opts.InstallMirrorBase)
	if mirror == "" {
		mirror = strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_MIRROR_BASE"))
	}
	artifact := app.InstallArtifactConfig{
		Version:     strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_VERSION")),
		ArtifactURL: strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_URL")),
		SHA256:      strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_SHA256")),
		Sig:         strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_SIG")),
		MinVersion:  strings.TrimSpace(os.Getenv("ROBOT_INSTALL_MIN_VERSION")),
		ForceUpdate: envTruthy(os.Getenv("ROBOT_INSTALL_FORCE_UPDATE")),
		Arch:        strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_ARCH")),
		OS:          strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_OS")),
	}
	if opts.InstallArtifact != nil {
		artifact = *opts.InstallArtifact
	}
	stage0 := app.Stage0CommandConfig{
		ScriptURL:        strings.TrimSpace(os.Getenv("ROBOT_INSTALL_STAGE0_SCRIPT_URL")),
		ArtifactBase:     strings.TrimSpace(os.Getenv("ROBOT_INSTALL_BOOTSTRAP_BASE_URL")),
		TunnelEndpoint:   strings.TrimSpace(os.Getenv("ROBOT_INSTALL_TUNNEL_ENDPOINT")),
		TunnelServerName: strings.TrimSpace(os.Getenv("ROBOT_INSTALL_TUNNEL_SERVER_NAME")),
		GatewayVersion:   strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_VERSION")),
		FactoryCABase:    strings.TrimSpace(os.Getenv("ROBOT_INSTALL_FACTORY_CA_BASE")),
	}
	return app.InstallOptions{
		PublicBaseURL: baseURL,
		MirrorBase:    mirror,
		Artifact:      artifact,
		Stage0:        stage0,
	}
}

func envTruthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
