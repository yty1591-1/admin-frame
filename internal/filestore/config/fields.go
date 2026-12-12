package config

import (
	"encoding/json"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "filestore"
	configOwner     = "team-platform"
)

// FieldSpecs returns filestore-owned configuration declarations for the config center.
//
// Defaults match ApplyDefaults / previous KeySpec values. Runtime knobs are
// Reloadable; enabled / bucket / allowed_categories stay startup-only.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		boolField("filestore.enabled", false, "是否启用文件中心；未启用时不注册 files 路由（404）", false),
		stringField("filestore.bucket", "", "命名桶名；空表示用 default，须存在于 storage.buckets", false,
			noDefault("激活时为空表示用 default 桶，无需每环境填具体桶名")),

		intField("filestore.max_file_bytes", 1<<30, "单文件全局硬上限（字节），默认 1 GiB；须不大于 storage.max_object_bytes", true, int64Ptr(1), nil),
		intField("filestore.single_put_max_bytes", 16<<20, "单次 POST Policy 上传上限（字节），默认 16 MiB；0 表示禁用单次路径，全部走分片", true, int64Ptr(0), nil),
		intField("filestore.part_size_bytes", 8<<20, "分片大小（字节），默认 8 MiB；不得小于 5 MiB（S3 协议硬约束）", true, int64Ptr(5<<20), nil),
		durationField("filestore.multipart_ttl", "24h", "分片会话租约；超时后 AbortMultipart", true),

		durationField("filestore.ticket_ttl", "15m", "上传票据与 POST Policy 有效期", true),
		durationField("filestore.download_ttl", "5m", "下载地址（PresignGet）有效期", true),

		intField("filestore.trash_retention_days", 30, "回收站保留天数；0 表示删除即物理清除，不留回收站", true, int64Ptr(0), nil),
		boolField("filestore.quota_enforced", true, "是否强制配额；false 时只统计用量不拒绝上传，仅供灰度与排障", true),

		intField("filestore.sweep.batch_size", 200, "sweep 单批处理条数上限", true, int64Ptr(1), nil),
		durationField("filestore.sweep.interval", "10m", "sweep 执行间隔", true),

		// Startup-only: array 热更视图尚未支持；缩表白名单须与存量对象读路径协调。
		arrayField("filestore.allowed_categories",
			`["avatar","attachment","contract","receipt","export"]`,
			configspec.ValueTypeString, true,
			"启用的文件类别白名单；不在列表内的类别上传即拒绝", false),
	}
}

type fieldOption func(*configspec.Field)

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

func durationField(key, defaultValue, description string, reloadable bool) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeDuration,
		Default: configspec.StringDefaultOrNil(defaultValue), Description: description, Owner: configOwner, Reloadable: reloadable,
	}
}

func intField(key string, defaultValue int64, description string, reloadable bool, minValue, maxValue *int64) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeInt,
		Default: configspec.IntDefault(defaultValue), Description: description, Owner: configOwner,
		Reloadable: reloadable, MinInt: minValue, MaxInt: maxValue,
	}
}

func boolField(key string, defaultValue bool, description string, reloadable bool) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeBool,
		Default: configspec.BoolDefault(defaultValue), Description: description, Owner: configOwner,
		Reloadable: reloadable,
	}
}

func arrayField(key, defaultValue string, elementType configspec.ValueType, uniqueItems bool, description string, reloadable bool) configspec.Field {
	var def json.RawMessage
	if defaultValue != "" {
		def = json.RawMessage(defaultValue)
	}
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeArray,
		ElementType: elementType, UniqueItems: uniqueItems,
		Default: def, Description: description, Owner: configOwner, Reloadable: reloadable,
	}
}

func int64Ptr(value int64) *int64 { return &value }
