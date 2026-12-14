// Package bootstrap 在配置台启动时幂等创建根管理员账号，并提供离线恢复入口。
//
// 迁移脚本无法用应用密钥加密登录主体，因此账号、密码凭据、角色绑定与审计事件
// 由 config-api 在身份密钥就绪后于同一事务内写入。重复启动不覆盖已有根账号、
// 改密或重复写审计。主体与初始口令由部署变量注入，禁止写死演练凭据。
// 根账号口令 / MFA 丢失时由 RecoverRoot（cmd/root-admin-recover）离线重置，
// 不提供在线找回。
package bootstrap

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/identity/domain"
	"github.com/admin-frame/admin-frame/internal/identity/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/pkg/password"
)

const (
	// 固定主键沿用原 000005 迁移的保留段，避免与运行时雪花 ID 冲突。
	bootstrapAccountID    int64 = 1900000000000000002
	bootstrapCredentialID int64 = 1900000000000000003
	bootstrapBindingID    int64 = 1900000000000000200
	bootstrapEventID            = "1900000000000000300"

	// bootstrapChannel / bootstrapMerchantID 固定为 A 端平台账号。
	bootstrapChannel    = "admin"
	bootstrapMerchantID = ""

	// 与 identity 默认密码策略下限对齐（见 app.DefaultPasswordMinLength）。
	minBootstrapPasswordRunes = 12
	maxBootstrapPasswordRunes = 128

	auditTopic       = "identity.audit"
	auditEventType   = "audit.event"
	auditTraceID     = "bootstrap-admin"
	bootstrapActorID = "system:bootstrap"
)

// Options 是根管理员引导的可调参数。
type Options struct {
	// Subject 登录主体；必填，写入前统一 trim + 小写。
	Subject string
	// Password 初始口令明文；仅在创建根账号时使用，函数返回前会清空调用方传入的副本。
	// 已有根账号时忽略。禁止写入日志或审计。
	Password string
	// DisplayName 根账号展示昵称快照源；空则使用默认「根管理员」。
	// 仅在账号尚无昵称时写入，不覆盖用户已改昵称。
	DisplayName string
	// Service 写入审计事件的服务名，通常取 cfg.Service。
	Service string
	// Now 注入时钟，零值取当前 UTC 时间。
	Now time.Time
}

// Result 描述本次引导结果。
type Result struct {
	// AccountID 管理员账号主键。
	AccountID int64
	// Created 为 true 表示本次新建了账号；false 表示复用已有根账号。
	Created bool
}

// HasRootAccount 报告库中是否已有根账号（未软删）。
func HasRootAccount(ctx context.Context, sqlDB *sql.DB) (bool, error) {
	if sqlDB == nil {
		return false, errors.New("bootstrap: nil *sql.DB")
	}
	var id int64
	err := sqlDB.QueryRowContext(ctx, `SELECT id FROM identity_account
		WHERE is_root = 1 AND deleted_at IS NULL LIMIT 1`).Scan(&id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("bootstrap: query root account: %w", err)
	default:
		return true, nil
	}
}

