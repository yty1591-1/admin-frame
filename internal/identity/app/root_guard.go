package app

import (
	"context"

	"github.com/admin-frame/admin-frame/internal/identity/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// 根账号不可变约束的审计原因（配置台设计 §9.4 / §7 第 15 项）。
const reasonRootImmutable = "root_account_immutable"

// rejectRootAccountMutation 拦截针对根账号的禁止处置；非根账号直接放行。
//
// 任何人（含根账号本人）均不可对根账号执行该操作。拒绝前写失败审计；
// emit 返回错误时 fail-closed（不继续业务）。
func rejectRootAccountMutation(
	ctx context.Context,
	account *domain.Account,
	emit func(ctx context.Context, action, actorID, merchantID, resourceType, resourceID string,
		outcome audit.Outcome, reason, traceID string, attrs map[string]string) error,
	actorID, traceID, action, operation string,
) error {
	if account == nil || !account.IsRoot {
		return nil
	}
	attrs := map[string]string{"operation": operation}
	if emit != nil {
		if err := emit(ctx, action, actorID, account.MerchantID, "account", account.ID,
			audit.OutcomeFailure, reasonRootImmutable, traceID, attrs); err != nil {
			return err
		}
	}
	return apperr.Forbidden("root account is immutable")
}

// rejectRootMutation 拦截针对根账号的禁止处置；非根账号直接放行。
func (s *AccountService) rejectRootMutation(
	ctx context.Context,
	actor SessionActor,
	account *domain.Account,
	action, operation string,
) error {
	return rejectRootAccountMutation(ctx, account, s.auth.emitAudit,
		actor.AccountID, actor.TraceID, action, operation)
}
