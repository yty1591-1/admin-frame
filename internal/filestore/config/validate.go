package config

import (
	"errors"
	"fmt"
	"strings"
	"time"

	storagepkg "github.com/admin-frame/admin-frame/pkg/storage"
)

// 校验区间的边界值（docs/design/filestore/filestore.md §9.1）。
//
// 区间是业务与协议共同决定的，不是随手取值：
//   - 票据 / 下载 TTL 上限 1h：再长就等于「长期可用 URL」，与「不返回永久 URL」
//     的安全目标冲突（SEC-05）；
//   - 分片 TTL 上限 7d：与服务端 `storage.multipart_ttl` 及桶侧
//     abort_incomplete_multipart_days 的常见下限对齐，再长会积累无用分片；
//   - 回收站 365d 上限：超过一年「删了还能恢复」对合规删除（D-05）不可接受。
const (
	TicketTTLFloor     = time.Minute
	TicketTTLCeil      = time.Hour
	DownloadTTLFloor   = time.Minute
	DownloadTTLCeil    = time.Hour
	MultipartTTLFloor  = time.Hour
	MultipartTTLCeil   = 7 * 24 * time.Hour
	SweepIntervalFloor = time.Minute
	SweepIntervalCeil  = 24 * time.Hour
	SweepBatchMin      = 1
	SweepBatchMax      = 1000
	TrashDaysMin       = 0
	TrashDaysMax       = 365
	// MaxCategoryLength 类别枚举的长度上限；类别是内部标识，不是自由文本。
	MaxCategoryLength = 32
)

// Validate 校验本域配置的跨字段关系（docs/design/filestore/filestore.md §9.1）。
//
// env 与 storageMaxObjectBytes 由装配层显式传入：域包不反向依赖 platform，
// 也不读环境变量（CFG-03 / LAYER-02）。
//
// 只在「显式设定值」上做区间校验：零值语义由 ApplyDefaults 决定（TicketTTL
// 等），而三态字段（SinglePutMaxBytes / TrashRetentionDays / QuotaEnforced）
// 的显式 0 / false 是合法业务取值，必须参与校验而不是被当成「未配置」。
func (c Config) Validate(env string, storageMaxObjectBytes int64) error {
	var errs []error

	// 全局上限与单次路径。
	if c.MaxFileBytes <= 0 {
		errs = append(errs, errors.New("filestore.max_file_bytes must be positive"))
	}
	singlePut := c.SinglePutMaxBytesValue()
	if singlePut < 0 {
		errs = append(errs, errors.New("filestore.single_put_max_bytes must not be negative"))
	}
	if singlePut > c.MaxFileBytes {
		errs = append(errs, fmt.Errorf(
			"filestore.single_put_max_bytes (%d) must not exceed filestore.max_file_bytes (%d)",
			singlePut, c.MaxFileBytes))
	}

	// 驱动层硬限是最后一道约束：业务上限大于它只会得到驱动报错。
	if storageMaxObjectBytes > 0 && c.MaxFileBytes > storageMaxObjectBytes {
		errs = append(errs, fmt.Errorf(
			"filestore.max_file_bytes (%d) must not exceed storage.max_object_bytes (%d)",
			c.MaxFileBytes, storageMaxObjectBytes))
	}

	// 分片：协议硬下限 + 片数上限（S3 单次上传最多 10000 片）。
	if c.PartSizeBytes < storagepkg.MinMultipartPartBytes {
		errs = append(errs, fmt.Errorf(
			"filestore.part_size_bytes (%d) must be at least %d bytes (S3 protocol)",
			c.PartSizeBytes, storagepkg.MinMultipartPartBytes))
	}
	if c.PartSizeBytes > 0 && c.MaxFileBytes > 0 {
		if parts := (c.MaxFileBytes + c.PartSizeBytes - 1) / c.PartSizeBytes; parts > int64(storagepkg.MaxMultipartParts) {
			errs = append(errs, fmt.Errorf(
				"filestore.max_file_bytes / filestore.part_size_bytes = %d parts exceeds the S3 limit of %d",
				parts, storagepkg.MaxMultipartParts))
		}
	}

	// TTL：只校验非零值，零值由 ApplyDefaults 填默认。
	if v := c.TicketTTL; v != 0 && (v < TicketTTLFloor || v > TicketTTLCeil) {
		errs = append(errs, fmt.Errorf(
			"filestore.ticket_ttl must be in [%s, %s]", TicketTTLFloor, TicketTTLCeil))
	}
	if v := c.DownloadTTL; v != 0 && (v < DownloadTTLFloor || v > DownloadTTLCeil) {
		errs = append(errs, fmt.Errorf(
			"filestore.download_ttl must be in [%s, %s]", DownloadTTLFloor, DownloadTTLCeil))
	}
	if v := c.MultipartTTL; v != 0 && (v < MultipartTTLFloor || v > MultipartTTLCeil) {
		errs = append(errs, fmt.Errorf(
			"filestore.multipart_ttl must be in [%s, %s]", MultipartTTLFloor, MultipartTTLCeil))
	}

	// 回收站。
	if c.TrashRetentionDays != nil {
		if days := *c.TrashRetentionDays; days < TrashDaysMin || days > TrashDaysMax {
			errs = append(errs, fmt.Errorf(
				"filestore.trash_retention_days must be in [%d, %d]", TrashDaysMin, TrashDaysMax))
		}
	}

	// sweep。
	if v := c.Sweep.BatchSize; v != 0 && (v < SweepBatchMin || v > SweepBatchMax) {
		errs = append(errs, fmt.Errorf(
			"filestore.sweep.batch_size must be in [%d, %d]", SweepBatchMin, SweepBatchMax))
	}
	if v := c.Sweep.Interval; v != 0 && (v < SweepIntervalFloor || v > SweepIntervalCeil) {
		errs = append(errs, fmt.Errorf(
			"filestore.sweep.interval must be in [%s, %s]", SweepIntervalFloor, SweepIntervalCeil))
	}

	// 类别白名单。
	errs = append(errs, c.validateCategories()...)

	// 生产不许关闭配额强制：false 会退化成「只统计」，滥用与成本失控无从拦截。
	// 灰度与排障的落点是 staging（同样会经过 prod-like 校验，但不在此处拦截）。
	if isProdEnv(env) && !c.QuotaIsEnforced() {
		errs = append(errs, errors.New(
			"filestore.quota_enforced must stay true when env=prod; use staging for dry-run"))
	}

	return errors.Join(errs...)
}

