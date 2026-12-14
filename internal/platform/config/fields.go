package config

import (
	"encoding/json"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "platform"
	configOwner     = "team-platform"
)

// FieldSpecs returns platform-owned configuration declarations for the config center.
//
// Defaults and env overlays match ApplyDefaults / historical ResolveDefault results.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		stringField("server.addr", ":8080", "HTTP 监听地址", false, bindingPath("addr")),
		durationField("server.shutdown_timeout", "15s", "优雅关停超时", false, bindingPath("shutdown_timeout")),

		durationField("http.read_header_timeout", "5s", "读取请求头上限，防御 slowloris", false),
		durationField("http.read_timeout", "15s", "读取请求含 body 的上限", false),
		durationField("http.write_timeout", "30s", "写响应上限", false),
		durationField("http.idle_timeout", "60s", "keep-alive 空闲连接上限", false),
		intField("http.max_header_bytes", 1<<20, "请求头总字节上限", false, int64Ptr(1024), nil),
		durationField("http.timeout", "30s", "单请求 context deadline", false),
		intField("http.body_limit_bytes", 32<<20, "请求体字节上限", false, int64Ptr(1024), nil),

		stringField("log.level", "info", "日志级别", true,
			enumValues("debug", "info", "warn", "error"),
			envDefaults(map[string]string{"non-prod": "debug", "prod-like": "info"})),
		stringField("log.format", "json", "日志输出格式", false, enumValues("json", "text")),

		stringField("auth.mode", "", "鉴权模式；空值按环境回退", false,
			enumValues("demo", "jwt"),
			envDefaults(map[string]string{"non-prod": "demo", "prod-like": "jwt"})),
		stringField("auth.expected_channel", "", "期望端别；空值跟随 channel", false,
			enumValues("admin", "biz", "c", "worker", "internal"),
			noDefault("跟随部署 channel，禁止共享快照写死端别")),
		stringField("auth.jwt.alg", "", "JWT 签名算法", false,
			enumValues("HS256", "RS256"),
			envDefaults(map[string]string{"non-prod": "HS256", "prod-like": "HS256"})),
		// Required 与 EnvDefaults 互斥；推荐值暂由中心 overlay 提供，待 Required 语义扩展后再迁入声明。
		requiredField("auth.jwt.issuer", configspec.ValueTypeString, "JWT 期望 issuer"),
		requiredArrayField("auth.jwt.audience", configspec.ValueTypeString, true, "JWT 期望 audience 列表"),
		sensitiveField("auth.jwt.private_key", "JWT 签名私钥（M2 密钥子域；首次按 secret_rule 生成）",
			configspec.LocalRandomRule(32, 64, "base64url")),

		stringField("db.driver", "memory", "数据源驱动", false,
			enumValues("memory", "mysql"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "mysql"})),
		intField("db.max_open_conns", 0, "连接池上限；0 沿用 pkg/db 默认值", false, int64Ptr(0), nil),
		intField("db.max_idle_conns", 0, "空闲连接数；0 沿用 pkg/db 默认值", false, int64Ptr(0), nil),
		durationField("db.conn_max_lifetime", "0s", "连接最长存活时间；0 沿用默认值", false),
		// 安装向导下线后：非生产由启动自举播种 compose 服务名；prod-like 无默认，须运维填写。
		stringField("redis.addr", "", "Redis 地址；空表示不启用", false,
			envDefaults(map[string]string{"non-prod": "redis:6379"})),
		stringField("redis.username", "", "Redis 用户名；空表示匿名", false,
			noDefault("可空表示匿名；由运维按 Redis ACL 填写")),
		sensitiveField("redis.password", "Redis 口令（密钥子域；可空表示无密；安装向导可覆盖）",
			configspec.ExternalPlaintextRule(1)),
		intField("redis.db", 0, "Redis 逻辑库编号", false, int64Ptr(0), nil),

		stringField("storage.driver", "memory", "对象存储驱动", false,
			enumValues("memory", "local", "s3", "minio", "oss", "cos", "obs"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "s3"})),
		stringField("storage.key_prefix", "", "对象键前缀", false,
			noDefault("可选前缀，无统一推荐")),
		intField("storage.max_object_bytes", 0, "单对象字节上限；0 表示不限制", false, int64Ptr(0), nil),
		durationField("storage.presign_put_ttl", "0s", "预签名上传有效期", false),
		durationField("storage.presign_get_ttl", "0s", "预签名下载有效期", false),
		stringField("storage.s3.bucket", "", "对象存储桶名；storage.driver=s3/minio 时必填", false,
			noDefault("条件必填（driver=s3/minio），由 MissingStorageRefs 判定")),
		stringField("storage.s3.region", "", "对象存储区域；storage.driver=s3/minio 时必填", false,
			noDefault("条件必填（driver=s3/minio），由 MissingStorageRefs 判定")),
		stringField("storage.s3.endpoint", "", "对象存储端点；空表示使用云厂商默认端点", false,
			noDefault("可空表示云厂商默认端点")),
		boolField("storage.s3.force_path_style", "false", "对象存储是否强制 path-style 访问", false),
		sensitiveField("storage.s3.access_key", "对象存储 AccessKey（密钥子域；由运维提供真值）",
			configspec.ExternalPlaintextRule(1)),
		sensitiveField("storage.s3.secret_key", "对象存储 SecretKey（密钥子域；由运维提供真值）",
			configspec.ExternalPlaintextRule(1)),

		durationField("worker.poll_interval", "5s", "后台 worker 轮询间隔", false),
		sensitiveField("platform.demo.hmac_key", "演示用 HMAC 密钥（M2 自动生成）",
			configspec.LocalRandomRule(32, 64, "base64url")),
		stringField("tracing.exporter", "none", "追踪导出器", false,
			enumValues("none", "otlp", "stdout", "noop")),
		numberField("tracing.sample_ratio", 1, "追踪采样率（0～1）", false,
			float64Ptr(0), float64Ptr(1)),
		stringField("tracing.endpoint", "", "OTLP/HTTP 端点；exporter=otlp 时必填", false,
			noDefault("条件必填（exporter=otlp），无统一推荐")),
		boolField("tracing.insecure", "false", "OTLP 明文传输", false),
		stringField("id.node_id_source", "env", "雪花节点号来源", false,
			enumValues("config", "env", "statefulset")),

		boolField("idempotency.enabled", "false", "是否启用写请求幂等", false,
			envDefaults(map[string]string{"non-prod": "false", "prod-like": "true"})),
		stringField("idempotency.driver", "memory", "幂等存储驱动", false,
			enumValues("memory", "redis"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "redis"})),
		stringField("idempotency.header", "Idempotency-Key", "幂等键请求头", false),
		durationField("idempotency.ttl", "24h", "幂等记录存活时间", true),
		boolField("idempotency.required", "false", "缺少幂等键是否拒绝写请求", false,
			envDefaults(map[string]string{"non-prod": "false", "prod-like": "true"})),
		intField("idempotency.max_body_bytes", 1<<20, "参与幂等指纹的请求体上限", false, int64Ptr(0), nil),
		boolField("idempotency.degrade_on_error", "false", "幂等存储故障时是否放行", false),

		boolField("rate_limit.enabled", "false", "是否启用入口限流", false,
			envDefaults(map[string]string{"non-prod": "false"})),
		stringField("rate_limit.driver", "memory", "限流存储驱动", false,
			enumValues("memory", "redis"),
			envDefaults(map[string]string{"non-prod": "memory", "prod-like": "redis"})),
		stringField("rate_limit.key", "channel", "限流分键策略", false,
			enumValues("channel", "channel_user", "channel_tenant_user", "client")),
		stringField("rate_limit.failure_mode", "fail_open", "Redis 故障策略", false,
			enumValues("fail_open", "fail_closed")),
		numberField("rate_limit.rps", 0, "每秒补充令牌数", true,
			float64Ptr(0), nil),
		intField("rate_limit.burst", 0, "令牌桶容量", true, int64Ptr(0), nil),
		durationField("rate_limit.idle_ttl", "10m", "空闲限流桶回收频率", true),
		boolField("rate_limit.degrade_on_failure", "false", "连续故障后是否进入宽松降级", true),

		boolField("async.enabled", "false", "是否启用异步运行时", false,
			envDefaults(map[string]string{"non-prod": "false", "prod-like": "true"})),
		stringField("async.driver", "db", "异步驱动", false,
			enumValues("db", "nats"),
			envDefaults(map[string]string{"non-prod": "db", "prod-like": "db"})),
		boolField("async.outbox.publish_in_api", "false", "API 进程内是否运行 Outbox Relay", false),
		durationField("async.outbox.poll_interval", "1s", "Outbox 无事件休眠间隔", true),
		intField("async.outbox.batch_size", 100, "Outbox 单轮认领上限", true, int64Ptr(1), int64Ptr(500)),
		durationField("async.outbox.lease", "30s", "Outbox processing 租约", true),
		intField("async.outbox.max_attempts", 10, "Outbox 最大投递次数", true, int64Ptr(1), int64Ptr(20)),
		intField("async.outbox.concurrency", 2, "Outbox Relay 并发 worker 数", false, int64Ptr(1), int64Ptr(16)),
		intField("async.consumer.concurrency", 4, "消费并发度", false, int64Ptr(1), int64Ptr(32)),
		durationField("async.consumer.visibility_timeout", "60s", "消费幂等记录接管窗口", true),
		stringField("async.consumer.retry_backoff", "exponential", "消费重试退避策略", true,
			enumValues("exponential", "fixed")),
		sensitiveField("async.broker.url", "NATS 服务地址（可含凭据；async.driver=nats 时必填；密钥子域）",
			configspec.ExternalPlaintextRule(1)),
		stringField("async.broker.stream", "async", "JetStream 流名称", false),
		stringField("async.broker.subject_prefix", "async", "JetStream 主题前缀", false),
		durationField("async.broker.ack_wait", "30s", "单条消息确认超时", false),
		intField("async.broker.max_deliver", 10, "最大投递次数；超过进入 DLQ", false, int64Ptr(1), int64Ptr(100)),
	}
}

