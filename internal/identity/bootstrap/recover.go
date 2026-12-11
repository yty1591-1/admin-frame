package bootstrap

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/pkg/password"
)

const (
	// recoverActorID 离线恢复审计的系统操作者标识。
	recoverActorID = "system:root-admin-recover"
	// recoverDefaultPasswordLength 与 identity 临时口令默认长度对齐。
	recoverDefaultPasswordLength = 20
)

// 临时口令字符集：剔除易混淆字符（0/O、1/l/I）。
var (
	recoverPasswordClasses = []string{
		"abcdefghjkmnpqrstuvwxyz",
		"ABCDEFGHJKMNPQRSTUVWXYZ",
		"23456789",
		"!@#$%^&*-_=+",
	}
	recoverPasswordAlphabet = strings.Join(recoverPasswordClasses, "")
)

// RecoverOptions 是根账号离线恢复的可调参数。
type RecoverOptions struct {
	// Password 可选临时口令明文；空则命令内生成。函数返回前清空调用方传入的副本。
	// 禁止写入日志或审计。
	Password string
	// Service 写入审计事件的服务名，通常取 CLI 二进制名。
	Service string
	// Operator 可选运维标识（工单号 / 值班名），仅写入审计 attrs，不得含口令。
	Operator string
	// Now 注入时钟，零值取当前 UTC 时间。
	Now time.Time
}

// RecoverResult 描述本次离线恢复结果。
type RecoverResult struct {
	// AccountID 根账号主键。
	AccountID int64
	// TemporaryPassword 一次性临时口令；仅本次返回，调用方须立即交付并丢弃内存副本。
	TemporaryPassword string
	// MFACleared 为 true 表示本次删除了 MFA 登记。
	MFACleared bool
	// SessionsRevoked 撤销的 active/rotated 会话条数。
	SessionsRevoked int
	// Reenabled 为 true 表示恢复前账号处于 disabled 或仍在锁定期，已强制恢复为 active。
	Reenabled bool
}

