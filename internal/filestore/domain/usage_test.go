package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TestNewUsageRejectsNegative 用量不允许为负。
func TestNewUsageRejectsNegative(t *testing.T) {
	now := fixedTime()
	if _, err := domain.NewUsage("  ", 0, 0, now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("empty tenant must be rejected, got %v", err)
	}
	if _, err := domain.NewUsage("t_01HQ", -1, 0, now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("negative bytes must be rejected, got %v", err)
	}
	if _, err := domain.NewUsage("t_01HQ", 0, -1, now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("negative file count must be rejected, got %v", err)
	}
	usage, err := domain.NewUsage(" t_01HQ ", 10, 2, now)
	if err != nil {
		t.Fatalf("NewUsage: %v", err)
	}
	if usage.TenantID != "t_01HQ" || usage.UsedBytes != 10 || usage.FileCount != 2 {
		t.Fatalf("usage = %+v", usage)
	}
	if !usage.UpdatedAt.Equal(now) {
		t.Fatalf("updated at must be UTC now")
	}
}

// TestUsageValidate 自洽性校验。
func TestUsageValidate(t *testing.T) {
	now := fixedTime()
	usage, err := domain.NewUsage("t_01HQ", 10, 1, now)
	if err != nil {
		t.Fatalf("NewUsage: %v", err)
	}
	if err := usage.Validate(); err != nil {
		t.Fatalf("valid usage: %v", err)
	}
	broken := usage
	broken.TenantID = ""
	if err := broken.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("empty tenant: %v", err)
	}
	broken = usage
	broken.UsedBytes = -1
	if err := broken.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("negative bytes: %v", err)
	}
	broken = usage
	broken.FileCount = -1
	if err := broken.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("negative count: %v", err)
	}
	broken = usage
	broken.UpdatedAt = time.Time{}
	if err := broken.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("missing timestamp: %v", err)
	}
}

// TestQuotaCheckAllowsWithinLimit 未超限必须放行。
func TestQuotaCheckAllowsWithinLimit(t *testing.T) {
	const limit = 100 << 20
	if err := domain.QuotaCheck(0, limit, 1<<20); err != nil {
		t.Fatalf("first upload must pass: %v", err)
	}
	if err := domain.QuotaCheck(limit-1<<20, limit, 1<<20); err != nil {
		t.Fatalf("exactly filling the quota must pass: %v", err)
	}
	// 不限量配额永不超限。
	if err := domain.QuotaCheck(1<<40, domain.QuotaUnlimited, 1<<30); err != nil {
		t.Fatalf("unlimited quota must pass: %v", err)
	}
}

// TestQuotaCheckRejectsOverLimit 超限必须返回 ErrQuotaExceeded。
func TestQuotaCheckRejectsOverLimit(t *testing.T) {
	const limit = 100 << 20
	if err := domain.QuotaCheck(limit, limit, 1); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("over limit must be rejected, got %v", err)
	}
	// limit <= 0 视为「无余量」而非无缝量上限（fail closed）。
	if err := domain.QuotaCheck(0, 0, 1); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("unconfigured quota must fail closed, got %v", err)
	}
	if err := domain.QuotaCheck(0, -2, 1); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("negative quota must fail closed, got %v", err)
	}
	// 声明大小非正。
	if err := domain.QuotaCheck(0, limit, 0); !errors.Is(err, domain.ErrSizeRejected) {
		t.Fatalf("zero declared size must be rejected, got %v", err)
	}
}

// TestQuotaCheckDetectsOverflow 溢出不能被当作「有余量」。
func TestQuotaCheckDetectsOverflow(t *testing.T) {
	used := int64(1<<63 - 1)
	if err := domain.QuotaCheck(used, int64(1<<63-1), 1); !errors.Is(err, domain.ErrQuotaExceeded) {
		t.Fatalf("overflow must be rejected, got %v", err)
	}
}

// TestUsageDelta 差额可正可负，不做截断。
func TestUsageDelta(t *testing.T) {
	if got := domain.UsageDelta(1000, 1200); got != 200 {
		t.Fatalf("delta = %d, want 200", got)
	}
	if got := domain.UsageDelta(1200, 1000); got != -200 {
		t.Fatalf("delta = %d, want -200", got)
	}
	if got := domain.UsageDelta(1000, 1000); got != 0 {
		t.Fatalf("delta = %d, want 0", got)
	}
}

// TestApplyDeltaClampsAtZero 内存实现不能让用量变负。
func TestApplyDeltaClampsAtZero(t *testing.T) {
	now := fixedTime()
	usage, err := domain.NewUsage("t_01HQ", 100, 1, now)
	if err != nil {
		t.Fatalf("NewUsage: %v", err)
	}
	later := now.Add(time.Minute)
	usage.ApplyDelta(50, later)
	if usage.UsedBytes != 150 {
		t.Fatalf("used = %d", usage.UsedBytes)
	}
	if !usage.UpdatedAt.Equal(later) {
		t.Fatalf("updated at = %s", usage.UpdatedAt)
	}
	usage.ApplyDelta(-1000, later)
	if usage.UsedBytes != 0 {
		t.Fatalf("used must clamp at zero, got %d", usage.UsedBytes)
	}
	// nil 接收者安全。
	var nilUsage *domain.Usage
	nilUsage.ApplyDelta(10, later)
	nilUsage.Release(10, later)
}

// TestRelease 释放必须同时减字节与计数，且不为负。
func TestRelease(t *testing.T) {
	now := fixedTime()
	usage, err := domain.NewUsage("t_01HQ", 4096, 3, now)
	if err != nil {
		t.Fatalf("NewUsage: %v", err)
	}
	usage.Release(1024, now)
	if usage.UsedBytes != 3072 || usage.FileCount != 2 {
		t.Fatalf("usage = %+v", usage)
	}
	// 非正大小是空操作（避免误传 0 造成计数漂移）。
	usage.Release(0, now)
	usage.Release(-5, now)
	if usage.UsedBytes != 3072 || usage.FileCount != 2 {
		t.Fatalf("no-op release must not change usage: %+v", usage)
	}
	// 计数不会被减成负数。
	usage.Release(1<<30, now)
	if usage.UsedBytes != 0 || usage.FileCount != 1 {
		t.Fatalf("usage = %+v", usage)
	}
	usage.Release(1<<30, now)
	if usage.FileCount != 0 {
		t.Fatalf("file count = %d", usage.FileCount)
	}
	usage.Release(1<<30, now)
	if usage.FileCount != 0 {
		t.Fatalf("file count must clamp at zero, got %d", usage.FileCount)
	}
}

// TestProjectedBytes 预占总量用于报表。
func TestProjectedBytes(t *testing.T) {
	now := fixedTime()
	usage, err := domain.NewUsage("t_01HQ", 100, 1, now)
	if err != nil {
		t.Fatalf("NewUsage: %v", err)
	}
	if got := usage.ProjectedBytes(50); got != 150 {
		t.Fatalf("projected = %d", got)
	}
}
