package app

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// TenantPurgeBoundary 实现 tenantapp.Boundary（D-05 / ENT-15 第 3 段）。
//
// 只做一件事：把某租户桶内对象与其元数据清干净。导出证据、处置顺序与
// 审计聚合由 tenant 域的 PurgeService 负责——本边界不得自行决定「能不能删」，
// 否则会出现「文件域认为可以删、租户域认为证据不全」的双重判定。
//
// Name 固定为 file_object（docs/filestore.md §12 与 tenant-data-lifecycle.md
// 的边界表按此名对账，check-filestore.sh FS-06 会校验）。
type TenantPurgeBoundary struct {
	objects domain.ObjectRepository
	usage   domain.UsageRepository
	blobs   domain.BlobStore
	clock   domain.Clock
	audit   *auditEmitter
	logger  *slog.Logger
	bucket  string
}

// PurgeBoundaryOptions 是边界构造参数。
type PurgeBoundaryOptions struct {
	Audit  audit.Emitter
	IDs    IDGenerator
	Logger *slog.Logger
	// Bucket 生效的桶名。
	Bucket string
	// Service 服务名，写入 file.purge 审计。
	Service string
}

// NewTenantPurgeBoundary 构造租户级联处置边界。
func NewTenantPurgeBoundary(objects domain.ObjectRepository, usage domain.UsageRepository,
	blobs domain.BlobStore, clock domain.Clock, opts PurgeBoundaryOptions) (*TenantPurgeBoundary, error) {
	switch {
	case objects == nil:
		return nil, apperr.Internal("filestore purge boundary requires an object repository", nil)
	case usage == nil:
		return nil, apperr.Internal("filestore purge boundary requires a usage repository", nil)
	case blobs == nil:
		return nil, apperr.Internal("filestore purge boundary requires a blob store", nil)
	case clock == nil:
		return nil, apperr.Internal("filestore purge boundary requires a clock", nil)
	case opts.IDs == nil:
		return nil, apperr.Internal("filestore purge boundary requires an id generator", nil)
	}
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		bucket = domain.DefaultBucket
	}
	return &TenantPurgeBoundary{
		objects: objects,
		usage:   usage,
		blobs:   blobs,
		clock:   clock,
		audit:   &auditEmitter{emitter: opts.Audit, ids: opts.IDs, service: opts.Service, clock: clock},
		logger:  opts.Logger,
		bucket:  bucket,
	}, nil
}

// Name 返回边界名（tenant.data_purge 的 attrs.tables 组成项）。
func (b *TenantPurgeBoundary) Name() string { return "file_object" }

// Purge 删除该租户的全部文件对象与用量行，返回删除行数。
//
// 顺序铁律（§12）：先删对象、后删元数据。反序会在对象存储留下无法追踪的
// 孤儿——没有行知道键是什么，重跑也无从恢复。逐条删除失败只记 warn 并
// 计入 failed，不中断整批：租户处置要求「尽可能清干净」，被一个抖动对象
// 卡住会让整个租户永远无法完成处置。
func (b *TenantPurgeBoundary) Purge(ctx context.Context, tenantID string, batchSize int) (int64, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return 0, apperr.BadRequest("purge requires a tenant id")
	}
	if batchSize <= 0 {
		batchSize = 200
	}
	now := b.clock.Now().UTC()
	system := Principal{Channel: "worker", OwnerID: "system", TenantID: tenant, TraceID: "tenant-purge"}

	var (
		deleted int64
		afterID int64
	)
	for {
		batch, err := b.objects.ListByTenant(ctx, tenant, afterID, batchSize)
		if err != nil {
			return deleted, translate(err)
		}
		if len(batch) == 0 {
			break
		}
		for _, object := range batch {
			afterID = object.ID
			if object.Status == domain.StatusPurged {
				// 幂等：已 purged 的行不再尝试删对象。
				continue
			}
			if derr := b.blobs.Delete(ctx, b.bucket, object.ObjectKey); derr != nil {
				b.log("filestore purge: delete object failed",
					"tenant_id", tenant, "file_id", object.FileID, "error", derr)
				continue
			}
			// 级联处置的物理删除同样要留审计（attrs.reason=tenant_purge）。
			if eerr := b.audit.emit(ctx, audit.ActionFilePurge, system, object.FileID, map[string]string{
				"file_id":    object.FileID,
				"category":   object.Category.String(),
				"reason":     domain.PurgeReasonTenantPurge.String(),
				"size_bytes": strconv.FormatInt(object.SizeBytes, 10),
			}); eerr != nil {
				b.log("filestore purge: emit purge audit failed",
					"tenant_id", tenant, "file_id", object.FileID, "error", eerr)
				continue
			}
			if perr := object.PurgeForCompliance(now); perr != nil {
				// 状态非法（脏数据）时跳过并记日志，不让整批处置失败。
				b.log("filestore purge: force purge skipped",
					"tenant_id", tenant, "file_id", object.FileID, "status", object.Status.String(), "error", perr)
				continue
			}
			if uerr := b.objects.Update(ctx, object); uerr != nil {
				b.log("filestore purge: update object failed",
					"tenant_id", tenant, "file_id", object.FileID, "error", uerr)
				continue
			}
			deleted++
		}
		if len(batch) < batchSize {
			break
		}
	}

	// 释放用量行：读当前用量后按实际字节释放，结果恒为 0（Release 内部夹到 0）。
	if usage, uerr := b.usage.Get(ctx, tenant); uerr == nil && usage.UsedBytes > 0 {
		if err := b.usage.Release(ctx, tenant, usage.UsedBytes, now); err != nil {
			return deleted, translate(err)
		}
	}
	return deleted, nil
}