// RecoverRoot 离线重置根账号：写入临时口令、强制改密、清除 MFA、撤销会话并写审计。
//
// 不依赖主体加密密钥：只改口令哈希、账号标记与会话/MFA 表。库中无根账号时失败，
// 不创建账号（创建仍走 EnsureAdmin）。软删根账号不可恢复，须人工查库。
func RecoverRoot(ctx context.Context, sqlDB *sql.DB, opts RecoverOptions) (RecoverResult, error) {
	if sqlDB == nil {
		return RecoverResult{}, errors.New("bootstrap: nil *sql.DB")
	}

	service := strings.TrimSpace(opts.Service)
	if service == "" {
		service = "root-admin-recover"
	}
	operator := strings.TrimSpace(opts.Operator)
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	accountID, status, lockedUntil, err := loadRootAccount(ctx, sqlDB)
	if err != nil {
		return RecoverResult{}, err
	}
	reenabled := status != "active" || (lockedUntil.Valid && lockedUntil.Time.After(now))

	plain, err := resolveRecoverPassword(opts.Password)
	opts.Password = ""
	defer clearBytes(plain)
	if err != nil {
		return RecoverResult{}, err
	}

	passwordHash, err := password.Hash(plain)
	if err != nil {
		return RecoverResult{}, fmt.Errorf("bootstrap: hash recover password: %w", err)
	}

	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return RecoverResult{}, fmt.Errorf("bootstrap: begin recover tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 事务内再锁定根账号行，避免与并发引导/恢复交错。
	var (
		txStatus      string
		txLockedUntil sql.NullTime
		txVersion     int64
	)
	if err := tx.QueryRowContext(ctx, `SELECT id, status, locked_until, version FROM identity_account
		WHERE is_root = 1 AND deleted_at IS NULL LIMIT 1 FOR UPDATE`).
		Scan(&accountID, &txStatus, &txLockedUntil, &txVersion); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return RecoverResult{}, errors.New("bootstrap: root account not found; run EnsureAdmin first")
		}
		return RecoverResult{}, fmt.Errorf("bootstrap: lock root account: %w", err)
	}
	reenabled = txStatus != "active" || (txLockedUntil.Valid && txLockedUntil.Time.After(now))

	if err := replacePasswordCredential(ctx, tx, accountID, passwordHash, now); err != nil {
		return RecoverResult{}, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE identity_account
		SET status = 'active', locked_until = NULL, must_change_password = 1,
		    password_updated_at = ?, token_version = token_version + 1,
		    version = version + 1, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL`, now, now, accountID); err != nil {
		return RecoverResult{}, fmt.Errorf("bootstrap: update root account: %w", err)
	}

	mfaCleared, err := clearRootMFA(ctx, tx, accountID)
	if err != nil {
		return RecoverResult{}, err
	}

	sessionsRevoked, err := revokeRootSessions(ctx, tx, accountID, now)
	if err != nil {
		return RecoverResult{}, err
	}

	if err := writeRecoverAudit(ctx, tx, accountID, service, operator, mfaCleared, sessionsRevoked, reenabled, now); err != nil {
		return RecoverResult{}, err
	}

	if err := tx.Commit(); err != nil {
		return RecoverResult{}, fmt.Errorf("bootstrap: commit recover: %w", err)
	}

	// string(plain) 拷贝底层字节；随后 defer clearBytes 只清零缓冲，不影响返回值。
	return RecoverResult{
		AccountID:         accountID,
		TemporaryPassword: string(plain),
		MFACleared:        mfaCleared,
		SessionsRevoked:   sessionsRevoked,
		Reenabled:         reenabled,
	}, nil
}

func loadRootAccount(ctx context.Context, sqlDB *sql.DB) (int64, string, sql.NullTime, error) {
	var (
		id          int64
		status      string
		lockedUntil sql.NullTime
	)
	err := sqlDB.QueryRowContext(ctx, `SELECT id, status, locked_until FROM identity_account
		WHERE is_root = 1 AND deleted_at IS NULL LIMIT 1`).Scan(&id, &status, &lockedUntil)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, "", sql.NullTime{}, errors.New("bootstrap: root account not found; run EnsureAdmin first")
	case err != nil:
		return 0, "", sql.NullTime{}, fmt.Errorf("bootstrap: load root account: %w", err)
	default:
		return id, status, lockedUntil, nil
	}
}

func resolveRecoverPassword(provided string) ([]byte, error) {
	if strings.TrimSpace(provided) != "" {
		plain := []byte(provided)
		if err := validateBootstrapPassword(plain); err != nil {
			clearBytes(plain)
			return nil, err
		}
		return plain, nil
	}
	temporary, err := generateRecoverPassword(recoverDefaultPasswordLength)
	if err != nil {
		return nil, err
	}
	return []byte(temporary), nil
}

// generateRecoverPassword 生成满足复杂度要求的临时口令。
func generateRecoverPassword(length int) (string, error) {
	if length <= 0 {
		length = recoverDefaultPasswordLength
	}
	if length < minBootstrapPasswordRunes {
		length = minBootstrapPasswordRunes
	}
	runes := make([]byte, 0, length)
	for _, class := range recoverPasswordClasses {
		idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(class))))
		if err != nil {
			return "", fmt.Errorf("bootstrap: generate recover password: %w", err)
		}
		runes = append(runes, class[idx.Int64()])
	}
	for len(runes) < length {
		idx, err := rand.Int(rand.Reader, big.NewInt(int64(len(recoverPasswordAlphabet))))
		if err != nil {
			return "", fmt.Errorf("bootstrap: generate recover password: %w", err)
		}
		runes = append(runes, recoverPasswordAlphabet[idx.Int64()])
	}
	for i := len(runes) - 1; i > 0; i-- {
		idx, err := rand.Int(rand.Reader, big.NewInt(int64(i+1)))
		if err != nil {
			return "", fmt.Errorf("bootstrap: shuffle recover password: %w", err)
		}
		j := idx.Int64()
		runes[i], runes[j] = runes[j], runes[i]
	}
	if utf8.RuneCount(runes) < minBootstrapPasswordRunes {
		return "", errors.New("bootstrap: generated recover password too short")
	}
	return string(runes), nil
}

func replacePasswordCredential(ctx context.Context, tx *sql.Tx, accountID int64, passwordHash string, now time.Time) error {
	if strings.TrimSpace(passwordHash) == "" {
		return errors.New("bootstrap: password hash is required")
	}
	result, err := tx.ExecContext(ctx, `UPDATE identity_credential
		SET credential_hash = ?, algorithm = 'argon2id', updated_at = ?
		WHERE account_id = ? AND credential_type = 'password'`,
		passwordHash, now, accountID)
	if err != nil {
		return fmt.Errorf("bootstrap: update credential: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("bootstrap: credential rows affected: %w", err)
	}
	if affected > 0 {
		return nil
	}
	credentialID, err := newRecoverNumericID()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO identity_credential
		(id, account_id, credential_type, credential_hash, algorithm, created_at, updated_at)
		VALUES (?, ?, 'password', ?, 'argon2id', ?, ?)`,
		credentialID, accountID, passwordHash, now, now,
	); err != nil {
		return fmt.Errorf("bootstrap: insert credential: %w", err)
	}
	return nil
}

