package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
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

func (r *countingRepo) Renew(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	r.upserts++
	if r.err != nil {
		return false, r.err
	}
	return r.inner.Renew(ctx, record)
}

func (r *countingRepo) InsertIfAbsent(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	r.upserts++
	if r.err != nil {
		return false, r.err
	}
	return r.inner.InsertIfAbsent(ctx, record)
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

func TestSessionAffinityInitialFailureRetriesNextHeartbeat(t *testing.T) {
	ctx := context.Background()
	repo := &countingRepo{inner: memory.NewTunnelSessionRepository(), err: errors.New("db down")}
	a := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	generation, err := a.Register(ctx, "robot-1")
	if err == nil || generation == 0 {
		t.Fatalf("登记失败应保留令牌: generation=%d err=%v", generation, err)
	}
	repo.err = nil
	now = now.Add(time.Second)
	if err := a.RenewGeneration(ctx, "robot-1", generation); err != nil {
		t.Fatal(err)
	}
	record, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil || record.Generation != generation || !record.ExpiresAt.Equal(now.Add(a.ttl)) {
		t.Fatalf("下一次心跳应立即安全补登记: record=%+v err=%v", record, err)
	}
}

func TestSessionAffinityOldOwnerCannotRenewOrDeleteNewOwner(t *testing.T) {
	for _, initialFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "原登记成功", true: "原登记失败"}[initialFailure], func(t *testing.T) {
			ctx := context.Background()
			inner := memory.NewTunnelSessionRepository()
			repo := &countingRepo{inner: inner}
			if initialFailure {
				repo.err = errors.New("db down")
			}
			old := newTestAffinity(t, repo)
			now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
			old.now = func() time.Time { return now }
			oldGeneration, _ := old.Register(ctx, "robot-1")
			repo.err = nil
			newOwner, err := NewSessionAffinity(inner, "robot-tunnel-2", "10.0.0.8")
			if err != nil {
				t.Fatal(err)
			}
			newOwner.now = func() time.Time { return now }
			newGeneration, err := newOwner.Register(ctx, "robot-1")
			if err != nil {
				t.Fatal(err)
			}
			want, err := inner.Lookup(ctx, "robot-1", now)
			if err != nil {
				t.Fatal(err)
			}
			now = now.Add(DefaultAffinityRenewEvery)
			if err := old.RenewGeneration(ctx, "robot-1", oldGeneration); err != nil {
				t.Fatal(err)
			}
			if err := old.Unregister(ctx, "robot-1", oldGeneration); err != nil {
				t.Fatal(err)
			}
			got, err := inner.Lookup(ctx, "robot-1", now)
			if err != nil || got != want || got.Generation != newGeneration {
				t.Fatalf("旧续期/删除修改了新所有者: got=%+v want=%+v err=%v", got, want, err)
			}
		})
	}
}

func TestSessionAffinitySamePodOldHeartbeatAndUnregisterAreNoops(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewTunnelSessionRepository()
	a := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	a.now = func() time.Time { return now }
	oldGeneration, err := a.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	generation, err := a.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := repo.Lookup(ctx, "robot-1", now)
	now = now.Add(DefaultAffinityRenewEvery)
	if err := a.RenewGeneration(ctx, "robot-1", oldGeneration); err != nil {
		t.Fatal(err)
	}
	if err := a.Unregister(ctx, "robot-1", oldGeneration); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil || got != want || a.conns["robot-1"].generation != generation {
		t.Fatalf("同副本旧连接不应影响新连接: got=%+v conn=%+v err=%v", got, a.conns["robot-1"], err)
	}
	if err := a.RenewGeneration(ctx, "robot-1", generation); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Lookup(ctx, "robot-1", now)
	if err != nil || !got.ExpiresAt.Equal(now.Add(a.ttl)) {
		t.Fatalf("新连接仍应正常续期: got=%+v err=%v", got, err)
	}
}

func TestSessionAffinityRetryConflictCannotReclaimAfterNewOwnerLeaves(t *testing.T) {
	ctx := context.Background()
	inner := memory.NewTunnelSessionRepository()
	repo := &countingRepo{inner: inner, err: errors.New("db down")}
	a := newTestAffinity(t, repo)
	generation, _ := a.Register(ctx, "robot-1")
	repo.err = nil
	newOwner := newTestAffinity(t, inner)
	newGeneration, err := newOwner.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.RenewGeneration(ctx, "robot-1", generation); err != nil {
		t.Fatal(err)
	}
	if err := newOwner.Unregister(ctx, "robot-1", newGeneration); err != nil {
		t.Fatal(err)
	}
	if err := a.RenewGeneration(ctx, "robot-1", generation); err != nil {
		t.Fatal(err)
	}
	if _, err := inner.Lookup(ctx, "robot-1", time.Now()); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("已确认所有权冲突后不能补回旧登记: %v", err)
	}
}

