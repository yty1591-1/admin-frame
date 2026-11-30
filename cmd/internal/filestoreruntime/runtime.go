// Package filestoreruntime 装配文件中心运行时（docs/design/filestore/filestore.md §9.2）。
//
// 装配语义：
//   - filestore.enabled=false → Handler / Sweeper 均为 nil，路由不注册（404）；
//   - enabled=true 时桶必须存在、驱动能力必须匹配配置，否则装配期 fail-fast；
//   - Sweeper 只在 Options.EnableSweep=true（worker）时启动，避免多副本 API 重复清理。
package filestoreruntime

import (
	"context"
	"fmt"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/app"
	filestoreconfig "github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/filestore/infrastructure/blob"
	"github.com/admin-frame/admin-frame/internal/filestore/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/filestore/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/internal/filestore/observability"
	"github.com/admin-frame/admin-frame/internal/filestore/transport/rest"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformaudit "github.com/admin-frame/admin-frame/internal/platform/audit"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	tenantapp "github.com/admin-frame/admin-frame/internal/tenant/app"
	tenantdomain "github.com/admin-frame/admin-frame/internal/tenant/domain"
	tenantpersistence "github.com/admin-frame/admin-frame/internal/tenant/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

// Runtime 是文件中心运行时产物。
type Runtime struct {
	// Handler HTTP Handler；nil 表示未启用或不在本进程注册路由。
	Handler *rest.Handler
	// Sweeper 过期清理用例；仅 worker 非 nil。
	Sweeper *app.SweepService
	// PurgeBoundary 租户级联处置边界（file_object）；未启用时为 nil。
	PurgeBoundary *app.TenantPurgeBoundary
	// Metrics 域指标；可为 nil（最小形态）。
	Metrics *observability.Metrics
}

// Options 是装配参数。
type Options struct {
	// Channel 端别：admin / biz / c；worker 可空（不造 Handler）。
	Channel string
	// Service 审计服务名。
	Service string
	// EnableSweep 是否注册 sweep 周期任务（仅 worker）。
	EnableSweep bool
	// Quota 配额上限端口；非 nil 时优先于运行时自动装配的 QuotaEnforcer。
	// nil 时 New 会按 deps 打开租户配额仓储并注入 Enforcer（FS-R02）。
	Quota domain.QuotaPort
	// BuildHandler 是否构造 HTTP Handler；worker 为 false。
	BuildHandler bool
}

// New 装配文件中心运行时。
func New(deps *platform.Deps, cfg filestoreconfig.Config, opts Options) (*Runtime, error) {
	if deps == nil || deps.Config == nil {
		return &Runtime{}, nil
	}
	cfg.ApplyDefaults()
	if !cfg.Enabled {
		// 整个域未启用：路由不存在（404），不是 503。
		return &Runtime{}, nil
	}
	if deps.IDs == nil {
		return nil, fmt.Errorf("filestore runtime requires an id generator")
	}
	if deps.Storage == nil {
		return nil, fmt.Errorf("filestore runtime requires object storage")
	}

	bucket := cfg.EffectiveBucket()
	store, ok := deps.Storage.Get(bucket)
	if !ok {
		return nil, fmt.Errorf("filestore.bucket %q not found in storage.buckets", bucket)
	}
	blobs, err := blob.NewStore(store)
	if err != nil {
		return nil, fmt.Errorf("filestore blob adapter: %w", err)
	}
	if err := assertCapabilities(cfg, blobs); err != nil {
		return nil, err
	}

	objects, tickets, usage, err := buildRepositories(deps)
	if err != nil {
		return nil, err
	}

	service := opts.Service
	if service == "" {
		service = deps.Config.Service
	}
	emitter := buildEmitter(deps)
	clock := domain.SystemClock{}
	uploadOpts := app.UploadOptions{Config: cfg, Bucket: bucket, Service: service}

	var metrics *observability.Metrics
	if deps.Metrics != nil {
		metrics, err = observability.NewMetrics(deps.Metrics.RegistererWithoutChannel(),
			func() float64 {
				n, cerr := tickets.CountPending(context.Background())
				if cerr != nil {
					return 0
				}
				return float64(n)
			}, nil)
		if err != nil {
			return nil, fmt.Errorf("filestore metrics: %w", err)
		}
	}

	quota, qerr := resolveQuotaPort(deps, opts.Quota)
	if qerr != nil {
		return nil, fmt.Errorf("filestore quota: %w", qerr)
	}

	upload, err := app.NewUploadService(app.UploadDependencies{
		Objects: objects, Tickets: tickets, Usage: usage, Blobs: blobs,
		Quota: quota, Clock: clock, Audit: emitter, IDs: deps.IDs, Metrics: metrics,
	}, uploadOpts)
	if err != nil {
		return nil, fmt.Errorf("filestore upload: %w", err)
	}
	download, err := app.NewDownloadService(app.DownloadDependencies{
		Objects: objects, Blobs: blobs, Clock: clock, Audit: emitter, IDs: deps.IDs, Metrics: metrics,
	}, uploadOpts)
	if err != nil {
		return nil, fmt.Errorf("filestore download: %w", err)
	}
	objectsSvc, err := app.NewObjectService(app.ObjectDependencies{
		Objects: objects, Usage: usage, Blobs: blobs, Clock: clock, Audit: emitter, IDs: deps.IDs,
	}, uploadOpts)
	if err != nil {
		return nil, fmt.Errorf("filestore objects: %w", err)
	}

	purge, err := app.NewTenantPurgeBoundary(objects, usage, blobs, clock, app.PurgeBoundaryOptions{
		Audit: emitter, IDs: deps.IDs, Logger: deps.Logger, Bucket: bucket, Service: service,
	})
	if err != nil {
		return nil, fmt.Errorf("filestore purge boundary: %w", err)
	}

	rt := &Runtime{PurgeBoundary: purge, Metrics: metrics}

	if opts.BuildHandler {
		var usageSvc *app.UsageService
		if opts.Channel == "admin" {
			usageSvc, err = app.NewUsageService(app.UsageDependencies{Usage: usage})
			if err != nil {
				return nil, fmt.Errorf("filestore usage: %w", err)
			}
		}
		handler, herr := rest.NewHandler(rest.HandlerConfig{
			Upload: upload, Download: download, Objects: objectsSvc, Usage: usageSvc,
			Channel:    opts.Channel,
			PageLimits: pagination.Config{DefaultPageSize: 20, MaxPageSize: 100},
		})
		if herr != nil {
			return nil, fmt.Errorf("filestore handler: %w", herr)
		}
		rt.Handler = handler
	}

	if opts.EnableSweep {
		sweeper, serr := app.NewSweepService(app.SweepDependencies{
			Objects: objects, Tickets: tickets, Usage: usage, Blobs: blobs,
			Clock: clock, Audit: emitter, IDs: deps.IDs, Logger: deps.Logger,
		}, uploadOpts)
		if serr != nil {
			return nil, fmt.Errorf("filestore sweeper: %w", serr)
		}
		rt.Sweeper = sweeper
		registerSweepLoop(deps, sweeper, cfg, metrics)
	}

	return rt, nil
}

// resolveQuotaPort 解析存储配额上限端口（FS-R02）。
//
// 优先使用 Options.Quota（单测注入）；否则打开租户域配额仓储并构造
// QuotaEnforcer。不依赖 tenantruntime，避免与 purge 挂载形成循环导入。
// Limit 只读上限配置，不需要 RPS 用的 Redis Backend。
func resolveQuotaPort(deps *platform.Deps, explicit domain.QuotaPort) (domain.QuotaPort, error) {
	if explicit != nil {
		return explicit, nil
	}
	if deps == nil {
		return nil, nil
	}
	var quotas tenantdomain.QuotaRepository
	if deps.Database == nil {
		quotas = tenantpersistence.NewMemoryRepository()
	} else {
		repo, err := tenantpersistence.NewMySQLRepository(deps.Database.SQL())
		if err != nil {
			return nil, fmt.Errorf("tenant quota repository: %w", err)
		}
		quotas = repo
	}
	enforcer, err := tenantapp.NewQuotaEnforcer(quotas, tenantapp.QuotaEnforcerOptions{})
	if err != nil {
		return nil, err
	}
	return enforcer, nil
}

// assertCapabilities 校验驱动能力与配置匹配（装配期 fail-fast）。
func assertCapabilities(cfg filestoreconfig.Config, blobs *blob.Store) error {
	caps := blobs.Capabilities()
	if !caps.PresignGet {
		return fmt.Errorf("filestore requires a storage driver that supports PresignGet")
	}
	singlePut := cfg.SinglePutMaxBytesValue()
	needsMultipart := cfg.MaxFileBytes > singlePut || singlePut == 0
	if singlePut > 0 && !caps.PostPolicy {
		return fmt.Errorf("filestore.single_put_max_bytes>0 requires PostPolicySigner")
	}
	if needsMultipart && (!caps.PartPresign || !caps.PartList) {
		return fmt.Errorf("filestore multipart path requires PartPresigner and PartLister")
	}
	return nil
}

func buildRepositories(deps *platform.Deps) (domain.ObjectRepository, domain.TicketRepository, domain.UsageRepository, error) {
	if deps.Database == nil {
		return memory.NewObjectRepository(), memory.NewTicketRepository(), memory.NewUsageRepository(), nil
	}
	sqlDB := deps.Database.SQL()
	objects, err := persistence.NewObjectRepository(sqlDB)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("filestore object repository: %w", err)
	}
	tickets, err := persistence.NewTicketRepository(sqlDB)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("filestore ticket repository: %w", err)
	}
	usage, err := persistence.NewUsageRepository(sqlDB)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("filestore usage repository: %w", err)
	}
	return objects, tickets, usage, nil
}

