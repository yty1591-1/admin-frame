// Package main 提供根账号离线恢复 CLI（§9.4）：重置临时口令、强制改密、清除 MFA、撤销会话。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/admin-frame/admin-frame/internal/identity/bootstrap"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/pkg/db"
)

// 由 -ldflags -X 注入（RELS-03）；本地默认 dev。
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

func main() {
	configPath := flag.String("config", "", "optional config file; reads db.driver / db.dsn")
	driver := flag.String("driver", "", "database driver: postgres|pgx|mysql (overrides config/env)")
	dsn := flag.String("dsn", "", "database DSN (overrides config/env; prefer ADMIN_FRAME_DB_DSN)")
	password := flag.String("password", "", "optional temporary password; empty generates one (prefer ROOT_ADMIN_RECOVER_PASSWORD)")
	operator := flag.String("operator", "", "optional operator / ticket id for audit attrs")
	confirm := flag.String("confirm", "", "must be YES to execute (guards against accidental runs)")
	timeout := flag.Duration("timeout", 2*time.Minute, "overall command timeout (0 = unlimited)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("root-admin-recover %s (commit %s, built %s, go %s)\n",
			version, commit, buildTime, runtime.Version())
		return
	}

	opts := options{
		ConfigPath: *configPath,
		Driver:     *driver,
		DSN:        *dsn,
		Password:   firstNonEmpty(*password, os.Getenv("ROOT_ADMIN_RECOVER_PASSWORD")),
		Operator:   *operator,
		Confirm:    *confirm,
	}
	if err := runWithSignal(opts, *timeout); err != nil {
		fmt.Fprintf(os.Stderr, "root-admin-recover: %v\n", err)
		os.Exit(1)
	}
}

// options 汇总 CLI 参数，便于 run 独立测试。
type options struct {
	ConfigPath string
	Driver     string
	DSN        string
	Password   string
	Operator   string
	Confirm    string
}

func runWithSignal(opts options, timeout time.Duration) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	return run(ctx, opts)
}

func run(ctx context.Context, opts options) error {
	if strings.TrimSpace(opts.Confirm) != "YES" {
		return fmt.Errorf("refusing to run without -confirm=YES (offline root recovery is irreversible without a new password)")
	}

	dbCfg, err := platformconfig.LoadDBConfig(opts.ConfigPath)
	if err != nil {
		return err
	}
	if opts.Driver != "" {
		dbCfg.Driver = opts.Driver
	}
	if opts.DSN != "" {
		dbCfg.DSN = opts.DSN
	}
	if dbCfg.Driver == "" {
		return fmt.Errorf("db driver is required: set ADMIN_FRAME_DB_DRIVER, -driver or db.driver")
	}
	if strings.EqualFold(dbCfg.Driver, "memory") {
		return fmt.Errorf("db driver %q is not a database/sql driver", dbCfg.Driver)
	}
	if dbCfg.DSN == "" {
		return fmt.Errorf("db dsn is required: set ADMIN_FRAME_DB_DSN, -dsn or db.dsn")
	}

	openDriver, err := normalizeOpenDriver(dbCfg.Driver)
	if err != nil {
		return err
	}
	if openDriver == "mysql" {
		normalized, normErr := db.ForceMySQLCollation(openDriver, dbCfg.DSN, db.MySQLDefaultCollation)
		if normErr != nil {
			return fmt.Errorf("normalize mysql dsn: %w", normErr)
		}
		dbCfg.DSN = normalized
	}

	sqlDB, err := db.Open(ctx, db.Config{
		Driver:       openDriver,
		DSN:          dbCfg.DSN,
		MaxOpenConns: 2,
		MaxIdleConns: 1,
		PingTimeout:  5 * time.Second,
	})
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()

	result, err := bootstrap.RecoverRoot(ctx, sqlDB.SQL(), bootstrap.RecoverOptions{
		Password: opts.Password,
		Service:  "root-admin-recover",
		Operator: opts.Operator,
	})
	opts.Password = ""
	if err != nil {
		return err
	}

	// 元信息走 stderr；临时口令单独一行走 stdout，便于 `> file` 且不与日志混排。
	fmt.Fprintf(os.Stderr, "root-admin-recover: account_id=%d mfa_cleared=%t sessions_revoked=%d reenabled=%t\n",
		result.AccountID, result.MFACleared, result.SessionsRevoked, result.Reenabled)
	fmt.Fprintf(os.Stderr, "root-admin-recover: temporary password printed once on stdout; change it on first login\n")
	if _, err := fmt.Fprintln(os.Stdout, result.TemporaryPassword); err != nil {
		return fmt.Errorf("root-admin-recover: write temporary password: %w", err)
	}
	return nil
}

func normalizeOpenDriver(driver string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(driver)) {
	case "postgres", "postgresql", "pgx":
		return "pgx", nil
	case "mysql", "mariadb":
		return "mysql", nil
	default:
		return "", fmt.Errorf("db driver %q is not supported by this binary (registered: postgres, mysql)", driver)
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