func TestNewGenerationUsesAll63BitsAndRejectsZero(t *testing.T) {
	var data [16]byte
	binary.BigEndian.PutUint64(data[8:], 1<<63|1<<62|7)
	generation, err := newGeneration(bytes.NewReader(data[:]))
	if err != nil || generation != 1<<62|7 {
		t.Fatalf("应忽略零令牌并保留第63位随机性: generation=%d err=%v", generation, err)
	}
}

// 并发续期、同副本重连和注销后，本地与仓储必须仍指向同一连接。
func TestSessionAffinityConcurrentReconnectKeepsCurrentGeneration(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewTunnelSessionRepository()
	a := newTestAffinity(t, repo)
	a.renew = 0
	for i := 0; i < 30; i++ {
		old, err := a.Register(ctx, "robot-1")
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			if err := a.RenewGeneration(ctx, "robot-1", old); err != nil {
				t.Error(err)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			if err := a.Unregister(ctx, "robot-1", old); err != nil {
				t.Error(err)
			}
		}()
		close(start)
		current, err := a.Register(ctx, "robot-1")
		if err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		got, err := repo.Lookup(ctx, "robot-1", time.Now())
		if err != nil || got.Generation != current || a.conns["robot-1"].generation != current {
			t.Fatalf("并发旧更新恢复了旧连接: current=%d record=%+v conn=%+v err=%v", current, got, a.conns["robot-1"], err)
		}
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

func TestSessionAffinityOldOwnerCannotRenewOrDelete(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewTunnelSessionRepository()
	old := newTestAffinity(t, repo)
	current, err := NewSessionAffinity(repo, "robot-tunnel-2", "10.0.0.8")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	old.now = func() time.Time { return now }
	current.now = old.now
	oldToken, err := old.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	newToken, err := current.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	before, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(DefaultAffinityRenewEvery)
	if err := old.RenewGeneration(ctx, "robot-1", oldToken); err != nil {
		t.Fatal(err)
	}
	if err := old.Unregister(ctx, "robot-1", oldToken); err != nil {
		t.Fatal(err)
	}
	after, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil || after != before || after.Generation != newToken {
		t.Fatalf("旧连接修改了新所有者: before=%+v after=%+v err=%v", before, after, err)
	}
}

func TestSessionAffinityFailedRegisterRetriesNextHeartbeat(t *testing.T) {
	ctx := context.Background()
	repo := &countingRepo{inner: memory.NewTunnelSessionRepository(), err: errors.New("首次写入失败")}
	affinity := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }
	token, err := affinity.Register(ctx, "robot-1")
	if err == nil || token == 0 {
		t.Fatalf("预期首次登记失败并保留令牌: token=%d err=%v", token, err)
	}
	repo.err = nil
	now = now.Add(time.Second)
	if err := affinity.RenewGeneration(ctx, "robot-1", token); err != nil {
		t.Fatal(err)
	}
	record, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil || record.Generation != token || !record.ExpiresAt.Equal(now.Add(DefaultAffinityTTL)) {
		t.Fatalf("下一心跳未恢复登记: record=%+v err=%v", record, err)
	}
}

func TestSessionAffinityFailedRegisterCannotStealNewOwner(t *testing.T) {
	ctx := context.Background()
	repo := &countingRepo{inner: memory.NewTunnelSessionRepository(), err: errors.New("首次写入失败")}
	old := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	old.now = func() time.Time { return now }
	token, err := old.Register(ctx, "robot-1")
	if err == nil {
		t.Fatal("预期首次登记失败")
	}
	repo.err = nil
	owner := domain.TunnelSessionRecord{RobotID: "robot-1", PodName: "robot-tunnel-2", Generation: token + 1, ExpiresAt: now.Add(time.Minute), UpdatedAt: now}
	if err := repo.inner.Upsert(ctx, owner); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := old.RenewGeneration(ctx, "robot-1", token); err != nil {
		t.Fatal(err)
	}
	record, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil || record != owner {
		t.Fatalf("重试抢占了新所有者: record=%+v err=%v", record, err)
	}
	if _, err := repo.inner.Delete(ctx, "robot-1", owner.Generation); err != nil {
		t.Fatal(err)
	}
	if err := old.RenewGeneration(ctx, "robot-1", token); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Lookup(ctx, "robot-1", now); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("确定失去所有权后不得重新插入: %v", err)
	}
}

