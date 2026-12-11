package app_test

import (
	"context"
	"testing"

	"github.com/admin-frame/admin-frame/internal/identity/app"
	"github.com/admin-frame/admin-frame/internal/identity/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// markRoot 将账号标记为根账号并落库。
func markRoot(t *testing.T, f *authFixture, accountID string) {
	t.Helper()
	ctx := context.Background()
	account, err := f.accounts.FindByID(ctx, accountID)
	if err != nil {
		t.Fatalf("load account: %v", err)
	}
	expected := account.Version
	account.IsRoot = true
	if err := f.accounts.Save(ctx, account, expected); err != nil {
		t.Fatalf("mark root: %v", err)
	}
}

// TestAccountServiceRejectsRootMutations 覆盖根账号不可变约束（§9.4）。
func TestAccountServiceRejectsRootMutations(t *testing.T) {
	ctx := context.Background()
	capture := &captureEmitter{}
	f := newAuthFixture(t, domain.ChannelAdmin, withCapture(capture))
	f.seedAccount(t, "acct-root", "root@example.com", "Root#Passw0rd12")
	f.seedAccount(t, "acct-op", "ops@example.com", "Ops#Passw0rd12")
	markRoot(t, f, "acct-root")

	svc, err := app.NewAccountService(f.svc)
	if err != nil {
		t.Fatalf("new account service: %v", err)
	}
	actor := app.SessionActor{AccountID: "acct-op", TraceID: "trace-root"}

	t.Run("disable", func(t *testing.T) {
		requireAppCode(t, svc.Disable(ctx, app.AccountOperationInput{
			Actor: actor, TargetAccountID: "acct-root", Reason: "test",
		}), apperr.CodeForbidden)
	})
	t.Run("lock", func(t *testing.T) {
		requireAppCode(t, svc.Lock(ctx, app.LockAccountInput{
			AccountOperationInput: app.AccountOperationInput{
				Actor: actor, TargetAccountID: "acct-root", Reason: "test",
			},
		}), apperr.CodeForbidden)
	})
	t.Run("delete", func(t *testing.T) {
		requireAppCode(t, svc.Delete(ctx, app.AccountOperationInput{
			Actor: actor, TargetAccountID: "acct-root", Reason: "test",
		}), apperr.CodeForbidden)
	})
	t.Run("reset_password", func(t *testing.T) {
		_, err := svc.ResetPassword(ctx, app.AccountOperationInput{
			Actor: actor, TargetAccountID: "acct-root", Reason: "test",
		})
		requireAppCode(t, err, apperr.CodeForbidden)
	})
	t.Run("reset_mfa", func(t *testing.T) {
		requireAppCode(t, svc.ResetMFA(ctx, app.AccountOperationInput{
			Actor: actor, TargetAccountID: "acct-root", Reason: "test",
		}), apperr.CodeForbidden)
	})
	t.Run("revoke_sessions", func(t *testing.T) {
		requireAppCode(t, svc.RevokeTargetSessions(ctx, app.AccountOperationInput{
			Actor: actor, TargetAccountID: "acct-root", Reason: "test",
		}), apperr.CodeForbidden)
	})
	t.Run("restore", func(t *testing.T) {
		requireAppCode(t, svc.Restore(ctx, app.AccountOperationInput{
			Actor: actor, TargetAccountID: "acct-root", Reason: "test",
		}), apperr.CodeForbidden)
	})
	t.Run("self_password_change_allowed", func(t *testing.T) {
		login := f.login(t, "root@example.com", "Root#Passw0rd12")
		if err := svc.ChangePassword(ctx, app.ChangePasswordInput{
			Actor:       app.SessionActor{AccountID: login.AccountID, SessionID: login.SessionID, TraceID: "trace-self"},
			OldPassword: "Root#Passw0rd12",
			NewPassword: "Root#Passw0rd99",
		}); err != nil {
			t.Fatalf("root self password change: %v", err)
		}
	})
	t.Run("get_exposes_is_root", func(t *testing.T) {
		detail, err := svc.Get(ctx, actor, "acct-root")
		if err != nil {
			t.Fatalf("get root: %v", err)
		}
		if !detail.IsRoot {
			t.Fatal("expected is_root=true")
		}
	})

	failed := capture.byAction(audit.ActionAuthAccountDisabled)
	if len(failed) == 0 || failed[0].Outcome != audit.OutcomeFailure {
		t.Fatalf("expected failure audit for disable, got %+v", capture.snapshot())
	}
}