// ValueAliases returns logical-key to YAML-path aliases for historical top-level fields.
func ValueAliases() map[string]string {
	aliases := make(map[string]string)
	for _, field := range FieldSpecs() {
		if field.BindingPath != "" {
			aliases[field.Key] = field.BindingPath
		}
	}
	return aliases
}

type fieldOption func(*configspec.Field)

func bindingPath(path string) fieldOption {
	return func(field *configspec.Field) { field.BindingPath = path }
}

func enumValues(values ...string) fieldOption {
	return func(field *configspec.Field) { field.Enum = values }
}

func envDefaults(defaults map[string]string) fieldOption {
	return func(field *configspec.Field) {
		out := make(map[string]json.RawMessage, len(defaults))
		for key, value := range defaults {
			out[key] = configspec.TextDefault(field.ValueType, value)
		}
		field.EnvDefaults = out
	}
}

func noDefault(reason string) fieldOption {
	return func(field *configspec.Field) {
		field.Default = nil
		field.NoDefaultReason = reason
	}
}

func applyOptions(field configspec.Field, opts []fieldOption) configspec.Field {
	for _, opt := range opts {
		opt(&field)
	}
	return field
}


func stringField(key, defaultValue, description string, reloadable bool, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner, Reloadable: reloadable,
	}, opts)
}

