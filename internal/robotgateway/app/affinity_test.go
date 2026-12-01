package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

// countingRepo 统计写入次数，并可按需注入失败。
type countingRepo struct {
	inner   domain.TunnelSessionRepository
	upserts int
	err     error
}

func (r *countingRepo) Upsert(ctx context.Context, record domain.TunnelSessionRecord) error {
	r.upserts++
	if r.err != nil {
		return r.err
	}
	return r.inner.Upsert(ctx, record)
}

func (r *countingRepo) Delete(ctx context.Context, robotID string, generation int64) (bool, error) {
	return r.inner.Delete(ctx, robotID, generation)
}

func (r *countingRepo) Lookup(ctx context.Context, robotID string, now time.Time) (domain.TunnelSessionRecord, error) {
	return r.inner.Lookup(ctx, robotID, now)
}

func (r *countingRepo) SweepExpired(ctx context.Context, before time.Time, limit int) (int, error) {
	return r.inner.SweepExpired(ctx, before, limit)
}

func newTestAffinity(t *testing.T, repo domain.TunnelSessionRepository) *SessionAffinity {
	t.Helper()
	affinity, err := NewSessionAffinity(repo, "robot-tunnel-1", "10.0.0.7")
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	return affinity
}

func TestSessionAffinityRegisterWritesRecord(t *testing.T) {
	repo := memory.NewTunnelSessionRepository()
	affinity := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }

	generation, err := affinity.Register(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	if generation == 0 {
		t.Fatal("令牌不应为 0")
	}
	record, err := repo.Lookup(context.Background(), "robot-1", now)
	if err != nil {
		t.Fatalf("注册表应有记录: %v", err)
	}
	if record.PodName != "robot-tunnel-1" || record.PodIP != "10.0.0.7" || record.Generation != generation {
		t.Fatalf("记录字段错误: %+v", record)
	}
	if want := now.Add(DefaultAffinityTTL); !record.ExpiresAt.Equal(want) {
		t.Fatalf("TTL 应为 %v，实际过期于 %v", DefaultAffinityTTL, record.ExpiresAt)
	}
}

// 写失败仍要返回令牌：调用方据此继续登录并在断开时尝试删除（ADR-0023 决策 6）。
func TestSessionAffinityRegisterReturnsTokenOnFailure(t *testing.T) {
	boom := errors.New("db down")
	affinity := newTestAffinity(t, &countingRepo{inner: memory.NewTunnelSessionRepository(), err: boom})

	generation, err := affinity.Register(context.Background(), "robot-1")
	if !errors.Is(err, boom) {
		t.Fatalf("应上抛写入错误，实际 %v", err)
	}
	if generation == 0 {
		t.Fatal("写失败也必须返回可用令牌")
	}
}

func TestSessionAffinityRenewIsThrottled(t *testing.T) {
	repo := &countingRepo{inner: memory.NewTunnelSessionRepository()}
	affinity := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }

	if _, err := affinity.Register(context.Background(), "robot-1"); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	// 注册本身写了一次。
	if repo.upserts != 1 {
		t.Fatalf("注册应有 1 次写入，实际 %d", repo.upserts)
	}

	// 连发 3 次心跳，都落在 30s 节流窗口内。
	for i := 0; i < 3; i++ {
		now = now.Add(5 * time.Second)
		if err := affinity.Renew(context.Background(), "robot-1"); err != nil {
			t.Fatalf("续期失败: %v", err)
		}
	}
	if repo.upserts != 1 {
		t.Fatalf("节流窗口内不应写库，实际写入 %d 次", repo.upserts)
	}

	// 越过窗口后续期，过期时刻前移。
	now = now.Add(DefaultAffinityRenewEvery)
	if err := affinity.Renew(context.Background(), "robot-1"); err != nil {
		t.Fatalf("续期失败: %v", err)
	}
	if repo.upserts != 2 {
		t.Fatalf("越过窗口应写库一次，实际 %d", repo.upserts)
	}
	record, err := repo.Lookup(context.Background(), "robot-1", now)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if !record.ExpiresAt.Equal(now.Add(DefaultAffinityTTL)) {
		t.Fatalf("续期后过期时刻应前移: %v", record.ExpiresAt)
	}
}

// 没登记过的设备不因心跳而凭空产生记录。
func TestSessionAffinityRenewWithoutRegistrationIsNoop(t *testing.T) {
	repo := &countingRepo{inner: memory.NewTunnelSessionRepository()}
	affinity := newTestAffinity(t, repo)
	if err := affinity.Renew(context.Background(), "robot-ghost"); err != nil {
		t.Fatalf("续期不应报错: %v", err)
	}
	if repo.upserts != 0 {
		t.Fatalf("不应写库，实际 %d 次", repo.upserts)
	}
	if _, err := repo.Lookup(context.Background(), "robot-ghost", time.Now().UTC()); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("不应存在幽灵记录: %v", err)
	}
}

func TestSessionAffinityUnregisterRequiresMatchingToken(t *testing.T) {
	repo := memory.NewTunnelSessionRepository()
	affinity := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }

	generation, err := affinity.Register(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	// 模拟「设备已在别的副本重连」：旧连接的删除必须无效。
	if err := affinity.Unregister(context.Background(), "robot-1", generation+1); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := repo.Lookup(context.Background(), "robot-1", now); err != nil {
		t.Fatalf("令牌不匹配时记录应保留: %v", err)
	}
	if err := affinity.Unregister(context.Background(), "robot-1", generation); err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if _, err := repo.Lookup(context.Background(), "robot-1", now); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("令牌匹配应删除记录: %v", err)
	}
}

func TestSessionAffinityLookupPropagatesState(t *testing.T) {
	repo := memory.NewTunnelSessionRepository()
	affinity := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }

	if _, err := affinity.Lookup(context.Background(), "robot-404"); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("期望 NotFound，实际 %v", err)
	}
	if _, err := affinity.Register(context.Background(), "robot-1"); err != nil {
		t.Fatalf("登记失败: %v", err)
	}
	routing, err := affinity.Lookup(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if routing.PodName != "robot-tunnel-1" || routing.PodIP != "10.0.0.7" {
		t.Fatalf("路由信息错误: %+v", routing)
	}
	// 越过 TTL 后必须报 Stale，而不是 NotFound。
	now = now.Add(DefaultAffinityTTL)
	if _, err := affinity.Lookup(context.Background(), "robot-1"); !errors.Is(err, domain.ErrSessionRecordStale) {
		t.Fatalf("期望 Stale，实际 %v", err)
	}
}

func TestNewSessionAffinityRequiresIdentity(t *testing.T) {
	if _, err := NewSessionAffinity(nil, "pod", ""); err == nil {
		t.Fatal("空仓储应报错")
	}
	if _, err := NewSessionAffinity(memory.NewTunnelSessionRepository(), "   ", ""); err == nil {
		t.Fatal("空 pod 名应报错")
	}
}
