package configcenterruntime

import "encoding/json"

// jsonStringValues 把展示文本映射转为 schema_version=2 快照用的原生 JSON 字符串取值。
func jsonStringValues(values map[string]string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			panic(err)
		}
		out[key] = encoded
	}
	return out
}
