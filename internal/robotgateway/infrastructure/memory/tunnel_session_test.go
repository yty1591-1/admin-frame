package memory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func sessionRecord(robotID string, generation int64, expiresAt time.Time) domain.TunnelSessionRecord {
	return domain.TunnelSessionRecord{
		RobotID: robotID, PodName: "robot-tunnel-0", PodIP: "10.0.0.1",
		Generation: generation, ExpiresAt: expiresAt, UpdatedAt: expiresAt.Add(-time.Minute),
	}
}

func TestTunnelSessionLookupNotFound(t *testing.T) {
	repo := NewTunnelSessionRepository()
	if _, err := repo.Lookup(context.Background(), "robot-404", time.Now().UTC()); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("期望 ErrSessionRecordNotFound，实际 %v", err)
	}
}

func TestTunnelSessionLookupStale(t *testing.T) {
	repo := NewTunnelSessionRepository()
	now := time.Now().UTC()
	if err := repo.Upsert(context.Background(), sessionRecord("robot-1", 7, now.Add(-time.Second))); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	record, err := repo.Lookup(context.Background(), "robot-1", now)
	if !errors.Is(err, domain.ErrSessionRecordStale) {
		t.Fatalf("期望 ErrSessionRecordStale，实际 %v", err)
	}
	// 过期时仍带出记录：排障要知道「它最后连在哪个 pod」。
	if record.PodName != "robot-tunnel-0" {
		t.Fatalf("过期记录应带出位置: %+v", record)
	}
}

func TestTunnelSessionDeleteRequiresMatchingGeneration(t *testing.T) {
	repo := NewTunnelSessionRepository()
	ctx := context.Background()
	now := time.Now().UTC()
	if err := repo.Upsert(ctx, sessionRecord("robot-1", 2, now.Add(time.Minute))); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	deleted, err := repo.Delete(ctx, "robot-1", 1)
	if err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if deleted {
		t.Fatal("令牌不匹配不应删除（迟到删除必须无效）")
	}
	if _, err := repo.Lookup(ctx, "robot-1", now); err != nil {
		t.Fatalf("记录应保留: %v", err)
	}
	deleted, err = repo.Delete(ctx, "robot-1", 2)
	if err != nil || !deleted {
		t.Fatalf("令牌匹配应删除: deleted=%v err=%v", deleted, err)
	}
}

func TestTunnelSessionUpsertOverwrites(t *testing.T) {
	repo := NewTunnelSessionRepository()
	ctx := context.Background()
	now := time.Now().UTC()
	if err := repo.Upsert(ctx, sessionRecord("robot-1", 1, now.Add(time.Minute))); err != nil {
		t.Fatalf("首次写入失败: %v", err)
	}
	updated := sessionRecord("robot-1", 2, now.Add(2*time.Minute))
	updated.PodName = "robot-tunnel-1"
	updated.UpdatedAt = now
	if err := repo.Upsert(ctx, updated); err != nil {
		t.Fatalf("覆盖写入失败: %v", err)
	}
	record, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if record.PodName != "robot-tunnel-1" || record.Generation != 2 {
		t.Fatalf("应保留最新位置: %+v", record)
	}
}

func TestTunnelSessionSweepExpiredHonoursLimit(t *testing.T) {
	repo := NewTunnelSessionRepository()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, robotID := range []string{"robot-1", "robot-2", "robot-3"} {
		if err := repo.Upsert(ctx, sessionRecord(robotID, 1, now.Add(-time.Minute))); err != nil {
			t.Fatalf("写入失败: %v", err)
		}
	}
	if err := repo.Upsert(ctx, sessionRecord("robot-live", 1, now.Add(time.Minute))); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	removed, err := repo.SweepExpired(ctx, now, 2)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if removed != 2 {
		t.Fatalf("应按 limit 只删 2 条，实际 %d", removed)
	}
	if _, err := repo.Lookup(ctx, "robot-live", now); err != nil {
		t.Fatalf("未过期记录不应被删: %v", err)
	}
	removed, err = repo.SweepExpired(ctx, now, 10)
	if err != nil || removed != 1 {
		t.Fatalf("应清掉剩余 1 条: removed=%d err=%v", removed, err)
	}
}
