package app

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"time"
)

// newULID 生成 26 字符 Crockford Base32 的 ULID（48 位毫秒时间戳 + 80 位随机）。
//
// 为什么不用 pkg/id 的雪花 ID 做 file_id：雪花 ID 是十进制且连续，客户端可以
// 逐号试探他人文件；ULID 后 80 位来自 crypto/rand，不可枚举。前 48 位有序，
// 便于按时间做局部性较好的索引（docs/design/filestore/filestore.md §3.1 不变量 1）。
//
// 注入的 ID 生成器仍用于数据库主键与审计事件 ID——它们是内部标识、不对外
// 暴露，雪花 ID 的可读性更利于排障。
func newULID(now time.Time) (string, error) {
	var raw [16]byte
	millis := uint64(now.UTC().UnixMilli())
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], millis)
	// 前 6 字节是大端毫秒时间戳（ULID 规范：48 位）。
	copy(raw[0:6], ts[2:])
	if _, err := rand.Read(raw[6:]); err != nil {
		return "", fmt.Errorf("filestore: generate ULID: %w", err)
	}
	return encodeCrockford(raw), nil
}

// crockford 是 ULID 使用的 Base32 字母表（去掉了 I / L / O / U）。
const crockford = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

// encodeCrockford 把 16 字节（128 位）编码为 26 字符（130 位，左侧补 2 个 0）。
//
// 逐位取而非按字节拆分：128 不是 5 的倍数，任何「按字节移位」的写法都会在
// 第 7 字节附近错位，得到的字符串虽长度正确但时间戳前缀无意义。
func encodeCrockford(raw [16]byte) string {
	// bitAt 返回 130 位缓冲区（左补 2 个 0 位）中第 position 位的值。
	bitAt := func(position int) byte {
		index := position - 2
		if index < 0 {
			return 0
		}
		b := raw[index/8]
		// 高位在前：第 0 位是最高有效位。
		shift := uint(7 - index%8)
		return (b >> shift) & 1
	}

	out := make([]byte, 26)
	for group := 0; group < 26; group++ {
		var value byte
		for offset := 0; offset < 5; offset++ {
			value = value<<1 | bitAt(group*5+offset)
		}
		out[group] = crockford[value]
	}
	return string(out)
}
