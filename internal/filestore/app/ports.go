package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/authz"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// 本文件集中定义用例层的横切件：主体、错误翻译、数据范围、审计发射。
//
// 抽出来的理由：五个 service（upload / download / object / sweep / purge）
// 都要用同一套翻译与同一套越权判定，散落各处必然出现「某个端点忘了
// 判 self 范围」这类漏洞（TEST-03 要覆盖的正是这类遗漏）。

// Principal 是用例层的请求主体。
//
// 从 auth.Principal 剥离而来：app 层不做认证，只消费「已认证的归属」，
// 并显式携带是否 admin 通道，用于决定列表能否跨 owner。
type Principal struct {
	// TenantID 当前生效租户；由 transport 从 auth.Principal.CurrentTenant 取。
	TenantID string
	// OwnerID 主体标识（上传者）。
	OwnerID string
	// Channel 端别（admin / biz / c）。
	Channel string
	// TraceID 请求追踪 ID，写入审计。
	TraceID string
}

// Admin 报告主体是否来自 A 端（运营视图可跨 owner 查看）。
func (p Principal) Admin() bool { return p.Channel == "admin" }

// normalized 校验并归一主体字段；缺租户一律拒绝（fail closed）。
func (p Principal) normalized() (Principal, error) {
	out := p
	out.TenantID = strings.TrimSpace(p.TenantID)
	out.OwnerID = strings.TrimSpace(p.OwnerID)
	out.Channel = strings.TrimSpace(p.Channel)
	if out.TenantID == "" {
		return Principal{}, apperr.Forbidden("no active tenant in token")
	}
	if out.OwnerID == "" {
		return Principal{}, apperr.Unauthorized("authentication required")
	}
	return out, nil
}

// translate 把领域错误翻译为对外错误码（docs/filestore.md §7.3）。
//
// 已经是业务错误（*apperr.AppError）的原样返回，避免二次包装成 50000。
func translate(err error) error {
	if err == nil {
		return nil
	}
	var appErr *apperr.AppError
	if errors.As(err, &appErr) {
		return err
	}
	switch {
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrObjectMissing):
		// 对象尚未上传单独映射 40900：它可重试，与「不存在」处置不同。
		if errors.Is(err, domain.ErrObjectMissing) {
			return apperr.Conflict("object has not been uploaded yet, retry after the upload completes")
		}
		return apperr.NotFound("file not found")
	case errors.Is(err, domain.ErrConflict):
		return apperr.Conflict("file state conflict")
	case errors.Is(err, domain.ErrTypeRejected):
		return apperr.BadRequest("file content type is not allowed")
	case errors.Is(err, domain.ErrSizeRejected):
		return apperr.BadRequest("file size is not allowed")
	case errors.Is(err, domain.ErrQuotaExceeded):
		return apperr.TooManyRequests("storage quota exhausted")
	case errors.Is(err, domain.ErrStorageUnavailable):
		return apperr.Unavailable("object storage is unavailable")
	case errors.Is(err, domain.ErrInvalidArgument):
		return apperr.BadRequest("invalid request")
	default:
		return apperr.Internal("filestore operation failed", err)
	}
}

// enforceScope 校验目标租户在主体数据范围内（ENT-12 第二层）。
//
// 快照缺失（未启用 iam 的单进程部署）放行：功能权限已由中间件挡住；
// 快照存在时越界统一 40300。读用例同样要调用（SEC-14）。
func enforceScope(ctx context.Context, resource, tenantID string) error {
	if err := authz.EnforceFromContext(ctx, resource, tenantID); err != nil {
		return apperr.Forbidden("target tenant outside data scope")
	}
	return nil
}

// auditEmitter 是本域的审计出口封装。
//
// 存在理由有两个：把「EventID 生成 + 必填字段填充」收敛到一处，以及
// 把「审计失败要不要中断」这条规则显式写下来（AUD-03）。
type auditEmitter struct {
	emitter audit.Emitter
	ids     IDGenerator
	service string
	clock   domain.Clock
}

// IDGenerator 是审计事件 ID 与数据库主键生成器（pkg/id.Generator 的子集）。
type IDGenerator interface {
	Next() (int64, error)
	NextString() (string, error)
}

// emit 发射一条成功结果的事件。
func (a *auditEmitter) emit(ctx context.Context, action string, p Principal, resourceID string, attrs map[string]string) error {
	return a.emitOutcome(ctx, action, p, resourceID, audit.OutcomeSuccess, attrs)
}

// emitOutcome 发射指定结果的审计事件。
//
// 顺序要求（§10）：关键动作（上传 / 删除 / 下载）**先审计后返回**，
// 因为签名 URL 一旦下发就无法回收，而审计写失败必须让请求失败。
func (a *auditEmitter) emitOutcome(ctx context.Context, action string, p Principal, resourceID string, outcome audit.Outcome, attrs map[string]string) error {
	if a == nil || a.emitter == nil {
		// 未装配审计（单测形态）：不阻断用例推进。
		return nil
	}
	eventID, err := a.ids.NextString()
	if err != nil {
		return apperr.Internal("audit id generation failed", err)
	}
	channel := strings.TrimSpace(p.Channel)
	if channel == "" {
		channel = "system"
	}
	// 审计 Event 的 channel 枚举不含 system，系统动作归入 worker。
	switch channel {
	case "admin", "biz", "c", "worker":
	default:
		channel = "worker"
	}
	event := audit.Event{
		EventID:      eventID,
		Action:       action,
		ActorID:      firstNonEmpty(p.OwnerID, "system"),
		ActorType:    actorType(p),
		Channel:      channel,
		MerchantID:   p.TenantID,
		ResourceType: "file",
		ResourceID:   resourceID,
		Outcome:      outcome,
		OccurredAt:   a.clock.Now().UTC(),
		TraceID:      firstNonEmpty(p.TraceID, "filestore"),
		Service:      a.service,
	}
	if len(attrs) > 0 {
		event.Attrs = attrs
	}
	if err := a.emitter.Emit(ctx, event); err != nil {
		return apperr.Internal("audit unavailable", err)
	}
	return nil
}

// actorType 由通道推导主体类型（审计报表按类型分桶）。
func actorType(p Principal) string {
	if p.Admin() {
		return "staff"
	}
	if p.OwnerID == "" || p.OwnerID == "system" {
		return "system"
	}
	return "user"
}

// firstNonEmpty 返回首个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// categoryAllowed 校验类别是否在配置白名单内。
func categoryAllowed(cfg config.Config, category domain.Category) error {
	if cfg.AllowsCategory(category.String()) {
		return nil
	}
	return fmt.Errorf("%w: category %q is disabled on this deployment", domain.ErrTypeRejected, category)
}

// nowOr 返回时钟时间；时钟缺失时退化为系统时间（仅测试装配会用）。
func nowOr(clock domain.Clock, fallback time.Time) time.Time {
	if clock == nil {
		return fallback.UTC()
	}
	return clock.Now().UTC()
}
