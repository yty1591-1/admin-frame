package config

import "time"

// Config 是文件中心域配置（ADR-0020 / docs/design/filestore/filestore.md §9.1）。
//
// 字段与 internal/configcenter/spec 中 filestore 命名空间的 13 个键一一对应，
// yaml 路径必须逐段同名——配置中心快照按 yaml 路径覆盖，命名不一致会让
// 「键已播种但运行期不生效」（CFG-02）。
//
// 三个字段用指针表达三态（nil = 未配置取默认）：`single_put_max_bytes=0`
// 表示禁用单次路径、`trash_retention_days=0` 表示删除即物理清除、
// `quota_enforced=false` 表示只统计不拒绝，都是合法业务取值。用值类型无法
// 与「没配」区分，强行在零值时填默认会把这三条语义悄悄改掉。
type Config struct {
	// Enabled 是否启用文件中心；未启用时整个域的路由不注册（404）。
	//
	// 启动期读取：它决定路由表是否存在，热更会出现「进程间路由不一致」。
	Enabled bool `yaml:"enabled"`

	// Bucket 命名桶名；空表示用 default 桶，须存在于 storage.buckets。
	//
	// 启动期读取：改动意味着重新装配 StorageSet，不能在中途切换。
	Bucket string `yaml:"bucket"`

	// MaxFileBytes 单文件全局硬上限（字节），默认 1 GiB。
	//
	// 是「业务上限」，与 storage.max_object_bytes（驱动层硬限）分属两层：
	// 前者超限返回 40000，后者超限是驱动报错。前者必须不大于后者。
	MaxFileBytes int64 `yaml:"max_file_bytes"`

	// SinglePutMaxBytes 单次 POST Policy 上传上限（字节），nil 默认 16 MiB。
	//
	// 显式 0 表示禁用单次路径，全部走分片；此时所选驱动必须实现分片直传能力，
	// 否则装配期失败（不允许「配了却传不了」的静默降级）。
	SinglePutMaxBytes *int64 `yaml:"single_put_max_bytes"`

	// PartSizeBytes 分片大小（字节），默认 8 MiB；S3 协议硬下限 5 MiB。
	PartSizeBytes int64 `yaml:"part_size_bytes"`

	// MultipartTTL 分片会话租约；超时由 sweep 执行 AbortMultipart。
	MultipartTTL time.Duration `yaml:"multipart_ttl"`

	// TicketTTL 上传票据与 POST Policy 的有效期。
	//
	// 同时是 POST Policy 的 ExpiresAt 与 ticket.expires_at：两者必须一致，
	// 否则会出现「票据还有效但表单已过期」或反之的假失败。
	TicketTTL time.Duration `yaml:"ticket_ttl"`

	// DownloadTTL 下载地址（PresignGet）有效期；不签发长期 URL。
	DownloadTTL time.Duration `yaml:"download_ttl"`

	// TrashRetentionDays 回收站保留天数；nil 默认 30，显式 0 表示删除即物理清除。
	TrashRetentionDays *int `yaml:"trash_retention_days"`

	// QuotaEnforced 是否强制配额；nil 默认 true，false 时只统计用量不拒绝上传。
	QuotaEnforced *bool `yaml:"quota_enforced"`

	// Sweep 过期票据与回收站扫描参数。
	Sweep SweepConfig `yaml:"sweep"`

	// AllowedCategories 启用的文件类别白名单；不在列表内的类别上传即拒绝。
	//
	// 启动期读取：缩减白名单后历史对象仍需可下载，属于需要同时调整读取逻辑
	// 的结构性变更，不是纯粹调阈值。
	AllowedCategories []string `yaml:"allowed_categories"`
}

// SweepConfig 是 sweep 任务的批大小与节奏。
//
// sweep 只在 worker 注册（与审计保留、导出同宿主）：多副本 API 同时扫描会
// 重复删除对象并重复释放配额。
type SweepConfig struct {
	// BatchSize 单批处理条数上限；分批避免长事务与对象存储 QPS 打满。
	BatchSize int `yaml:"batch_size"`
	// Interval 两次扫描之间的间隔。
	Interval time.Duration `yaml:"interval"`
}