// EnsureAdmin 在单事务内幂等创建根管理员。
//
// protector 必填：缺少保护器时无法计算 subject_index 与密文，调用方应显式失败。
// 库中已有根账号时忽略 Subject/Password，直接返回已有账号。
// 前置：migrations 已全部执行（尤其 system_admin 与 is_root 列）。
func EnsureAdmin(ctx context.Context, sqlDB *sql.DB, protector persistence.SubjectProtector, opts Options) (Result, error) {
	if sqlDB == nil {
		return Result{}, errors.New("bootstrap: nil *sql.DB")
	}
	if protector == nil {
		return Result{}, errors.New("bootstrap: subject protector is required")
	}

	exists, err := HasRootAccount(ctx, sqlDB)
	if err != nil {
		return Result{}, err
	}
	if exists {
		rootID, rootErr := findRootAccountID(ctx, sqlDB)
		if rootErr != nil {
			return Result{}, rootErr
		}
		if _, fillErr := EnsureRootDisplayName(ctx, sqlDB, opts.DisplayName); fillErr != nil {
			return Result{}, fillErr
		}
		return Result{AccountID: rootID, Created: false}, nil
	}

	subject := domain.NormalizeSubject(opts.Subject)
	if subject == "" {
		return Result{}, errors.New("bootstrap: subject is required when no root account exists")
	}
	if len(subject) > domain.MaxSubjectLen {
		return Result{}, fmt.Errorf("bootstrap: subject exceeds %d bytes", domain.MaxSubjectLen)
	}

	passwordPlain := []byte(opts.Password)
	opts.Password = ""
	defer clearBytes(passwordPlain)
	if err := validateBootstrapPassword(passwordPlain); err != nil {
		return Result{}, err
	}
	passwordHash, err := password.Hash(passwordPlain)
	if err != nil {
		return Result{}, fmt.Errorf("bootstrap: hash password: %w", err)
	}
	clearBytes(passwordPlain)

	service := opts.Service
	if service == "" {
		service = "identity"
	}
	index := protector.Index(domain.ChannelAdmin, bootstrapMerchantID, subject)
	if index == "" {
		return Result{}, errors.New("bootstrap: subject index is empty")
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()

	accountID := bootstrapAccountID

	tx, err := sqlDB.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, fmt.Errorf("bootstrap: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// 事务内再查一次根账号，避免并发双建。
	var existingRoot int64
	rootErr := tx.QueryRowContext(ctx, `SELECT id FROM identity_account
		WHERE is_root = 1 AND deleted_at IS NULL LIMIT 1`).Scan(&existingRoot)
	switch {
	case rootErr == nil:
		if err := tx.Commit(); err != nil {
			return Result{}, fmt.Errorf("bootstrap: commit: %w", err)
		}
		if _, fillErr := EnsureRootDisplayName(ctx, sqlDB, opts.DisplayName); fillErr != nil {
			return Result{}, fillErr
		}
		return Result{AccountID: existingRoot, Created: false}, nil
	case !errors.Is(rootErr, sql.ErrNoRows):
		return Result{}, fmt.Errorf("bootstrap: recheck root: %w", rootErr)
	}

	displayName := resolveRootDisplayName(opts.DisplayName)
	created, err := ensureAccount(ctx, tx, protector, accountID, index, subject, displayName, now)
	if err != nil {
		return Result{}, err
	}
	if !created {
		existingID, existingErr := findAccountID(ctx, tx, index)
		if existingErr != nil {
			return Result{}, existingErr
		}
		accountID = existingID
		if markErr := markRoot(ctx, tx, accountID, now); markErr != nil {
			return Result{}, markErr
		}
	}

	if err := ensureCredential(ctx, tx, accountID, passwordHash, now); err != nil {
		return Result{}, err
	}

	roleID, err := findSystemAdminRole(ctx, tx)
	if err != nil {
		return Result{}, err
	}
	if err := ensureBinding(ctx, tx, accountID, roleID, now); err != nil {
		return Result{}, err
	}
	if created {
		if err := writeAudit(ctx, tx, accountID, index, service, now); err != nil {
			return Result{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Result{}, fmt.Errorf("bootstrap: commit: %w", err)
	}
	// 复用已有账号（非新建）时补齐空昵称；新建路径 INSERT 已写入，UPDATE 影响 0 行。
	if _, fillErr := EnsureRootDisplayName(ctx, sqlDB, opts.DisplayName); fillErr != nil {
		return Result{}, fillErr
	}
	return Result{AccountID: accountID, Created: created}, nil
}

func findRootAccountID(ctx context.Context, sqlDB *sql.DB) (int64, error) {
	var id int64
	if err := sqlDB.QueryRowContext(ctx, `SELECT id FROM identity_account
		WHERE is_root = 1 AND deleted_at IS NULL LIMIT 1`).Scan(&id); err != nil {
		return 0, fmt.Errorf("bootstrap: load root account id: %w", err)
	}
	return id, nil
}

func validateBootstrapPassword(plain []byte) error {
	length := utf8.RuneCount(plain)
	if length < minBootstrapPasswordRunes {
		return fmt.Errorf("bootstrap: password must be at least %d characters", minBootstrapPasswordRunes)
	}
	if length > maxBootstrapPasswordRunes || len(plain) > password.MaxPasswordBytes {
		return fmt.Errorf("bootstrap: password must be at most %d characters", maxBootstrapPasswordRunes)
	}
	if characterClasses(string(plain)) < 3 {
		return errors.New("bootstrap: password must contain at least three of lowercase, uppercase, digit and symbol")
	}
	return nil
}

func characterClasses(plain string) int {
	var lower, upper, digit, other bool
	for _, r := range plain {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		default:
			other = true
		}
	}
	n := 0
	if lower {
		n++
	}
	if upper {
		n++
	}
	if digit {
		n++
	}
	if other {
		n++
	}
	return n
}

func clearBytes(buf []byte) {
	for i := range buf {
		buf[i] = 0
	}
}

// ensureAccount 在账号不存在时创建根账号；存在时返回 false。软删账号视为已占用唯一键，直接报错。
func ensureAccount(ctx context.Context, tx *sql.Tx, protector persistence.SubjectProtector, accountID int64, index, subject, displayName string, now time.Time) (bool, error) {
	var (
		existingID    int64
		existingIndex string
		deletedAt     sql.NullTime
	)
	err := tx.QueryRowContext(ctx, `SELECT id, subject_index, deleted_at FROM identity_account
		WHERE id = ? LIMIT 1`, accountID).Scan(&existingID, &existingIndex, &deletedAt)
	switch {
	case err == nil:
		if deletedAt.Valid {
			return false, fmt.Errorf("bootstrap: bootstrap account %d is soft-deleted", existingID)
		}
		if existingIndex != index {
			ciphertext, encErr := protector.Encrypt(strconv.FormatInt(accountID, 10), subject)
			if encErr != nil {
				return false, fmt.Errorf("bootstrap: re-encrypt subject: %w", encErr)
			}
			if _, execErr := tx.ExecContext(ctx, `UPDATE identity_account
				SET subject_index = ?, subject_ciphertext = ?, is_root = 1, updated_at = ?
				WHERE id = ?`, index, ciphertext, now, accountID); execErr != nil {
				return false, fmt.Errorf("bootstrap: refresh subject protection: %w", execErr)
			}
		} else if markErr := markRoot(ctx, tx, accountID, now); markErr != nil {
			return false, markErr
		}
		return false, nil
	case !errors.Is(err, sql.ErrNoRows):
		return false, fmt.Errorf("bootstrap: query account by id: %w", err)
	}

	err = tx.QueryRowContext(ctx, `SELECT id, deleted_at FROM identity_account
		WHERE channel = ? AND merchant_id = ? AND subject_index = ? LIMIT 1`,
		bootstrapChannel, bootstrapMerchantID, index).Scan(&existingID, &deletedAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		ciphertext, encErr := protector.Encrypt(strconv.FormatInt(accountID, 10), subject)
		if encErr != nil {
			return false, fmt.Errorf("bootstrap: encrypt subject: %w", encErr)
		}
		if _, execErr := tx.ExecContext(ctx, `INSERT INTO identity_account
			(id, channel, subject_index, subject_ciphertext, display_name, status,
			 token_version, version, merchant_id, password_updated_at, locked_until,
			 must_change_password, is_root, created_at, updated_at, deleted_at)
			VALUES (?, ?, ?, ?, ?, 'active', 1, 1, ?, ?, NULL, 1, 1, ?, ?, NULL)`,
			accountID, bootstrapChannel, index, ciphertext, displayName, bootstrapMerchantID, now, now, now,
		); execErr != nil {
			return false, fmt.Errorf("bootstrap: insert account: %w", execErr)
		}
		return true, nil
	case err != nil:
		return false, fmt.Errorf("bootstrap: query account: %w", err)
	case deletedAt.Valid:
		return false, fmt.Errorf("bootstrap: subject is already owned by a deleted account %d", existingID)
	default:
		return false, nil
	}
}

func markRoot(ctx context.Context, tx *sql.Tx, accountID int64, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `UPDATE identity_account
		SET is_root = 1, updated_at = ? WHERE id = ? AND deleted_at IS NULL`, now, accountID); err != nil {
		return fmt.Errorf("bootstrap: mark root: %w", err)
	}
	return nil
}

func findAccountID(ctx context.Context, tx *sql.Tx, index string) (int64, error) {
	var id int64
	if err := tx.QueryRowContext(ctx, `SELECT id FROM identity_account
		WHERE channel = ? AND merchant_id = ? AND subject_index = ? LIMIT 1`,
		bootstrapChannel, bootstrapMerchantID, index).Scan(&id); err != nil {
		return 0, fmt.Errorf("bootstrap: query account id: %w", err)
	}
	return id, nil
}

// ensureCredential 仅在账号尚无密码凭据时写入口令哈希；已有凭据不覆盖。
func ensureCredential(ctx context.Context, tx *sql.Tx, accountID int64, passwordHash string, now time.Time) error {
	if strings.TrimSpace(passwordHash) == "" {
		return errors.New("bootstrap: password hash is required")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO identity_credential
		(id, account_id, credential_type, credential_hash, algorithm, created_at, updated_at)
		SELECT ?, ?, 'password', ?, 'argon2id', ?, ?
		WHERE NOT EXISTS (
			SELECT 1 FROM identity_credential c
			WHERE c.account_id = ? AND c.credential_type = 'password')`,
		bootstrapCredentialID, accountID, passwordHash, now, now, accountID,
	); err != nil {
		return fmt.Errorf("bootstrap: insert credential: %w", err)
	}
	return nil
}

func findSystemAdminRole(ctx context.Context, tx *sql.Tx) (int64, error) {
	var roleID int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM iam_role
		WHERE channel = ? AND merchant_id = ? AND code = 'system_admin' AND deleted_at IS NULL
		LIMIT 1`, bootstrapChannel, bootstrapMerchantID).Scan(&roleID)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, errors.New("bootstrap: system_admin role is missing; apply migrations first")
	}
	if err != nil {
		return 0, fmt.Errorf("bootstrap: query system_admin role: %w", err)
	}
	return roleID, nil
}

func ensureBinding(ctx context.Context, tx *sql.Tx, accountID, roleID int64, now time.Time) error {
	subjectID := strconv.FormatInt(accountID, 10)
	if _, err := tx.ExecContext(ctx, `INSERT INTO iam_role_binding
		(id, channel, subject_type, subject_id, merchant_id, role_id,
		 expires_at, granted_by, created_at, revoked_at, revoked_by, revoke_reason)
		SELECT ?, ?, 'staff', ?, ?, ?, NULL, ?, ?, NULL, '', ''
		WHERE NOT EXISTS (
			SELECT 1 FROM iam_role_binding b
			WHERE b.channel = ? AND b.subject_type = 'staff' AND b.subject_id = ?
			  AND b.merchant_id = ? AND b.role_id = ? AND b.revoked_at IS NULL)`,
		bootstrapBindingID, bootstrapChannel, subjectID, bootstrapMerchantID, roleID,
		bootstrapActorID, now,
		bootstrapChannel, subjectID, bootstrapMerchantID, roleID,
	); err != nil {
		return fmt.Errorf("bootstrap: insert role binding: %w", err)
	}
	return nil
}

func writeAudit(ctx context.Context, tx *sql.Tx, accountID int64, index, service string, now time.Time) error {
	payload, err := auditPayload(accountID, index, service, now)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO async_outbox
		(id, topic, event_type, version, tenant_id, aggregate_type, aggregate_id,
		 idempotency_key, trace_id, payload, status, attempts, next_retry_at, last_error,
		 occurred_at, created_at, updated_at)
		VALUES (?, ?, ?, 'v1', '', 'account', ?, '', ?, ?, 'pending', 0, NULL, '',
		        ?, ?, ?)`,
		bootstrapEventID, auditTopic, auditEventType, strconv.FormatInt(accountID, 10),
		auditTraceID, payload, now, now, now,
	); err != nil {
		return fmt.Errorf("bootstrap: insert audit event: %w", err)
	}
	return nil
}

// auditPayload 构造审计事件载荷。
//
// attrs 必须是字符串值：消费端按 audit.Event 解码，其 Attrs 是 map[string]string；
// 写入 bool / 数字会让事件在 identity.audit 永久解码失败并进死信。
func auditPayload(accountID int64, index, service string, now time.Time) ([]byte, error) {
	payload, err := json.Marshal(map[string]any{
		"event_id":      bootstrapEventID,
		"action":        "auth.account.created",
		"actor_id":      bootstrapActorID,
		"actor_type":    "system",
		"channel":       bootstrapChannel,
		"resource_type": "account",
		"resource_id":   strconv.FormatInt(accountID, 10),
		"outcome":       "success",
		"occurred_at":   now.Format("2006-01-02T15:04:05.000Z"),
		"trace_id":      auditTraceID,
		"service":       service,
		"attrs": map[string]string{
			"subject_index": index,
			// 键名不得含 "password=" 片段：AUD-08 的敏感字段过滤按 key=value 匹配。
			"initial_credential_reset": "true",
			"root_admin":               "true",
		},
	})
	if err != nil {
		return nil, fmt.Errorf("bootstrap: encode audit payload: %w", err)
	}
	return payload, nil
}
