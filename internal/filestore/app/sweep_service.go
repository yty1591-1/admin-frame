package app

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// SweepDependencies 是 sweep 任务的依赖集合。
type SweepDependencies struct {
	Objects domain.ObjectRepository
	Tickets domain.TicketRepository
	Usage   domain.UsageRepository
	Blobs   domain.BlobStore
	Clock   domain.Clock
	Audit   audit.Emitter
	IDs     IDGenerator
	Logger  *slog.Logger
}

// SweepService 执行四类清理（docs/design/filestore/filestore.md §5.4）。
//
// 只在 worker 注册（与审计保留、导出同宿主）：多副本 API 同时扫描会重复
// 删除对象并重复释放配额，账与桶同时错乱。
type SweepService struct {
	objects domain.ObjectRepository
	tickets domain.TicketRepository
	usage   domain.UsageRepository
	blobs   domain.BlobStore
	clock   domain.Clock
	audit   *auditEmitter
	logger  *slog.Logger
	cfg     config.Config
	bucket  string
}

// NewSweepService 构造 sweep 用例。
func NewSweepService(deps SweepDependencies, opts UploadOptions) (*SweepService, error) {
	switch {
	case deps.Objects == nil:
		return nil, apperr.Internal("filestore sweep service requires an object repository", nil)
	case deps.Tickets == nil:
		return nil, apperr.Internal("filestore sweep service requires a ticket repository", nil)
	case deps.Usage == nil:
		return nil, apperr.Internal("filestore sweep service requires a usage repository", nil)
	case deps.Blobs == nil:
		return nil, apperr.Internal("filestore sweep service requires a blob store", nil)
	case deps.Clock == nil:
		return nil, apperr.Internal("filestore sweep service requires a clock", nil)
	case deps.IDs == nil:
		return nil, apperr.Internal("filestore sweep service requires an id generator", nil)
	}
	bucket := strings.TrimSpace(opts.Bucket)
	if bucket == "" {
		bucket = domain.DefaultBucket
	}
	return &SweepService{
		objects: deps.Objects,
		tickets: deps.Tickets,
		usage:   deps.Usage,
		blobs:   deps.Blobs,
		clock:   deps.Clock,
		audit:   &auditEmitter{emitter: deps.Audit, ids: deps.IDs, service: opts.Service, clock: deps.Clock},
		logger:  deps.Logger,
		cfg:     opts.Config,
		bucket:  bucket,
	}, nil
}

// SweepReport 是单轮清理报告（供日志、指标与运维核对）。
type SweepReport struct {
	// TicketsExpired 过期票据数。
	TicketsExpired int
	// TrashPurged 回收站到期物理删除数。
	TrashPurged int
	// BytesReleased 本轮释放的配额字节。
	BytesReleased int64
	// Failed 失败条目数（对象存储抖动时可非零，不改变其它条目的推进）。
	Failed int
}

// RunOnce 执行一轮清理：过期票据 → 回收站到期。
//
// 每类只取一批（filestore.sweep.batch_size）：一轮处理一小段，靠高频
// ticker 持续推进，避免一次大扫描打满对象存储 QPS（§5.4）。
func (s *SweepService) RunOnce(ctx context.Context) (SweepReport, error) {
	batch := s.cfg.Sweep.BatchSize
	if batch <= 0 {
		batch = config.DefaultSweepBatchSize
	}
	now := s.clock.Now().UTC()

	var report SweepReport
	ticketReport, err := s.expireTickets(ctx, now, batch)
	report.TicketsExpired = ticketReport.TicketsExpired
	report.Failed += ticketReport.Failed
	report.BytesReleased += ticketReport.BytesReleased
	if err != nil {
		return report, err
	}

	trashReport, err := s.purgeTrash(ctx, now, batch)
	report.TrashPurged = trashReport.TrashPurged
	report.Failed += trashReport.Failed
	report.BytesReleased += trashReport.BytesReleased
	if err != nil {
		return report, err
	}
	return report, nil
}