func intField(key string, defaultValue int64, description string, reloadable bool,
	minValue, maxValue *int64, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeInt,
		Default: configspec.IntDefault(defaultValue), Description: description, Owner: configOwner,
		Reloadable: reloadable, MinInt: minValue, MaxInt: maxValue,
	}, opts)
}

func numberField(key string, defaultValue float64, description string, reloadable bool,
	minValue, maxValue *float64, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeNumber,
		Default: configspec.NumberDefault(defaultValue), Description: description, Owner: configOwner,
		Reloadable: reloadable, MinNumber: minValue, MaxNumber: maxValue,
	}, opts)
}

func durationField(key, defaultValue, description string, reloadable bool, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeDuration,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner, Reloadable: reloadable,
	}, opts)
}

func boolField(key, defaultValue, description string, reloadable bool, opts ...fieldOption) configspec.Field {
	var def json.RawMessage
	if defaultValue != "" {
		def = json.RawMessage(defaultValue)
	}
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeBool,
		Default: def, Description: description, Owner: configOwner, Reloadable: reloadable,
	}, opts)
}

func sensitiveField(key, description string, rule *configspec.SecretRule) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Description: description, Owner: configOwner, Sensitive: true, SecretRule: rule,
	}
}

func requiredField(key string, valueType configspec.ValueType, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: valueType,
		Description: description, Owner: configOwner, Required: true,
	}
}

// requiredArrayField 声明必填 array 键；无 Default，由中心 overlay / 运维写入。
func requiredArrayField(key string, elementType configspec.ValueType, uniqueItems bool, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeArray,
		ElementType: elementType, UniqueItems: uniqueItems,
		Description: description, Owner: configOwner, Required: true,
	}
}

func int64Ptr(value int64) *int64 { return &value }

func float64Ptr(value float64) *float64 { return &value }
