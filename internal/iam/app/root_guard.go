package app

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/iam/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/authz"
)

// reasonRootImmutable 是根账号 / system_admin 不可变约束的审计原因（§9.4）。
const reasonRootImmutable = "root_account_immutable"

// isSystemAdminRole 报告角色是否为引导用超级管理员角色。
func isSystemAdminRole(role *domain.Role) bool {
	return role != nil && role.Code == authz.RoleCodeSystemAdmin
}

// subjectHasSystemAdmin 报告主体是否持有有效的 system_admin 绑定（视作根账号独占角色）。
func subjectHasSystemAdmin(
	ctx context.Context,
	roles domain.RoleRepository,
	bindings []*domain.Binding,
	now time.Time,
) (bool, error) {
	for _, binding := range bindings {
		if binding == nil || !binding.IsEffective(now) {
			continue
		}
		role, err := roles.FindByID(ctx, binding.RoleID)
		if err != nil {
			if errors.Is(err, apperr.ErrNotFound) {
				continue
			}
			return false, err
		}
		if isSystemAdminRole(role) && !role.IsDeleted() {
			return true, nil
		}
	}
	return false, nil
}

// denySystemAdminRoleWrite 拦截对 system_admin 角色的写操作并写失败审计。
func denySystemAdminRoleWrite(
	ctx context.Context,
	recorder ChangeRecorder,
	builder auditBuilder,
	role *domain.Role,
	actor, operation, reason string,
) error {
	attrs := map[string]string{
		attrOperation: operation,
		attrRoleCode:  role.Code,
		attrRoleID:    role.ID,
	}
	if err := builder.record(ctx, recorder, auditParams{
		action:       audit.ActionRBACRoleChange,
		actor:        actor,
		channel:      string(role.Channel),
		merchantID:   role.MerchantID,
		resourceType: ResourceTypeRole,
		resourceID:   role.ID,
		outcome:      audit.OutcomeFailure,
		reason:       firstNonEmpty(reason, reasonRootImmutable),
		attrs:        attrs,
	}); err != nil {
		return err
	}
	return apperr.Forbidden("system_admin role is immutable")
}

// denyRootBinding 拦截根账号相关绑定变更并写失败审计。
func denyRootBinding(
	ctx context.Context,
	recorder ChangeRecorder,
	builder auditBuilder,
	channel domain.Channel,
	merchantID, subjectType, subjectID, roleID, roleCode, actor, operation, reason string,
) error {
	attrs := map[string]string{
		attrOperation:   operation,
		attrSubjectID:   subjectID,
		attrRoleID:      roleID,
		attrRoleCode:    roleCode,
		attrSubjectType: subjectType,
	}
	resourceID := subjectID
	if roleID != "" {
		resourceID = roleID
	}
	if err := builder.record(ctx, recorder, auditParams{
		action:       audit.ActionRBACBindingChange,
		actor:        actor,
		channel:      string(channel),
		merchantID:   merchantID,
		resourceType: ResourceTypeBinding,
		resourceID:   resourceID,
		outcome:      audit.OutcomeFailure,
		reason:       firstNonEmpty(reason, reasonRootImmutable),
		attrs:        attrs,
	}); err != nil {
		return err
	}
	return apperr.Forbidden("root account binding is immutable")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}
