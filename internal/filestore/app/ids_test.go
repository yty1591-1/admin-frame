package app

import (
	"testing"
	"time"
)

// TestNewULIDShape 校验 ULID 的形状：26 字符、Crockford 字母表、时间前缀可解。
func TestNewULIDShape(t *testing.T) {
	now := time.Date(2026, time.November, 29, 3, 4, 5, 0, time.UTC)
	id, err := newULID(now)
	if err != nil {
		t.Fatalf("newULID: %v", err)
	}
	if len(id) != 26 {
		t.Fatalf("length = %d, want 26 (%q)", len(id), id)
	}
	for _, r := range id {
		if !isCrockford(r) {
			t.Fatalf("character %q is not Crockford Base32 (%q)", r, id)
		}
	}
	// 前 10 字符编码时间戳：用同一毫秒生成的两个 ID 必须前缀相同。
	second, err := newULID(now)
	if err != nil {
		t.Fatalf("newULID: %v", err)
	}
	if id[:10] != second[:10] {
		t.Fatalf("same millisecond must share the time prefix: %q vs %q", id[:10], second[:10])
	}
	if id == second {
		t.Fatal("two ULIDs must differ in the random part")
	}
	// 时间戳越大，前缀字典序越大（ULID 可排序）。
	later, err := newULID(now.Add(time.Second))
	if err != nil {
		t.Fatalf("newULID: %v", err)
	}
	if later[:10] <= id[:10] {
		t.Fatalf("later ULID must sort after: %q vs %q", later[:10], id[:10])
	}
}

// TestNewULIDPrefixIsDeterministic 同一毫秒的时间前缀必须可解回毫秒。
func TestNewULIDPrefixIsDeterministic(t *testing.T) {
	now := time.Date(2027, time.January, 2, 0, 0, 0, 0, time.UTC)
	first, err := newULID(now)
	if err != nil {
		t.Fatalf("newULID: %v", err)
	}
	decoded := decodeTimePrefix(t, first)
	if !decoded.Equal(now) {
		t.Fatalf("decoded time = %s, want %s", decoded, now)
	}
}

// isCrockford 报告字符是否属于 Crockford Base32 字母表。
func isCrockford(r rune) bool {
	for _, candidate := range crockford {
		if r == candidate {
			return true
		}
	}
	return false
}

// decodeTimePrefix 解出 ULID 前 10 字符表示的毫秒时间戳。
func decodeTimePrefix(t *testing.T, id string) time.Time {
	t.Helper()
	if len(id) < 10 {
		t.Fatalf("short ULID %q", id)
	}
	var millis uint64
	for _, r := range id[:10] {
		index := -1
		for i, candidate := range crockford {
			if r == candidate {
				index = i
				break
			}
		}
		if index < 0 {
			t.Fatalf("invalid character %q in %q", r, id)
		}
		millis = millis<<5 | uint64(uint32(index)) //nolint:gosec // G115: index 仅来自 crockford 下标 0..31
	}
	// 前 10 字符共 50 位，其中高 2 位恒为 0：剩余 48 位即毫秒时间戳。
	millis &= 1<<48 - 1
	return time.UnixMilli(int64(millis)).UTC()
}