func TestSessionAffinitySamePodOldConnectionIsIgnored(t *testing.T) {
	ctx := context.Background()
	repo := memory.NewTunnelSessionRepository()
	affinity := newTestAffinity(t, repo)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }
	old, err := affinity.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	current, err := affinity.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(DefaultAffinityRenewEvery)
	if err := affinity.RenewGeneration(ctx, "robot-1", old); err != nil {
		t.Fatal(err)
	}
	if err := affinity.Unregister(ctx, "robot-1", old); err != nil {
		t.Fatal(err)
	}
	record, err := repo.Lookup(ctx, "robot-1", now)
	if err != nil || record.Generation != current || !record.UpdatedAt.Equal(now.Add(-DefaultAffinityRenewEvery)) {
		t.Fatalf("旧连接改变新连接记录: record=%+v err=%v", record, err)
	}
	if err := affinity.RenewGeneration(ctx, "robot-1", current); err != nil {
		t.Fatal(err)
	}
	record, err = repo.Lookup(ctx, "robot-1", now)
	if err != nil || !record.UpdatedAt.Equal(now) {
		t.Fatalf("新连接本地登记被旧注销删除: record=%+v err=%v", record, err)
	}
}

// 模拟数据库已提交但响应丢失，下一心跳必须按原令牌续期。
type uncertainRegisterRepo struct {
	domain.TunnelSessionRepository
}

func (r uncertainRegisterRepo) Upsert(ctx context.Context, record domain.TunnelSessionRecord) error {
	if err := r.TunnelSessionRepository.Upsert(ctx, record); err != nil {
		return err
	}
	return errors.New("写入响应丢失")
}

func TestSessionAffinityUnknownRegisterResultRenewsSameToken(t *testing.T) {
	ctx := context.Background()
	inner := memory.NewTunnelSessionRepository()
	affinity := newTestAffinity(t, uncertainRegisterRepo{inner})
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	affinity.now = func() time.Time { return now }
	token, err := affinity.Register(ctx, "robot-1")
	if err == nil || token == 0 {
		t.Fatalf("响应丢失应返回错误并保留令牌: token=%d err=%v", token, err)
	}
	now = now.Add(time.Second)
	if err := affinity.RenewGeneration(ctx, "robot-1", token); err != nil {
		t.Fatal(err)
	}
	record, err := inner.Lookup(ctx, "robot-1", now)
	if err != nil || record.Generation != token || !record.UpdatedAt.Equal(now) || affinity.conns["robot-1"].pending {
		t.Fatalf("未知结果应按原令牌确认恢复: record=%+v err=%v", record, err)
	}
}

func TestSessionAffinityRandomFailureDoesNotRegister(t *testing.T) {
	repo := &countingRepo{inner: memory.NewTunnelSessionRepository()}
	affinity := newTestAffinity(t, repo)
	affinity.random = bytes.NewReader(nil)
	token, err := affinity.Register(context.Background(), "robot-1")
	if !errors.Is(err, io.EOF) || token != 0 || repo.upserts != 0 || len(affinity.conns) != 0 {
		t.Fatalf("随机失败必须停止登记: token=%d writes=%d err=%v", token, repo.upserts, err)
	}
}

func TestGenerationUsesAll63BitsAndRetriesZero(t *testing.T) {
	var values [16]byte
	binary.BigEndian.PutUint64(values[8:], ^uint64(0))
	generation, err := newGeneration(bytes.NewReader(values[:]))
	if err != nil || generation != int64(1<<63-1) {
		t.Fatalf("应重试零值并保留63位: generation=%d err=%v", generation, err)
	}
}

// 阻塞续期以强制注销与心跳重叠，验证结束后不会恢复本地连接。
type blockingRenewRepo struct {
	domain.TunnelSessionRepository
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (r *blockingRenewRepo) Renew(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	r.once.Do(func() { close(r.started) })
	<-r.release
	return r.TunnelSessionRepository.Renew(ctx, record)
}

func TestSessionAffinityConcurrentUnregisterCannotRestoreLocalConnection(t *testing.T) {
	ctx := context.Background()
	repo := &blockingRenewRepo{TunnelSessionRepository: memory.NewTunnelSessionRepository(), started: make(chan struct{}), release: make(chan struct{})}
	affinity := newTestAffinity(t, repo)
	affinity.renew = 0
	token, err := affinity.Register(ctx, "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	renewed := make(chan error, 1)
	go func() { renewed <- affinity.RenewGeneration(ctx, "robot-1", token) }()
	<-repo.started
	unregistered := make(chan error, 1)
	go func() { unregistered <- affinity.Unregister(ctx, "robot-1", token) }()
	close(repo.release)
	if err := <-renewed; err != nil {
		t.Fatal(err)
	}
	if err := <-unregistered; err != nil {
		t.Fatal(err)
	}
	if _, ok := affinity.conns["robot-1"]; ok {
		t.Fatal("注销后恢复了旧连接的本地状态")
	}
	if err := affinity.RenewGeneration(ctx, "robot-1", token); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Lookup(ctx, "robot-1", time.Now()); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("注销后续期恢复了已删除记录: %v", err)
	}
}
