// Package configspec defines module-owned configuration field declarations.
package configspec

// ValueType identifies the serialized type understood by configuration consumers.
type ValueType string

// Supported field value types.
const (
	ValueTypeString   ValueType = "string"
	ValueTypeInt      ValueType = "int"
	ValueTypeNumber   ValueType = "number"
	ValueTypeBool     ValueType = "bool"
	ValueTypeDuration ValueType = "duration"
	ValueTypeJSON     ValueType = "json"
)

// SecretRule describes generation, source, and missing-value policy for sensitive fields.
// Generation and matching stay in the configcenter domain; modules only declare policy.
type SecretRule struct {
	MinLen         int
	MaxLen         int
	Encoding       string // base64url / hex / raw
	Algorithm      string // empty (random) / rsa-pem / ec-p256-pem / fcm-sa-json
	Prefix         string
	AutoGenerate   bool
	AllowedSources []string          // generate / plaintext / file; empty derives from algorithm
	EnvMissing     map[string]string // env or group -> generate|placeholder|require|skip
}

// Field is a module-owned configuration declaration, independent of configcenter.
type Field struct {
	Namespace       string
	Key             string
	BindingPath     string // optional YAML path when it differs from Key
	ValueType       ValueType
	Default         string
	EnvDefaults     map[string]string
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
	SecretRule      *SecretRule
}