// expireTickets 清理过期票据（含中断分片）。
//
// 顺序：先尽力删对象 / 终止会话，再把票据置 expired，最后释放预占。
// 若先释放预占再删对象，崩溃后会留下「配额已退但对象仍在」的孤儿，
// 且票据已是 expired，sweep 不再重试（§5.4 的幂等前提）。
func (s *SweepService) expireTickets(ctx context.Context, now time.Time, batch int) (SweepReport, error) {
	var report SweepReport
	tickets, err := s.tickets.ListExpired(ctx, now, batch)
	if err != nil {
		return report, translate(err)
	}
	for _, ticket := range tickets {
		if ticket.Mode == domain.ModeMultipart && ticket.UploadID != "" {
			if aerr := s.blobs.AbortMultipart(ctx, s.bucket, ticket.ObjectKey, ticket.UploadID); aerr != nil {
				report.Failed++
				s.log("filestore sweep: abort multipart failed",
					"ticket_id", ticket.TicketID, "error", aerr)
				// 会话未终止则本轮跳过该票据，下一轮重试（不置 expired）。
				continue
			}
		}
		// 单次路径下客户端可能已上传但没 complete，尽力删除对象。
		// 对象不存在不是错误（Delete 幂等）。
		if derr := s.blobs.Delete(ctx, s.bucket, ticket.ObjectKey); derr != nil {
			report.Failed++
			s.log("filestore sweep: delete orphan object failed",
				"ticket_id", ticket.TicketID, "error", derr)
			continue
		}
		if eerr := ticket.Expire(now); eerr != nil {
			report.Failed++
			continue
		}
		if uerr := s.tickets.Update(ctx, ticket); uerr != nil {
			report.Failed++
			s.log("filestore sweep: update ticket failed", "ticket_id", ticket.TicketID, "error", uerr)
			continue
		}
		if rerr := s.usage.Release(ctx, ticket.TenantID, ticket.DeclaredSize, now); rerr != nil {
			report.Failed++
			s.log("filestore sweep: release reservation failed", "ticket_id", ticket.TicketID, "error", rerr)
			continue
		}
		report.TicketsExpired++
		report.BytesReleased += ticket.DeclaredSize
	}
	return report, nil
}

// purgeTrash 物理删除回收站到期对象。
//
// 顺序：先删对象、后置 purged、再释放配额。反序会在桶里留下无法追踪的
// 孤儿（元数据已 purged，没人知道键是什么）。
func (s *SweepService) purgeTrash(ctx context.Context, now time.Time, batch int) (SweepReport, error) {
	var report SweepReport
	objects, err := s.objects.ListTrashExpired(ctx, now, batch)
	if err != nil {
		return report, translate(err)
	}
	for _, object := range objects {
		if derr := s.blobs.Delete(ctx, s.bucket, object.ObjectKey); derr != nil {
			report.Failed++
			s.log("filestore sweep: delete trashed object failed",
				"file_id", object.FileID, "error", derr)
			continue
		}
		// 用系统主体写审计：sweep 没有人类操作者。
		system := Principal{Channel: "worker", OwnerID: "system", TenantID: object.TenantID, TraceID: "sweep"}
		if eerr := s.audit.emit(ctx, audit.ActionFilePurge, system, object.FileID, map[string]string{
			"file_id":    object.FileID,
			"category":   object.Category.String(),
			"reason":     domain.PurgeReasonSweep.String(),
			"size_bytes": strconv.FormatInt(object.SizeBytes, 10),
		}); eerr != nil {
			// 审计失败不推进状态：否则「已删对象无审计」不可接受（AUD-03）。
			report.Failed++
			s.log("filestore sweep: emit purge audit failed", "file_id", object.FileID, "error", eerr)
			continue
		}
		if perr := object.Purge(now); perr != nil {
			report.Failed++
			continue
		}
		if uerr := s.objects.Update(ctx, object); uerr != nil {
			report.Failed++
			s.log("filestore sweep: update purged object failed", "file_id", object.FileID, "error", uerr)
			continue
		}
		if rerr := s.usage.Release(ctx, object.TenantID, object.SizeBytes, now); rerr != nil {
			report.Failed++
			s.log("filestore sweep: release purged usage failed", "file_id", object.FileID, "error", rerr)
			continue
		}
		report.TrashPurged++
		report.BytesReleased += object.SizeBytes
	}
	return report, nil
}

// log 结构化记录（logger 缺省时静默：单测形态不关心日志）。
func (s *SweepService) log(msg string, args ...any) {
	if s.logger == nil {
		return
	}
	s.logger.Warn(msg, args...)
}
