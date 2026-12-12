package domain

import (
	"crypto/sha256"
	"encoding/hex"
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

// HashValue 对原始字符串字节做 SHA-256（小写十六进制）。
// 待 Task 3 删除：新代码应使用 HashValueJSON。
func HashValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// HashValueJSON 对 canonical JSON 计算 value_hash；非法 JSON 返回空字符串（不 panic）。
func HashValueJSON(raw json.RawMessage) string {
	h, err := configjson.Hash(raw)
	if err != nil {
		return ""
	}
	return h
}
