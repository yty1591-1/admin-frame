package bootstrap_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/identity/bootstrap"
	"github.com/admin-frame/admin-frame/internal/testdb"
	"github.com/admin-frame/admin-frame/pkg/password"
)

// TestRecoverRootResetsPasswordAndClearsMFA 在真实 MySQL 夹具上验证离线恢复主路径。
func TestRecoverRootResetsPasswordAndClearsMFA(t *testing.T) {
	database := testdb.MySQL(t)
	sqlDB := database.SQL()
	ctx := context.Background()

	var rootID int64
	if err := sqlDB.QueryRowContext(ctx, `SELECT id FROM identity_account
		WHERE is_root = 1 AND deleted_at IS NULL LIMIT 1`).Scan(&rootID); err != nil {
		t.Fatalf("load root: %v", err)
	}

	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	if _, err := sqlDB.ExecContext(ctx, `INSERT INTO identity_mfa
		(account_id, secret_ciphertext, confirmed_at, last_used_step, version, recovery_code_hashes, created_at, updated_at)
		VALUES (?, ?, NULL, 0, 1, CAST('[]' AS JSON), ?, ?)
		ON DUPLICATE KEY UPDATE secret_ciphertext = VALUES(secret_ciphertext), updated_at = VALUES(updated_at)`,
		rootID, []byte("cipher-fixture"), now, now); err != nil {
		t.Fatalf("seed mfa: %v", err)
	}

	result, err := bootstrap.RecoverRoot(ctx, sqlDB, bootstrap.RecoverOptions{
		Password: "Admin#OfflineRecover1",
		Service:  "root-admin-recover-test",
		Operator: "ci",
		Now:      now,
	})
	if err != nil {
		t.Fatalf("RecoverRoot: %v", err)
	}
	if result.AccountID != rootID {
		t.Fatalf("account_id = %d, want %d", result.AccountID, rootID)
	}
	if result.TemporaryPassword != "Admin#OfflineRecover1" {
		t.Fatalf("temporary password mismatch")
	}
	if !result.MFACleared {
		t.Fatal("MFACleared = false, want true")
	}

	var (
		mustChange int
		status     string
		hash       string
	)
	if err := sqlDB.QueryRowContext(ctx, `SELECT must_change_password, status FROM identity_account WHERE id = ?`,
		rootID).Scan(&mustChange, &status); err != nil {
		t.Fatalf("reload account: %v", err)
	}
	if mustChange != 1 || status != "active" {
		t.Fatalf("account must_change=%d status=%q, want 1/active", mustChange, status)
	}
	if err := sqlDB.QueryRowContext(ctx, `SELECT credential_hash FROM identity_credential
		WHERE account_id = ? AND credential_type = 'password'`, rootID).Scan(&hash); err != nil {
		t.Fatalf("reload credential: %v", err)
	}
	if err := password.Verify(hash, []byte("Admin#OfflineRecover1")); err != nil {
		t.Fatalf("verify new password: %v", err)
	}

	var mfaCount int
	if err := sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM identity_mfa WHERE account_id = ?`, rootID).
		Scan(&mfaCount); err != nil {
		t.Fatalf("count mfa: %v", err)
	}
	if mfaCount != 0 {
		t.Fatalf("mfa rows = %d, want 0", mfaCount)
	}

	var pending int
	if err := sqlDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM async_outbox
		WHERE topic = 'identity.audit' AND aggregate_id = ? AND payload LIKE '%offline_recovery%'`,
		strconv.FormatInt(rootID, 10)).Scan(&pending); err != nil {
		t.Fatalf("count audit outbox: %v", err)
	}
	if pending < 1 {
		t.Fatal("expected recover audit outbox event")
	}

	// 二次恢复仍应成功（幂等运维场景）。
	result2, err := bootstrap.RecoverRoot(ctx, sqlDB, bootstrap.RecoverOptions{
		Password: "Admin#OfflineRecover2",
		Service:  "root-admin-recover-test",
		Now:      now.Add(time.Minute),
	})
	if err != nil {
		t.Fatalf("RecoverRoot second: %v", err)
	}
	if result2.MFACleared {
		t.Fatal("second recover should not report MFA cleared")
	}
}
