package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/iam/app"
	"github.com/admin-frame/admin-frame/internal/iam/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/authz"
)

// seedSystemAdminRole 直接落库 system_admin（绕过 CreateRole 写保护）。
func seedSystemAdminRole(t *testing.T, f *fixture) *domain.Role {
	t.Helper()
	role, err := domain.NewRole(domain.NewRoleParams{
		ID:      "role-system-admin",
		Channel: domain.ChannelAdmin,
		Scope:   domain.RoleScopePlatform,
		Code:    authz.RoleCodeSystemAdmin,
		Name:    "System Admin",
		Actor:   "bootstrap",
	})
	if err != nil {
		t.Fatalf("new system_admin role: %v", err)
	}
	perms, err := domain.NewPermissionSet([]iam.PermissionCode{iam.PermRoleRead, iam.PermBindingWrite})
	if err != nil {
		t.Fatalf("permission set: %v", err)
	}
	if err := role.Initialize(perms, nil); err != nil {
		t.Fatalf("initialize role: %v", err)
	}
	if err := f.roles.Save(context.Background(), role, 0); err != nil {
		t.Fatalf("save system_admin: %v", err)
	}
	return role
}

// TestSystemAdminRoleImmutable 验证 system_admin 角色写路径被拒绝。
func TestSystemAdminRoleImmutable(t *testing.T) {
	f := newFixture(t)
	role := seedSystemAdminRole(t, f)
	ctx := context.Background()

	name := "renamed"
	if _, err := f.roleSvc.UpdateRole(ctx, app.UpdateRoleCommand{
		ID: role.ID, Name: &name, Version: role.Version, Actor: "1001", Reason: "test",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("UpdateRole err=%v want forbidden", err)
	}
	if _, _, err := f.roleSvc.ReplacePermissions(ctx, app.ReplacePermissionsCommand{
		ID: role.ID, Permissions: []iam.PermissionCode{iam.PermRoleRead}, Version: role.Version,
		Actor: "1001", Reason: "test",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("ReplacePermissions err=%v want forbidden", err)
	}
	if err := f.roleSvc.DeleteRole(ctx, app.DeleteRoleCommand{
		ID: role.ID, Version: role.Version, Actor: "1001", Reason: "test",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("DeleteRole err=%v want forbidden", err)
	}
	if _, err := f.roleSvc.CreateRole(ctx, app.CreateRoleCommand{
		Channel: domain.ChannelAdmin, Scope: domain.RoleScopePlatform,
		Code: authz.RoleCodeSystemAdmin, Name: "dup", Actor: "1001",
		Permissions: []iam.PermissionCode{iam.PermRoleRead},
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("CreateRole err=%v want forbidden", err)
	}
	found := false
	for _, event := range f.recorder.snapshot() {
		if event.Action == audit.ActionRBACRoleChange && event.Outcome == audit.OutcomeFailure {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected failure audit for system_admin write")
	}
}

// TestRootBindingExclusive 验证 system_admin 独占与根账号不得增删其它角色。
func TestRootBindingExclusive(t *testing.T) {
	f := newFixture(t)
	systemAdmin := seedSystemAdminRole(t, f)
	ops := createRole(t, f, "ops_extra")
	ctx := context.Background()

	rootID := "root-subject"
	if _, err := f.bindingSvc.Bind(ctx, app.BindCommand{
		Channel: domain.ChannelAdmin, SubjectType: domain.SubjectStaff,
		SubjectID: rootID, RoleID: systemAdmin.ID, Actor: "1001",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("first bind system_admin to empty subject err=%v want forbidden", err)
	}

	// 模拟引导已绑定：直接写入绑定记录。
	binding, err := domain.NewBinding(domain.NewBindingParams{
		ID: "bind-root-admin", Channel: domain.ChannelAdmin, SubjectType: domain.SubjectStaff,
		SubjectID: rootID, RoleID: systemAdmin.ID, GrantedBy: "bootstrap",
	})
	if err != nil {
		t.Fatalf("new binding: %v", err)
	}
	if err := binding.ValidateAgainst(systemAdmin, time.Now().UTC()); err != nil {
		t.Fatalf("validate binding: %v", err)
	}
	if err := f.bindings.Save(ctx, binding); err != nil {
		t.Fatalf("save root binding: %v", err)
	}

	// 幂等重绑 system_admin 允许。
	again, err := f.bindingSvc.Bind(ctx, app.BindCommand{
		Channel: domain.ChannelAdmin, SubjectType: domain.SubjectStaff,
		SubjectID: rootID, RoleID: systemAdmin.ID, Actor: "1001",
	})
	if err != nil {
		t.Fatalf("idempotent bind system_admin: %v", err)
	}
	if again.ID != binding.ID {
		t.Fatalf("idempotent bind id=%s want %s", again.ID, binding.ID)
	}

	// 根账号不得增绑其它角色。
	if _, err := f.bindingSvc.Bind(ctx, app.BindCommand{
		Channel: domain.ChannelAdmin, SubjectType: domain.SubjectStaff,
		SubjectID: rootID, RoleID: ops.ID, Actor: "1001",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("bind extra role err=%v want forbidden", err)
	}

	// 禁止解绑 system_admin。
	if err := f.bindingSvc.Unbind(ctx, app.UnbindCommand{
		ID: binding.ID, Actor: "1001", Reason: "test",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("unbind system_admin err=%v want forbidden", err)
	}

	// 禁止把 system_admin 授予他人。
	if _, err := f.bindingSvc.Bind(ctx, app.BindCommand{
		Channel: domain.ChannelAdmin, SubjectType: domain.SubjectStaff,
		SubjectID: "other-subject", RoleID: systemAdmin.ID, Actor: "1001",
	}); bizCode(err) != apperr.CodeForbidden {
		t.Fatalf("grant system_admin to other err=%v want forbidden", err)
	}
}
