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

func TestTunnelSessionConditionalWritesProtectNewOwner(t *testing.T) {
	repo := NewTunnelSessionRepository()
	ctx := context.Background()
	now := time.Now().UTC()
	old := sessionRecord("robot-1", 1, now.Add(time.Minute))
	owner := sessionRecord("robot-1", 2, now.Add(2*time.Minute))
	owner.PodName = "robot-tunnel-2"
	if renewed, err := repo.Renew(ctx, old); err != nil || renewed {
		t.Fatalf("续期不得插入缺失记录: renewed=%v err=%v", renewed, err)
	}
	if inserted, err := repo.InsertIfAbsent(ctx, old); err != nil || !inserted {
		t.Fatalf("补缺失败: inserted=%v err=%v", inserted, err)
	}
	if err := repo.Upsert(ctx, owner); err != nil {
		t.Fatal(err)
	}
	old.ExpiresAt = now.Add(3 * time.Minute)
	if renewed, err := repo.Renew(ctx, old); err != nil || renewed {
		t.Fatalf("旧令牌续期必须无效: renewed=%v err=%v", renewed, err)
	}
	if inserted, err := repo.InsertIfAbsent(ctx, old); err != nil || inserted {
		t.Fatalf("补缺不得覆盖现有所有者: inserted=%v err=%v", inserted, err)
	}
	if deleted, err := repo.Delete(ctx, old.RobotID, old.Generation); err != nil || deleted {
		t.Fatalf("旧令牌注销必须无效: deleted=%v err=%v", deleted, err)
	}
	record, err := repo.Lookup(ctx, owner.RobotID, now)
	if err != nil || record != owner {
		t.Fatalf("新所有者记录被修改: record=%+v err=%v", record, err)
	}
	owner.ExpiresAt = now.Add(4 * time.Minute)
	if renewed, err := repo.Renew(ctx, owner); err != nil || !renewed {
		t.Fatalf("当前令牌应可续期: renewed=%v err=%v", renewed, err)
	}
	record, err = repo.Lookup(ctx, owner.RobotID, now)
	if err != nil || record != owner {
		t.Fatalf("当前令牌续期未落库: record=%+v err=%v", record, err)
	}
}

func TestTunnelSessionSweepOrdersByExpiryThenIDAndIncludesBoundary(t *testing.T) {
	repo := NewTunnelSessionRepository()
	ctx := context.Background()
	now := time.Now().UTC()
	for _, record := range []domain.TunnelSessionRecord{
		sessionRecord("robot-z", 1, now.Add(-time.Second)),
		sessionRecord("robot-b", 2, now),
		sessionRecord("robot-a", 3, now),
		sessionRecord("robot-live", 4, now.Add(time.Second)),
	} {
		if err := repo.Upsert(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	if removed, err := repo.SweepExpired(ctx, now, 2); err != nil || removed != 2 {
		t.Fatalf("应清理最早两条记录: removed=%d err=%v", removed, err)
	}
	for _, id := range []string{"robot-z", "robot-a"} {
		if _, err := repo.Lookup(ctx, id, now); !errors.Is(err, domain.ErrSessionRecordNotFound) {
			t.Fatalf("应优先删除 %s: %v", id, err)
		}
	}
	if _, err := repo.Lookup(ctx, "robot-b", now); !errors.Is(err, domain.ErrSessionRecordStale) {
		t.Fatalf("边界记录应过期但按limit保留: %v", err)
	}
	if removed, err := repo.SweepExpired(ctx, now, 2); err != nil || removed != 1 {
		t.Fatalf("应包含等于边界的剩余记录: removed=%d err=%v", removed, err)
	}
	if _, err := repo.Lookup(ctx, "robot-live", now); err != nil {
		t.Fatalf("未来记录应保留: %v", err)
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

func TestTunnelSessionConditionalWritesAndMissingRecordRecovery(t *testing.T) {
	ctx := context.Background()
	repo := NewTunnelSessionRepository()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	old := sessionRecord("robot-1", 1, now.Add(time.Minute))
	current := sessionRecord("robot-1", 2, now.Add(2*time.Minute))
	current.PodName = "robot-tunnel-2"
	if err := repo.Upsert(ctx, old); err != nil {
		t.Fatal(err)
	}
	if err := repo.Upsert(ctx, current); err != nil {
		t.Fatal(err)
	}
	old.ExpiresAt = now.Add(3 * time.Minute)
	if updated, err := repo.Renew(ctx, old); err != nil || updated {
		t.Fatalf("旧令牌续期必须无效: updated=%v err=%v", updated, err)
	}
	if inserted, err := repo.InsertIfAbsent(ctx, old); err != nil || inserted {
		t.Fatalf("重试不得覆盖已有所有者: inserted=%v err=%v", inserted, err)
	}
	if deleted, err := repo.Delete(ctx, old.RobotID, old.Generation); err != nil || deleted {
		t.Fatalf("旧令牌删除必须无效: deleted=%v err=%v", deleted, err)
	}
	got, err := repo.Lookup(ctx, current.RobotID, now)
	if err != nil || got != current {
		t.Fatalf("现有记录发生变化: got=%+v want=%+v err=%v", got, current, err)
	}
	if _, err := repo.Delete(ctx, current.RobotID, current.Generation); err != nil {
		t.Fatal(err)
	}
	if updated, err := repo.Renew(ctx, old); err != nil || updated {
		t.Fatalf("续期不得插入缺失记录: updated=%v err=%v", updated, err)
	}
	if inserted, err := repo.InsertIfAbsent(ctx, old); err != nil || !inserted {
		t.Fatalf("缺失登记应能安全补回: inserted=%v err=%v", inserted, err)
	}
	old.ExpiresAt = now.Add(4 * time.Minute)
	if updated, err := repo.Renew(ctx, old); err != nil || !updated {
		t.Fatalf("相同令牌应能续期: updated=%v err=%v", updated, err)
	}
}

func TestTunnelSessionSweepBoundaryAndStableOrder(t *testing.T) {
	ctx := context.Background()
	repo := NewTunnelSessionRepository()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for _, record := range []domain.TunnelSessionRecord{
		sessionRecord("a-newer", 1, now),
		sessionRecord("c-oldest", 2, now.Add(-time.Minute)),
		sessionRecord("b-oldest", 3, now.Add(-time.Minute)),
		sessionRecord("live", 4, now.Add(time.Second)),
	} {
		if err := repo.Upsert(ctx, record); err != nil {
			t.Fatal(err)
		}
	}
	for _, robotID := range []string{"b-oldest", "c-oldest", "a-newer"} {
		if removed, err := repo.SweepExpired(ctx, now, 1); err != nil || removed != 1 {
			t.Fatalf("每批应删除1条: removed=%d err=%v", removed, err)
		}
		if _, err := repo.Lookup(ctx, robotID, now); !errors.Is(err, domain.ErrSessionRecordNotFound) {
			t.Fatalf("应先按过期时间再按设备名清理 %s: %v", robotID, err)
		}
	}
	if _, err := repo.Lookup(ctx, "live", now); err != nil {
		t.Fatalf("未到过期边界的记录必须保留: %v", err)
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
