package config

import "time"

// 文件中心默认值（docs/design/filestore/filestore.md §9.1）。
//
// 这些常量与 internal/configcenter/spec 的 filestore 键默认值必须逐项一致：
// 首装播种写入的就是这里经 ApplyDefaults 得到的值，两处漂移会导致
// 「配置中心显示的默认值」与「进程实际生效值」不同（CFG-02）。
const (
	// DefaultMaxFileBytes 单文件全局硬上限 1 GiB（决议 1）。
	DefaultMaxFileBytes int64 = 1 << 30
	// DefaultSinglePutMaxBytes 单次 POST Policy 上限 16 MiB；超过走分片。
	DefaultSinglePutMaxBytes int64 = 16 << 20
	// DefaultPartSizeBytes 分片大小 8 MiB（S3 协议下限 5 MiB）。
	DefaultPartSizeBytes int64 = 8 << 20
	// DefaultMultipartTTL 分片会话租约。
	DefaultMultipartTTL = 24 * time.Hour
	// DefaultTicketTTL 上传票据与 POST Policy 有效期。
	DefaultTicketTTL = 15 * time.Minute
	// DefaultDownloadTTL 下载地址有效期。
	DefaultDownloadTTL = 5 * time.Minute
	// DefaultTrashRetentionDays 回收站保留天数。
	DefaultTrashRetentionDays = 30
	// DefaultSweepBatchSize sweep 单批处理条数上限。
	DefaultSweepBatchSize = 200
	// DefaultSweepInterval sweep 执行间隔。
	DefaultSweepInterval = 10 * time.Minute
)

// DefaultAllowedCategories 是默认启用的文件类别白名单。
//
// 返回副本：调用方写入默认切片会污染其他进程实例的装配结果。
func DefaultAllowedCategories() []string {
	return []string{"avatar", "attachment", "contract", "receipt", "export"}
}

// ApplyDefaults 填充本域默认值。
//
// 只填充「零值即未配置」的字段。TrashRetentionDays 与 QuotaEnforced 用指针
// 表达三态：nil 表示未配置（取默认），显式 0 / false 是合法业务取值
// （0 天 = 删除即物理清除；false = 只统计不拒绝）——用值类型无法区分，
// 强行在零值时填默认会把这两种语义悄悄改掉。
func (c *Config) ApplyDefaults() {
	if c == nil {
		return
	}
	if c.MaxFileBytes <= 0 {
		c.MaxFileBytes = DefaultMaxFileBytes
	}
	// 指针三态：nil 才填默认，显式 0 表示禁用单次路径，必须保留。
	if c.SinglePutMaxBytes == nil {
		singlePut := DefaultSinglePutMaxBytes
		c.SinglePutMaxBytes = &singlePut
	}
	if c.PartSizeBytes <= 0 {
		c.PartSizeBytes = DefaultPartSizeBytes
	}
	if c.MultipartTTL <= 0 {
		c.MultipartTTL = DefaultMultipartTTL
	}
	if c.TicketTTL <= 0 {
		c.TicketTTL = DefaultTicketTTL
	}
	if c.DownloadTTL <= 0 {
		c.DownloadTTL = DefaultDownloadTTL
	}
	if c.TrashRetentionDays == nil {
		days := DefaultTrashRetentionDays
		c.TrashRetentionDays = &days
	}
	if c.QuotaEnforced == nil {
		enforced := true
		c.QuotaEnforced = &enforced
	}
	if c.Sweep.BatchSize <= 0 {
		c.Sweep.BatchSize = DefaultSweepBatchSize
	}
	if c.Sweep.Interval <= 0 {
		c.Sweep.Interval = DefaultSweepInterval
	}
	if len(c.AllowedCategories) == 0 {
		c.AllowedCategories = DefaultAllowedCategories()
	}
}

// TrashDays 返回生效的回收站保留天数。
func (c Config) TrashDays() int {
	if c.TrashRetentionDays == nil {
		return DefaultTrashRetentionDays
	}
	return *c.TrashRetentionDays
}

// QuotaIsEnforced 返回是否强制配额；未配置时按默认强制。
func (c Config) QuotaIsEnforced() bool {
	if c.QuotaEnforced == nil {
		return true
	}
	return *c.QuotaEnforced
}

// AllowsCategory 报告类别是否在白名单内（大小写敏感：类别是内部枚举，不做猜测）。
func (c Config) AllowsCategory(category string) bool {
	for _, allowed := range c.AllowedCategories {
		if allowed == category {
			return true
		}
	}
	return false
}