// validateCategories 校验类别白名单的结构合法性。
//
// 这里只校验「结构」：类别是否为领域已知枚举由装配层用 domain 常量集合复核，
// 本包不 import domain（避免 config ↔ domain 双向依赖）。
func (c Config) validateCategories() []error {
	var errs []error
	if len(c.AllowedCategories) == 0 {
		errs = append(errs, errors.New("filestore.allowed_categories must not be empty"))
		return errs
	}
	seen := make(map[string]struct{}, len(c.AllowedCategories))
	for _, raw := range c.AllowedCategories {
		category := strings.TrimSpace(raw)
		if category == "" {
			errs = append(errs, errors.New("filestore.allowed_categories must not contain an empty entry"))
			continue
		}
		if category != raw {
			errs = append(errs, fmt.Errorf(
				"filestore.allowed_categories entry %q has leading or trailing spaces", raw))
		}
		if len(category) > MaxCategoryLength {
			errs = append(errs, fmt.Errorf(
				"filestore.allowed_categories entry %q is longer than %d characters", category, MaxCategoryLength))
		}
		if !isCategoryToken(category) {
			errs = append(errs, fmt.Errorf(
				"filestore.allowed_categories entry %q must match ^[a-z][a-z0-9_]*$", category))
		}
		if _, duplicated := seen[category]; duplicated {
			errs = append(errs, fmt.Errorf(
				"filestore.allowed_categories has duplicate entry %q", category))
			continue
		}
		seen[category] = struct{}{}
	}
	return errs
}

// ValidateBucket 校验所选桶在存储装配中存在。
//
// 单独一个方法而非塞进 Validate：桶映射在 internal/platform/storage 里装配，
// 域包拿不到 StorageSet；由 runtime 在真正装配存储前调用，fail-fast 位置
// 与「确认要启用文件域」一致（对齐 robotgateway.ValidateTunnel 的做法）。
func (c Config) ValidateBucket(available func(name string) bool) error {
	if !c.Enabled {
		return nil
	}
	name := strings.TrimSpace(c.Bucket)
	if name == "" {
		name = "default"
	}
	if available == nil {
		return errors.New("filestore: bucket availability check is required when filestore.enabled=true")
	}
	if !available(name) {
		return fmt.Errorf(
			"filestore.bucket %q is not configured in storage.buckets (or default) while filestore.enabled=true", name)
	}
	return nil
}

// EffectiveBucket 返回生效的桶名；空值表示 default 桶。
func (c Config) EffectiveBucket() string {
	if name := strings.TrimSpace(c.Bucket); name != "" {
		return name
	}
	return "default"
}

// SinglePutMaxBytesValue 返回生效的单次上传上限；nil 时取默认。
func (c Config) SinglePutMaxBytesValue() int64 {
	if c.SinglePutMaxBytes == nil {
		return DefaultSinglePutMaxBytes
	}
	return *c.SinglePutMaxBytes
}

// isCategoryToken 报告类别是否为小写标识符（^[a-z][a-z0-9_]*$）。
func isCategoryToken(value string) bool {
	if value == "" {
		return false
	}
	for i, r := range value {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		case r == '_' && i > 0:
		default:
			return false
		}
	}
	return true
}

func isProdEnv(env string) bool {
	return strings.EqualFold(strings.TrimSpace(env), "prod")
}
