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
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/admin-frame/admin-frame/internal/platform"
	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/persistence"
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
