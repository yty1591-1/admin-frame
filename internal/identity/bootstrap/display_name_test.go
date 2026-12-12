package bootstrap

import (
	"testing"
)

func TestDefaultRootDisplayNameStable(t *testing.T) {
	// 默认名写入审计 actor_name；变更属于破坏性约定，须同步验收与冒烟。
	if defaultRootDisplayName != "根管理员" {
		t.Fatalf("defaultRootDisplayName = %q", defaultRootDisplayName)
	}
}
