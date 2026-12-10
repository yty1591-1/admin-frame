package config

import (
	"strconv"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

const (
	configNamespace = "tenant"
	configOwner     = "team-tenant"
)

// FieldSpecs returns tenant-owned configuration declarations for the config center.
//
// Zero values mean "unset" and keep historical configs bootable; defaults match the
// previous configcenter KeySpec declarations.
func FieldSpecs() []configspec.Field {
	return []configspec.Field{
		intField("tenant.retention.hold_days", 0, "终止后数据保留天数；0 表示使用内置默认", int64Ptr(0), nil),
		intField("tenant.retention.export_days", 0, "终止后导出窗口天数；0 表示使用内置默认", int64Ptr(0), nil),
		intField("tenant.retention.purge_batch_size", 0, "硬删除分批行数；0 表示使用内置默认", int64Ptr(0), nil),
		boolField("tenant.retention.dry_run", false, "租户数据处置演练模式"),
	}
}

func intField(key string, defaultValue int64, description string, minValue, maxValue *int64) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeInt,
		Default: strconv.FormatInt(defaultValue, 10), Description: description, Owner: configOwner,
		MinInt: minValue, MaxInt: maxValue,
	}
}

func boolField(key string, defaultValue bool, description string) configspec.Field {
	return configspec.Field{
		Namespace: configNamespace, Key: key, ValueType: configspec.ValueTypeBool,
		Default: strconv.FormatBool(defaultValue), Description: description, Owner: configOwner,
	}
}

func int64Ptr(value int64) *int64 { return &value }
