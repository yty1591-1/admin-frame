package config_test

import (
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
)

// TestApplyDefaultsSeedsDocumentedBaseline 守护 docs/design/filestore/filestore.md §9.1 的默认值基线。
//
// 这些值是「首装播种写入配置中心」的取值，改动必须同步文档与 spec 声明；
// 任一项漂移都会让运维看到的默认值与实际生效值不一致（CFG-02）。
func TestApplyDefaultsSeedsDocumentedBaseline(t *testing.T) {
	var cfg config.Config
	cfg.ApplyDefaults()

	if cfg.Enabled {
		t.Fatal("filestore.enabled must default to false: enabling requires a real bucket")
	}
	if cfg.MaxFileBytes != 1<<30 {
		t.Fatalf("max_file_bytes = %d, want 1073741824", cfg.MaxFileBytes)
	}
	if cfg.SinglePutMaxBytesValue() != 16<<20 {
		t.Fatalf("single_put_max_bytes = %d, want 16777216", cfg.SinglePutMaxBytesValue())
	}
	if cfg.PartSizeBytes != 8<<20 {
		t.Fatalf("part_size_bytes = %d, want 8388608", cfg.PartSizeBytes)
	}
	if cfg.MultipartTTL != 24*time.Hour || cfg.TicketTTL != 15*time.Minute || cfg.DownloadTTL != 5*time.Minute {
		t.Fatalf("ttl defaults = %s / %s / %s", cfg.MultipartTTL, cfg.TicketTTL, cfg.DownloadTTL)
	}
	if cfg.TrashDays() != 30 {
		t.Fatalf("trash_retention_days = %d, want 30", cfg.TrashDays())
	}
	if !cfg.QuotaIsEnforced() {
		t.Fatal("quota_enforced must default to true")
	}
	if cfg.Sweep.BatchSize != 200 || cfg.Sweep.Interval != 10*time.Minute {
		t.Fatalf("sweep defaults = %+v", cfg.Sweep)
	}
	if got := strings.Join(cfg.AllowedCategories, ","); got != "avatar,attachment,contract,receipt,export" {
		t.Fatalf("allowed_categories = %q", got)
	}
}

// TestApplyDefaultsKeepsExplicitZero 守护三态字段：显式 0 / false 不能被默认值覆盖。
//
// single_put_max_bytes=0（禁用单次路径）、trash_retention_days=0（删除即清除）、
// quota_enforced=false（只统计不拒绝）都是合法业务取值，不是「未配置」。
func TestApplyDefaultsKeepsExplicitZero(t *testing.T) {
	zeroBytes := int64(0)
	zeroDays := 0
	disabled := false
	cfg := config.Config{
		SinglePutMaxBytes:  &zeroBytes,
		TrashRetentionDays: &zeroDays,
		QuotaEnforced:      &disabled,
	}
	cfg.ApplyDefaults()

	if cfg.SinglePutMaxBytesValue() != 0 {
		t.Fatalf("single_put_max_bytes = %d, want 0 (explicit)", cfg.SinglePutMaxBytesValue())
	}
	if cfg.TrashDays() != 0 {
		t.Fatalf("trash_retention_days = %d, want 0 (explicit)", cfg.TrashDays())
	}
	if cfg.QuotaIsEnforced() {
		t.Fatal("quota_enforced must stay false when set explicitly")
	}
}

// TestApplyDefaultsCopiesCategorySlice 守护默认切片不被共享写坏。
func TestApplyDefaultsCopiesCategorySlice(t *testing.T) {
	first := config.Config{}
	first.ApplyDefaults()
	first.AllowedCategories[0] = "tampered"

	second := config.Config{}
	second.ApplyDefaults()
	if second.AllowedCategories[0] != "avatar" {
		t.Fatalf("default category slice is shared: %q", second.AllowedCategories[0])
	}
}

// TestValidateAcceptsDefaultBaseline 默认值必须能通过自身校验（fail-fast 前置条件）。
func TestValidateAcceptsDefaultBaseline(t *testing.T) {
	var cfg config.Config
	cfg.ApplyDefaults()
	if err := cfg.Validate("local", 0); err != nil {
		t.Fatalf("baseline must validate: %v", err)
	}
}

// TestValidateRejectsInvalidSizeRelations 守护 §9.1 的大小与分片关系。
func TestValidateRejectsInvalidSizeRelations(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.Config)
		want   string
	}{
		{
			name: "single put exceeds global cap",
			mutate: func(c *config.Config) {
				small := int64(1 << 20)
				c.SinglePutMaxBytes = &small
				c.MaxFileBytes = 1 << 19
			},
			want: "single_put_max_bytes",
		},
		{
			name:   "global cap exceeds storage driver cap",
			mutate: func(c *config.Config) { c.MaxFileBytes = 2 << 30 },
			want:   "storage.max_object_bytes",
		},
		{
			name:   "part size below S3 protocol minimum",
			mutate: func(c *config.Config) { c.PartSizeBytes = 1 << 20 },
			want:   "part_size_bytes",
		},
		{
			name: "part count exceeds S3 limit",
			mutate: func(c *config.Config) {
				c.MaxFileBytes = 1 << 40
				c.PartSizeBytes = 5 << 20
				wide := int64(1 << 40)
				c.SinglePutMaxBytes = &wide
			},
			want: "exceeds the S3 limit",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg config.Config
			cfg.ApplyDefaults()
			tc.mutate(&cfg)
			err := cfg.Validate("local", 1<<30)
			assertErrContains(t, err, tc.want)
		})
	}
}

