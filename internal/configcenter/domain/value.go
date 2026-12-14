package domain

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/admin-frame/admin-frame/pkg/configjson"
)

// jsonValid 是 encoding/json.Valid 的薄封装，便于统一错误文案。
func jsonValid(raw []byte) error {
	if !json.Valid(raw) {
		return fmt.Errorf("invalid JSON")
	}
	return nil
}

// HashValueJSON 对 canonical JSON 计算 value_hash；非法 JSON 返回空字符串（不 panic）。
func HashValueJSON(raw json.RawMessage) string {
	h, err := configjson.Hash(raw)
	if err != nil {
		return ""
	}
	return h
}

// HashValueJSONErr 对 canonical JSON 计算 value_hash，非法 JSON 返回错误。
func HashValueJSONErr(raw json.RawMessage) (string, error) {
	return configjson.Hash(raw)
}

// LegacyDisplayText 将 ValueJSON 还原为迁移前 string API / 快照文本形式。
// string/duration 去 JSON 引号；其余类型返回 compact JSON 文本。
func LegacyDisplayText(vt ValueType, raw json.RawMessage) (string, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		return "", nil
	}
	switch vt {
	case ValueTypeString, ValueTypeDuration:
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", fmt.Errorf("configcenter: value_json is not a JSON string: %w", err)
		}
		return s, nil
	default:
		return string(raw), nil
	}
}