func clearRootMFA(ctx context.Context, tx *sql.Tx, accountID int64) (bool, error) {
	result, err := tx.ExecContext(ctx, `DELETE FROM identity_mfa WHERE account_id = ?`, accountID)
	if err != nil {
		return false, fmt.Errorf("bootstrap: clear mfa: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("bootstrap: mfa rows affected: %w", err)
	}
	return affected > 0, nil
}

func revokeRootSessions(ctx context.Context, tx *sql.Tx, accountID int64, now time.Time) (int, error) {
	const reason = "admin"
	result, err := tx.ExecContext(ctx, `UPDATE identity_session
		SET status = 'revoked', revoked_at = ?, revoked_reason = ?, updated_at = ?, version = version + 1
		WHERE account_id = ? AND status IN ('active', 'rotated')`,
		now, reason, now, accountID)
	if err != nil {
		return 0, fmt.Errorf("bootstrap: revoke sessions: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("bootstrap: session rows affected: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE identity_session_family
		SET status = 'revoked', revoked_at = ?, revoked_reason = ?, updated_at = ?, version = version + 1
		WHERE account_id = ? AND status = 'active'`,
		now, reason, now, accountID); err != nil {
		return 0, fmt.Errorf("bootstrap: revoke session families: %w", err)
	}
	return int(affected), nil
}

func writeRecoverAudit(
	ctx context.Context,
	tx *sql.Tx,
	accountID int64,
	service, operator string,
	mfaCleared bool,
	sessionsRevoked int,
	reenabled bool,
	now time.Time,
) error {
	eventID, err := newRecoverEventID()
	if err != nil {
		return err
	}
	payload, err := recoverAuditPayload(eventID, accountID, service, operator, mfaCleared, sessionsRevoked, reenabled, now)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO async_outbox
		(id, topic, event_type, version, tenant_id, aggregate_type, aggregate_id,
		 idempotency_key, trace_id, payload, status, attempts, next_retry_at, last_error,
		 occurred_at, created_at, updated_at)
		VALUES (?, ?, ?, 'v1', '', 'account', ?, ?, ?, ?, 'pending', 0, NULL, '',
		        ?, ?, ?)`,
		eventID, auditTopic, auditEventType, strconv.FormatInt(accountID, 10),
		eventID, eventID, payload, now, now, now,
	); err != nil {
		return fmt.Errorf("bootstrap: insert recover audit: %w", err)
	}
	return nil
}

// recoverAuditPayload 构造离线恢复审计载荷；attrs 必须全为字符串。
func recoverAuditPayload(
	eventID string,
	accountID int64,
	service, operator string,
	mfaCleared bool,
	sessionsRevoked int,
	reenabled bool,
	now time.Time,
) ([]byte, error) {
	attrs := map[string]string{
		"root_admin":        "true",
		"offline_recovery":  "true",
		"mfa_cleared":       strconv.FormatBool(mfaCleared),
		"sessions_revoked":  strconv.Itoa(sessionsRevoked),
		"account_reenabled": strconv.FormatBool(reenabled),
		// 键名不得含 "password=" 片段：AUD-08 的敏感字段过滤按 key=value 匹配。
		"initial_credential_reset": "true",
	}
	if operator != "" {
		attrs["operator"] = operator
	}
	payload, err := json.Marshal(map[string]any{
		"event_id":      eventID,
		"action":        "auth.password.reset",
		"actor_id":      recoverActorID,
		"actor_type":    "system",
		"channel":       bootstrapChannel,
		"resource_type": "account",
		"resource_id":   strconv.FormatInt(accountID, 10),
		"outcome":       "success",
		"occurred_at":   now.Format("2006-01-02T15:04:05.000Z"),
		"trace_id":      eventID,
		"service":       service,
		"attrs":         attrs,
	})
	if err != nil {
		return nil, fmt.Errorf("bootstrap: encode recover audit payload: %w", err)
	}
	return payload, nil
}

func newRecoverEventID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("bootstrap: generate recover event id: %w", err)
	}
	return "recover-" + hex.EncodeToString(buf[:]), nil
}

func newRecoverNumericID() (int64, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return 0, fmt.Errorf("bootstrap: generate credential id: %w", err)
	}
	id := int64(binary.BigEndian.Uint64(buf[:]) & 0x7fffffffffffffff)
	if id == 0 {
		id = 1
	}
	return id, nil
}