// TestValidateRejectsOutOfRangeTTL 守护 TTL 区间：超长 TTL 等于长期可用 URL（SEC-05）。
func TestValidateRejectsOutOfRangeTTL(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*config.Config)
		want   string
	}{
		{"ticket ttl too long", func(c *config.Config) { c.TicketTTL = 2 * time.Hour }, "ticket_ttl"},
		{"ticket ttl too short", func(c *config.Config) { c.TicketTTL = time.Second }, "ticket_ttl"},
		{"download ttl too long", func(c *config.Config) { c.DownloadTTL = 2 * time.Hour }, "download_ttl"},
		{"multipart ttl too short", func(c *config.Config) { c.MultipartTTL = time.Minute }, "multipart_ttl"},
		{"multipart ttl too long", func(c *config.Config) { c.MultipartTTL = 8 * 24 * time.Hour }, "multipart_ttl"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg config.Config
			cfg.ApplyDefaults()
			tc.mutate(&cfg)
			assertErrContains(t, cfg.Validate("local", 0), tc.want)
		})
	}
}

// TestValidateRejectsInvalidTrashAndSweep 守护回收站天数与 sweep 参数区间。
func TestValidateRejectsInvalidTrashAndSweep(t *testing.T) {
	tooLong := 366
	cfg := config.Config{}
	cfg.ApplyDefaults()
	cfg.TrashRetentionDays = &tooLong
	assertErrContains(t, cfg.Validate("local", 0), "trash_retention_days")

	negative := -1
	cfg = config.Config{}
	cfg.ApplyDefaults()
	cfg.TrashRetentionDays = &negative
	assertErrContains(t, cfg.Validate("local", 0), "trash_retention_days")

	cfg = config.Config{}
	cfg.ApplyDefaults()
	cfg.Sweep.BatchSize = 0
	cfg.Sweep.Interval = 0
	if err := cfg.Validate("local", 0); err != nil {
		t.Fatalf("zero sweep values fall back to defaults: %v", err)
	}

	cfg.Sweep.BatchSize = 5000
	assertErrContains(t, cfg.Validate("local", 0), "sweep.batch_size")
	cfg.Sweep.BatchSize = 200
	cfg.Sweep.Interval = 10 * time.Second
	assertErrContains(t, cfg.Validate("local", 0), "sweep.interval")
}

// TestValidateRejectsMalformedCategories 守护类别白名单结构约束。
func TestValidateRejectsMalformedCategories(t *testing.T) {
	cases := []struct {
		name       string
		categories []string
		want       string
	}{
		{"empty list", nil, "must not be empty"},
		{"empty entry", []string{"avatar", ""}, "empty entry"},
		{"uppercase", []string{"Avatar"}, "must match"},
		{"leading space", []string{" avatar"}, "leading or trailing spaces"},
		{"duplicate", []string{"avatar", "avatar"}, "duplicate entry"},
		{"too long", []string{strings.Repeat("a", 33)}, "longer than"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cfg config.Config
			cfg.ApplyDefaults()
			cfg.AllowedCategories = tc.categories
			assertErrContains(t, cfg.Validate("local", 0), tc.want)
		})
	}
}

// TestValidateForbidsQuotaBypassInProd 生产不许把强制配额关成只统计。
func TestValidateForbidsQuotaBypassInProd(t *testing.T) {
	disabled := false
	var cfg config.Config
	cfg.ApplyDefaults()
	cfg.QuotaEnforced = &disabled

	if err := cfg.Validate("staging", 0); err != nil {
		t.Fatalf("staging must allow dry-run quota: %v", err)
	}
	assertErrContains(t, cfg.Validate("prod", 0), "quota_enforced")
}

// TestValidateBucketFailsFast 启用时桶必须存在（fail-closed，ADR-0018）。
func TestValidateBucketFailsFast(t *testing.T) {
	var cfg config.Config
	cfg.ApplyDefaults()

	// 未启用时即使桶不存在也不报错：域未启用不是配置错误。
	if err := cfg.ValidateBucket(func(string) bool { return false }); err != nil {
		t.Fatalf("disabled filestore must not require a bucket: %v", err)
	}

	cfg.Enabled = true
	assertErrContains(t, cfg.ValidateBucket(func(string) bool { return false }), "storage.buckets")
	assertErrContains(t, cfg.ValidateBucket(nil), "bucket availability check is required")

	if err := cfg.ValidateBucket(func(name string) bool { return name == "default" }); err != nil {
		t.Fatalf("empty bucket must resolve to default: %v", err)
	}

	cfg.Bucket = "attachments"
	if err := cfg.ValidateBucket(func(name string) bool { return name == "attachments" }); err != nil {
		t.Fatalf("named bucket must validate: %v", err)
	}
	if got := cfg.EffectiveBucket(); got != "attachments" {
		t.Fatalf("EffectiveBucket = %q, want attachments", got)
	}
}

// TestAllowsCategory 白名单判定必须是精确匹配，不做大小写折叠。
func TestAllowsCategory(t *testing.T) {
	var cfg config.Config
	cfg.ApplyDefaults()

	if !cfg.AllowsCategory("avatar") {
		t.Fatal("avatar must be allowed by default")
	}
	if cfg.AllowsCategory("Avatar") || cfg.AllowsCategory("video") {
		t.Fatal("category matching must be exact")
	}
}

// assertErrContains 断言错误包含指定片段（错误文本用于运维定位，不脱敏字段名）。
func assertErrContains(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not contain %q", err.Error(), want)
	}
}