// log 结构化记录（logger 缺省时静默）。
func (b *TenantPurgeBoundary) log(msg string, args ...any) {
	if b.logger == nil {
		return
	}
	b.logger.Warn(msg, args...)
}

// PlatformTenantID 是 A 端平台级文件的归属租户（与 notification 域同值）。
const PlatformTenantID = "platform"

// PurgeBoundary 是「纯删行」的兜底实现，供不具备对象存储的部署形态使用。
//
// 存在的理由：租户处置的运行前提不能包括「对象存储可用」。若桶不可用，
// 租户处置会永远停在 file_object 边界，租户主行无法删除，反而留下更长
// 时间的数据（合规上更差）。这条路径只删元数据，运维须另行按前缀清理桶
// （runbook filestore.md §3 孤儿对象清理）。
type PurgeMetadataOnlyBoundary struct {
	objects domain.ObjectRepository
	usage   domain.UsageRepository
	clock   domain.Clock
}

// NewPurgeMetadataOnlyBoundary 构造仅删元数据的边界。
func NewPurgeMetadataOnlyBoundary(objects domain.ObjectRepository, usage domain.UsageRepository, clock domain.Clock) (*PurgeMetadataOnlyBoundary, error) {
	if objects == nil || usage == nil || clock == nil {
		return nil, apperr.Internal("filestore metadata-only purge boundary requires repositories and a clock", nil)
	}
	return &PurgeMetadataOnlyBoundary{objects: objects, usage: usage, clock: clock}, nil
}

// Name 返回边界名；与完整边界同名，保证处置报告的 tables 列稳定。
func (b *PurgeMetadataOnlyBoundary) Name() string { return "file_object" }

// Purge 只置 purged 并释放用量。
func (b *PurgeMetadataOnlyBoundary) Purge(ctx context.Context, tenantID string, batchSize int) (int64, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return 0, apperr.BadRequest("purge requires a tenant id")
	}
	if batchSize <= 0 {
		batchSize = 200
	}
	now := b.clock.Now().UTC()
	var (
		deleted int64
		afterID int64
	)
	for {
		batch, err := b.objects.ListByTenant(ctx, tenant, afterID, batchSize)
		if err != nil {
			return deleted, translate(err)
		}
		if len(batch) == 0 {
			break
		}
		for _, object := range batch {
			afterID = object.ID
			if object.Status == domain.StatusPurged {
				continue
			}
			if err := object.Purge(now); err != nil {
				continue
			}
			if err := b.objects.Update(ctx, object); err != nil {
				return deleted, translate(err)
			}
			deleted++
		}
		if len(batch) < batchSize {
			break
		}
	}
	if usage, uerr := b.usage.Get(ctx, tenant); uerr == nil && usage.UsedBytes > 0 {
		if err := b.usage.Release(ctx, tenant, usage.UsedBytes, now); err != nil {
			return deleted, translate(err)
		}
	}
	return deleted, nil
}

// String 返回便于日志的摘要。
func (r SweepReport) String() string {
	return fmt.Sprintf("tickets_expired=%d trash_purged=%d bytes_released=%d failed=%d",
		r.TicketsExpired, r.TrashPurged, r.BytesReleased, r.Failed)
}

// ensureDuration 保证时长非零（配置缺失时的兜底）。
func ensureDuration(value, fallback time.Duration) time.Duration {
	if value <= 0 {
		return fallback
	}
	return value
}
