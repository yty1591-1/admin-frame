package domain

import (
	"fmt"
	"strings"
)

// Mode 是上传传输路径（docs/design/filestore/filestore.md §4.5）。
//
// 路径由声明大小决定：≤ single_put_max_bytes 走单次 POST Policy，
// 更大的走分片。两条路径的 complete 逻辑不同（分片需先 ListParts 校验
// 再 CompleteMultipart），所以必须显式记录在票据上，不能事后按大小推断——
// 配置热更会让「按当前阈值推断」与「签票据时的阈值」不一致。
type Mode string

// 传输路径取值。
const (
	// ModeSingle 单次 POST Policy 表单上传。
	ModeSingle Mode = "single"
	// ModeMultipart 分片直传。
	ModeMultipart Mode = "multipart"
)

// Modes 返回全部传输路径。
func Modes() []Mode { return []Mode{ModeSingle, ModeMultipart} }

// Valid 报告传输路径是否为已知枚举。
func (m Mode) Valid() bool {
	return m == ModeSingle || m == ModeMultipart
}

// ParseMode 解析传输路径字符串（仓储读取用）。
func ParseMode(value string) (Mode, error) {
	mode := Mode(strings.TrimSpace(value))
	if !mode.Valid() {
		return "", fmt.Errorf("%w: unknown upload mode %q", ErrInvalidArgument, value)
	}
	return mode, nil
}

// String 返回传输路径字面量。
func (m Mode) String() string { return string(m) }
