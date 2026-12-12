package config

import (

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "iam"
	configOwner     = "team-iam"
)

// FieldSpecs returns IAM-owned configuration declarations for the config center.
//
// Defaults match ApplyDefaults / previous KeySpec values. iam.mode has no shared
// default because channel processes inject enforce/off separately.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		stringField("iam.mode", "", "IAM 运行模式；空值按 off 处理",
			enumValues("off", "shadow", "enforce"),
			noDefault("端别互斥；admin/biz 进程补齐 enforce，c/worker 保持 off")),
		durationField("iam.load_timeout", "300ms", "IAM 快照回源 DB 超时上限"),
		stringField("iam.cache.driver", "memory", "IAM 快照缓存驱动",
			enumValues("memory", "redis")),
		durationField("iam.cache.l1_ttl", "3s", "IAM 进程内快照 TTL"),
		durationField("iam.cache.l2_ttl", "5m", "IAM Redis 快照 TTL"),
		durationField("iam.cache.negative_ttl", "30s", "IAM 空快照 TTL"),
		stringField("iam.cache.key_prefix", "iam", "IAM 缓存域段"),
		intField("iam.cache.l1_max_entries", 10000, "IAM 进程内快照最大条目数", int64Ptr(1), nil),
		intField("iam.limits.max_roles_per_subject", 20, "单主体最大生效角色数", int64Ptr(1), nil),
		intField("iam.limits.max_permissions_per_role", 200, "单角色最大权限点数", int64Ptr(1), nil),
		intField("iam.limits.max_bindings_per_subject", 50, "单主体最大绑定数", int64Ptr(1), nil),
		intField("iam.limits.max_custom_roles_per_merchant", 50, "B 端自定义角色数上限", int64Ptr(1), nil),
		boolField("iam.security.allow_wildcard", false, "是否允许快照携带通配符"),
		boolField("iam.security.require_reason", false, "高风险变更是否强制填写原因"),
		boolField("iam.breakglass.enabled", false, "是否启用破玻璃授权"),
		boolField("iam.approval.enabled", false, "高风险直写是否强制转审批"),
		stringField("iam.constraints.mode", "shadow", "RBAC2 约束落库模式",
			enumValues("off", "shadow", "enforce")),
		boolField("iam.certification.enabled", true, "是否启用访问复核 API 与到期扫描"),
		boolField("iam.certification.auto_revoke", false, "复核到期后是否自动回收绑定"),
		intField("iam.certification.max_tasks_per_campaign", 0, "单活动任务上限；0 表示使用服务内置默认", int64Ptr(0), nil),
	}
}

type fieldOption func(*configspec.Field)

func enumValues(values ...string) fieldOption {
	return func(field *configspec.Field) { field.Enum = values }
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

func stringField(key, defaultValue, description string, opts ...fieldOption) configspec.Field {
	return applyOptions(configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeString,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner,
	}, opts)
}

func durationField(key, defaultValue, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeDuration,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner,
	}
}

func intField(key string, defaultValue int64, description string, minValue, maxValue *int64) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeInt,
		Default: configspec.IntDefault(defaultValue), Description: description, Owner: configOwner,
		MinInt: minValue, MaxInt: maxValue,
	}
}

func boolField(key string, defaultValue bool, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeBool,
		Default: configspec.BoolDefault(defaultValue), Description: description, Owner: configOwner,
	}
}

func int64Ptr(value int64) *int64 { return &value }
