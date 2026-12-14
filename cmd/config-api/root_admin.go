package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	configcenterruntime "github.com/admin-frame/admin-frame/cmd/internal/configcenterruntime"
	"github.com/admin-frame/admin-frame/internal/identity/bootstrap"
	identityconfig "github.com/admin-frame/admin-frame/internal/identity/config"
	"github.com/admin-frame/admin-frame/internal/identity/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/internal/platform"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/pkg/crypto"
)

const (
	envBootstrapAdminSubject  = "CONFIG_BOOTSTRAP_ADMIN_SUBJECT"
	envBootstrapAdminPassword = "CONFIG_BOOTSTRAP_ADMIN_PASSWORD" //nolint:gosec // G101: 环境变量名
	rootAdminBootstrapTimeout = 15 * time.Second
)

// ensureRootAdmin 在身份密钥就绪后按 §9.3 引导根账号。
//
// 已有根账号：忽略环境变量并提示可移除。
// 无根账号：读取 CONFIG_BOOTSTRAP_ADMIN_*；prod-like 缺变量失败关闭；
// 非 prod-like 缺变量时跳过并告警（控制台无法首登，待补齐变量后重启）。
func ensureRootAdmin(deps *platform.Deps, boot *configcenterruntime.ConsoleBootstrap) error {
	if deps == nil || deps.Config == nil {
		return fmt.Errorf("root admin bootstrap requires platform deps")
	}
	if deps.Database == nil {
		if platformconfig.IsProdLikeEnv(deps.Config.Env) {
			return fmt.Errorf("root admin bootstrap requires database when env=%s", deps.Config.Env)
		}
		if deps.Logger != nil {
			deps.Logger.Warn("root admin bootstrap skipped: no database")
		}
		return nil
	}
	if boot == nil || !boot.Ready {
		if platformconfig.IsProdLikeEnv(deps.Config.Env) {
			return fmt.Errorf("root admin bootstrap requires console secrets ready when env=%s", deps.Config.Env)
		}
		if deps.Logger != nil {
			deps.Logger.Warn("root admin bootstrap skipped: console bootstrap not ready")
		}
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), rootAdminBootstrapTimeout)
	defer cancel()
	sqlDB := deps.Database.SQL()

	exists, err := bootstrap.HasRootAccount(ctx, sqlDB)
	if err != nil {
		return fmt.Errorf("root admin check: %w", err)
	}
	if exists {
		updated, fillErr := bootstrap.EnsureRootDisplayName(ctx, sqlDB, "")
		if fillErr != nil {
			return fmt.Errorf("root admin display name: %w", fillErr)
		}
		if deps.Logger != nil {
			deps.Logger.Info("root admin already present; CONFIG_BOOTSTRAP_ADMIN_* ignored and may be removed",
				"display_name_filled", updated)
		}
		return nil
	}

	subject := strings.TrimSpace(os.Getenv(envBootstrapAdminSubject))
	password := os.Getenv(envBootstrapAdminPassword)
	if subject == "" || strings.TrimSpace(password) == "" {
		if platformconfig.IsProdLikeEnv(deps.Config.Env) {
			return fmt.Errorf("root admin missing: set %s and %s when no root account exists",
				envBootstrapAdminSubject, envBootstrapAdminPassword)
		}
		if deps.Logger != nil {
			deps.Logger.Warn("root admin missing and bootstrap env unset; console login unavailable until restart with vars",
				"subject_env", envBootstrapAdminSubject,
				"password_env", envBootstrapAdminPassword)
		}
		return nil
	}

	protector, err := buildRootAdminProtector(deps.Config.Env, boot)
	if err != nil {
		return err
	}

	result, err := bootstrap.EnsureAdmin(ctx, sqlDB, protector, bootstrap.Options{
		Subject:  subject,
		Password: password,
		Service:  deps.Config.Service,
	})
	// 尽快丢掉环境变量副本引用（字符串底层数据仍可能驻留，但避免继续持有）。
	defer func() { password = "" }()
	if err != nil {
		return fmt.Errorf("root admin bootstrap: %w", err)
	}
	if deps.Logger != nil {
		deps.Logger.Info("root admin ready",
			"account_id", result.AccountID,
			"created", result.Created,
			"must_change_password", true,
		)
		if result.Created {
			deps.Logger.Info("remove CONFIG_BOOTSTRAP_ADMIN_PASSWORD from deploy secrets after first password change")
		}
	}
	return nil
}

func buildRootAdminProtector(env string, boot *configcenterruntime.ConsoleBootstrap) (persistence.SubjectProtector, error) {
	identityCfg := identityconfig.IdentityConfig{}
	identityCfg.ApplyDefaults()
	identityCfg.Enabled = true
	applyConsoleIdentitySecrets(env, &identityCfg, boot)

	active, keys, err := identityCfg.DecodeHashKeys()
	if err != nil {
		return nil, fmt.Errorf("root admin hash keys: %w", err)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("root admin requires identity.hash_key from console bootstrap")
	}
	hasher, err := crypto.NewHasher(active, keys)
	if err != nil {
		return nil, fmt.Errorf("root admin hasher: %w", err)
	}
	subjectKeys, err := identityCfg.Subject.DecodeKeys()
	if err != nil {
		return nil, fmt.Errorf("root admin subject keys: %w", err)
	}
	if len(subjectKeys) == 0 {
		return nil, fmt.Errorf("root admin requires identity.subject.key from console bootstrap")
	}
	ring, err := crypto.NewKeyRing(subjectKeys, identityCfg.Subject.ActiveKeyID, nil)
	if err != nil {
		return nil, fmt.Errorf("root admin subject ring: %w", err)
	}
	return persistence.NewSubjectProtector(hasher, ring), nil
}
