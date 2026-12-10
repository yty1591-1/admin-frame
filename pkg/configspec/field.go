package configspec

// ValueType identifies the serialized type understood by configuration consumers.
type ValueType string

const (
	ValueTypeString   ValueType = "string"
	ValueTypeInt      ValueType = "int"
	ValueTypeNumber   ValueType = "number"
	ValueTypeBool     ValueType = "bool"
	ValueTypeDuration ValueType = "duration"
	ValueTypeJSON     ValueType = "json"
)

// Field is a module-owned configuration declaration, independent of configcenter.
type Field struct {
	Namespace       string
	Key             string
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
}
