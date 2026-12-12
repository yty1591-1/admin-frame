// Package configspec 定义模块侧配置字段声明（与 configcenter 域解耦）。
package configspec

import "encoding/json"

// ValueType 标识配置消费者理解的序列化类型。
type ValueType string

// 支持的字段值类型。
const (
	ValueTypeString   ValueType = "string"
	ValueTypeInt      ValueType = "int"
	ValueTypeNumber   ValueType = "number"
	ValueTypeBool     ValueType = "bool"
	ValueTypeDuration ValueType = "duration"
	ValueTypeJSON     ValueType = "json"
	ValueTypeArray    ValueType = "array"
	ValueTypeMap      ValueType = "map"
	ValueTypeObject   ValueType = "object"
)

// SecretRule 描述敏感字段的生成、来源与缺项策略。
// 生成与匹配逻辑留在 configcenter 域；模块仅声明策略。
type SecretRule struct {
	MinLen         int
	MaxLen         int
	Encoding       string // base64url / hex / raw
	Algorithm      string // empty (random) / rsa-pem / ec-p256-pem / fcm-sa-json
	Prefix         string
	AutoGenerate   bool
	AllowedSources []string          // generate / plaintext / file；空则由算法推导
	EnvMissing     map[string]string // env 或环境组 -> generate|placeholder|require|skip
}

// ObjectField 是 object 类型的子字段声明（本期不嵌套 array/map/object）。
type ObjectField struct {
	Name       string
	ValueType  ValueType
	Required   bool
	Enum       []string
	MinInt     *int64
	MaxInt     *int64
	MinNumber  *float64
	MaxNumber  *float64
	Pattern    string
}

// Field 是模块侧配置声明，独立于 configcenter。
type Field struct {
	Namespace       string
	Key             string
	BindingPath     string // 与 Key 不同时的可选 YAML 路径
	ValueType       ValueType
	Default         json.RawMessage
	EnvDefaults     map[string]json.RawMessage
	NoDefaultReason string
	Description     string
	Owner           string
	Reloadable      bool
	Sensitive       bool
	Required        bool
	Enum            []string
	MinInt          *int64
	MaxInt          *int64
	MinNumber       *float64
	MaxNumber       *float64
	Pattern         string
	ElementType     ValueType
	MapValueType    ValueType
	MinItems        *int
	MaxItems        *int
	UniqueItems     bool
	MinKeys         *int
	MaxKeys         *int
	ObjectFields    []ObjectField
	SecretRule      *SecretRule
}
