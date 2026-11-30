package app

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
)

// sha256Hex 流式计算 SHA-256 并返回小写十六进制。
//
// 用 io.Copy 而不是 io.ReadAll：1 GiB 对象读进内存会直接 OOM，
// 而 Copy 内部用 32 KiB 缓冲，内存占用与对象大小无关。
func sha256Hex(reader io.Reader) (string, error) {
	hasher := sha256.New()
	if _, err := io.Copy(hasher, reader); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
