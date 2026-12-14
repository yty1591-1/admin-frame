package configspec

import (
	"encoding/json"
	"strconv"
)

// StringDefault 将 Go 字符串编码为 JSON 字符串字面量。
func StringDefault(value string) json.RawMessage {
	b, err := json.Marshal(value)
	if err != nil {
		return json.RawMessage(`""`)
	}
	return b
}

// StringDefaultOrNil 空串表示「无代码默认值」，返回 nil；非空则编码为 JSON 字符串。
func StringDefaultOrNil(value string) json.RawMessage {
	if value == "" {
		return nil
	}
	return StringDefault(value)
}

// TextDefault 按 ValueType 将历史展示文本转为原生 JSON（供 envDefaults 兼容层使用）。
func TextDefault(valueType ValueType, text string) json.RawMessage {
	switch valueType {
	case ValueTypeString, ValueTypeDuration:
		return StringDefault(text)
	default:
		return json.RawMessage(text)
	}
}

// IntDefault 将整数编码为 JSON 数字字面量。
func IntDefault(value int64) json.RawMessage {
	return json.RawMessage(strconv.FormatInt(value, 10))
}

// NumberDefault 将有限小数编码为 JSON 数字字面量（不使用科学计数法）。
func NumberDefault(value float64) json.RawMessage {
	return json.RawMessage(strconv.FormatFloat(value, 'f', -1, 64))
}

// BoolDefault 将布尔值编码为 JSON true/false。
func BoolDefault(value bool) json.RawMessage {
	if value {
		return json.RawMessage(`true`)
	}
	return json.RawMessage(`false`)
}

// DurationDefault 将时长文本编码为 JSON 字符串（如 "10s"）。
func DurationDefault(value string) json.RawMessage {
	return StringDefault(value)
}

// RawDefault 将已是合法 JSON 文本的内容包装为 RawMessage（array/map/object/number）。
func RawDefault(literal string) json.RawMessage {
	return json.RawMessage(literal)
}

// StringEnvDefaults 把展示文本环境默认值批量转为 JSON 字符串字面量。
func StringEnvDefaults(defaults map[string]string) map[string]json.RawMessage {
	if len(defaults) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(defaults))
	for key, value := range defaults {
		out[key] = StringDefault(value)
	}
	return out
}

// BoolEnvDefaults 把布尔环境默认值批量转为 JSON true/false。
func BoolEnvDefaults(defaults map[string]bool) map[string]json.RawMessage {
	if len(defaults) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(defaults))
	for key, value := range defaults {
		out[key] = BoolDefault(value)
	}
	return out
}
