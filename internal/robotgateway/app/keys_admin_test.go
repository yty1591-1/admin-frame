package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

// seqIDs 生成递增主键，避免多版本预置时撞 ID。
type seqIDs struct{ n int64 }

func (s *seqIDs) NextString() (string, error) {
	s.n++
	return strconv.FormatInt(s.n, 10), nil
}

func newKeySetAdminFixture(t *testing.T) (*KeySetAdminService, *memory.KeySetRepository) {
	t.Helper()
	devices := memory.NewDeviceRepository()
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "rk3588", time.Now())
	if err != nil {
		t.Fatalf("构建设备失败: %v", err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatalf("注册设备失败: %v", err)
	}
	keys := memory.NewKeySetRepository()
	service, err := NewKeySetAdminService(devices, keys, &seqIDs{})
	if err != nil {
		t.Fatalf("构造服务失败: %v", err)
	}
	return service, keys
}

const adminTestJWKS = `{"keys":[{"kid":"k1","kty":"EC","crv":"P-256","x":"x","y":"y"}]}`

// 首版密钥必须在预置时就被激活，否则设备永远收不到 auth.keys。
//
// 下发链路只取 active，而 provisioning 转 active 的唯一入口是设备回执，
// 设备要先收到密钥才能回执——首版若不激活就是死锁，真机首次接入会卡在
// tunnel_login_ack 之后被静默断开。
func TestStageActivatesFirstKeySet(t *testing.T) {
	service, keys := newKeySetAdminFixture(t)
	if _, err := service.Stage(context.Background(), "robot-1", "v1", adminTestJWKS); err != nil {
		t.Fatalf("预置失败: %v", err)
	}
	// Current 只返回 active：能取到即证明首版已激活。
	current, err := keys.Current("robot-1")
	if err != nil {
		t.Fatalf("首版应已激活，Current 报错: %v", err)
	}
	if current.Version != "v1" {
		t.Fatalf("当前版本应为 v1，实际 %s", current.Version)
	}
}

// 轮换版本不能自动转正：设备可能还没拿到新密钥，提前转正会让它验签失败。
func TestStageKeepsRotationVersionProvisioning(t *testing.T) {
	service, keys := newKeySetAdminFixture(t)
	ctx := context.Background()
	if _, err := service.Stage(ctx, "robot-1", "v1", adminTestJWKS); err != nil {
		t.Fatalf("首版预置失败: %v", err)
	}
	if _, err := service.Stage(ctx, "robot-1", "v2", adminTestJWKS); err != nil {
		t.Fatalf("轮换预置失败: %v", err)
	}
	current, err := keys.Current("robot-1")
	if err != nil {
		t.Fatalf("应仍能取到 v1: %v", err)
	}
	if current.Version != "v1" {
		t.Fatalf("轮换版本不应自动转正，当前为 %s", current.Version)
	}
	// 设备回执后才转正（管理面服务没有激活入口，这里直接走仓储模拟回执路径）。
	if err := keys.ActivateAfterProvision(ctx, "robot-1", "v2"); err != nil {
		t.Fatalf("显式激活失败: %v", err)
	}
	current, err = keys.Current("robot-1")
	if err != nil || current.Version != "v2" {
		t.Fatalf("激活后当前版本应为 v2，实际 %+v err=%v", current, err)
	}
}

// 全量吊销后重新预置属于「重建信任根」，应按首版处理并立即激活，
// 否则恢复路径同样会卡在设备收不到密钥。
func TestStageAfterRevokeActivatesAgain(t *testing.T) {
	service, keys := newKeySetAdminFixture(t)
	ctx := context.Background()
	if _, err := service.Stage(ctx, "robot-1", "v1", adminTestJWKS); err != nil {
		t.Fatalf("首版预置失败: %v", err)
	}
	if err := service.RevokeAll(ctx, "robot-1"); err != nil {
		t.Fatalf("吊销失败: %v", err)
	}
	if _, err := keys.Current("robot-1"); !errors.Is(err, memory.ErrKeySetNotFound) {
		t.Fatalf("吊销后不应有 active 版本，实际 err=%v", err)
	}
	if _, err := service.Stage(ctx, "robot-1", "v2", adminTestJWKS); err != nil {
		t.Fatalf("恢复预置失败: %v", err)
	}
	current, err := keys.Current("robot-1")
	if err != nil || current.Version != "v2" {
		t.Fatalf("恢复后应激活 v2，实际 %+v err=%v", current, err)
	}
}