func buildEmitter(deps *platform.Deps) audit.Emitter {
	slogEmitter := platformaudit.SlogEmitter{Log: deps.Logger}
	if deps.Async != nil && deps.Async.Store() != nil {
		return platformaudit.OutboxEmitter{Topic: "filestore.audit", Events: deps.Async.Store()}
	}
	if deps.Database != nil {
		return platformaudit.MultiEmitter{
			platformaudit.SQLEmitter{DB: deps.Database.SQL()},
			slogEmitter,
		}
	}
	return slogEmitter
}

func registerSweepLoop(deps *platform.Deps, sweeper *app.SweepService, cfg filestoreconfig.Config, metrics *observability.Metrics) {
	if deps == nil || deps.Background == nil || sweeper == nil {
		return
	}
	interval := cfg.Sweep.Interval
	if interval <= 0 {
		interval = filestoreconfig.DefaultSweepInterval
	}
	deps.Background(func(ctx context.Context) error {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
				report, err := sweeper.RunOnce(ctx)
				if err != nil {
					deps.Logger.Error("filestore sweep failed", "error", err)
					continue
				}
				if metrics != nil {
					metrics.SweepDeleted("ticket_expired", report.TicketsExpired)
					metrics.SweepDeleted("trash_expired", report.TrashPurged)
				}
				if report.TicketsExpired+report.TrashPurged > 0 {
					deps.Logger.Info("filestore sweep done",
						"tickets", report.TicketsExpired,
						"trash", report.TrashPurged,
						"failed", report.Failed,
						"bytes_released", report.BytesReleased)
				}
			}
		}
	})
}
