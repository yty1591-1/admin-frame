package persistence

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

func tunnelSessionRecord() domain.TunnelSessionRecord {
	expires := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	return domain.TunnelSessionRecord{
		RobotID: "robot-1", PodName: "robot-tunnel-1", PodIP: "10.0.0.7",
		Generation: 42, ExpiresAt: expires, UpdatedAt: expires.Add(-time.Minute),
	}
}

// Upsert 必须单语句完成，避免并发登录下「先查再写」丢失更新。
func TestTunnelSessionUpsertIsSingleStatement(t *testing.T) {
	state := &fakeState{}
	db := newTestDB(t, state)
	repo, err := NewTunnelSessionRepository(db)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if err := repo.Upsert(context.Background(), tunnelSessionRecord()); err != nil {
		t.Fatalf("写入失败: %v", err)
	}
	query := strings.ToUpper(state.exec)
	for _, want := range []string{"INSERT INTO ROBOT_GATEWAY_TUNNEL_SESSION", "ON DUPLICATE KEY UPDATE", "EXPIRES_AT"} {
		if !strings.Contains(query, want) {
			t.Fatalf("SQL 缺少 %q:\n%s", want, state.exec)
		}
	}
}

// 删除条件必须带 generation：否则迟到删除会抹掉其它副本的新记录。
func TestTunnelSessionDeleteConditionsOnGeneration(t *testing.T) {
	state := &fakeState{}
	db := newTestDB(t, state)
	repo, err := NewTunnelSessionRepository(db)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	deleted, err := repo.Delete(context.Background(), "robot-1", 42)
	if err != nil {
		t.Fatalf("删除失败: %v", err)
	}
	if !deleted {
		t.Fatal("RowsAffected=1 时应报告已删除")
	}
	query := strings.ToUpper(state.exec)
	if !strings.Contains(query, "GENERATION = ?") {
		t.Fatalf("删除条件缺少 generation:\n%s", state.exec)
	}
}

func TestTunnelSessionRenewConditionsOnGenerationWithoutInsert(t *testing.T) {
	state := &fakeState{}
	repo, err := NewTunnelSessionRepository(newTestDB(t, state))
	if err != nil {
		t.Fatal(err)
	}
	renewed, err := repo.Renew(context.Background(), tunnelSessionRecord())
	if err != nil || !renewed {
		t.Fatalf("续期应报告更新: renewed=%v err=%v", renewed, err)
	}
	query := strings.ToUpper(state.exec)
	if !strings.HasPrefix(query, "UPDATE ROBOT_GATEWAY_TUNNEL_SESSION") ||
		!strings.Contains(query, "WHERE ROBOT_ID = ? AND GENERATION = ?") || strings.Contains(query, "INSERT") {
		t.Fatalf("续期只能更新相同令牌: %s", state.exec)
	}
}

func TestTunnelSessionInsertIfAbsentOnlyIgnoresDuplicate(t *testing.T) {
	for _, tc := range []struct {
		name         string
		err          error
		wantInserted bool
		wantErr      bool
	}{
		{name: "插入成功", wantInserted: true},
		{name: "主键冲突", err: &mysql.MySQLError{Number: 1062, Message: "duplicate"}},
		{name: "数据库故障", err: errors.New("connection lost"), wantErr: true},
		{name: "字段错误", err: &mysql.MySQLError{Number: 1406, Message: "too long"}, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := &fakeState{execErr: tc.err}
			repo, err := NewTunnelSessionRepository(newTestDB(t, state))
			if err != nil {
				t.Fatal(err)
			}
			inserted, err := repo.InsertIfAbsent(context.Background(), tunnelSessionRecord())
			if inserted != tc.wantInserted || (err != nil) != tc.wantErr {
				t.Fatalf("插入结果错误: inserted=%v err=%v", inserted, err)
			}
			query := strings.ToUpper(state.exec)
			if strings.Contains(query, "ON DUPLICATE KEY UPDATE") || strings.Contains(query, "INSERT IGNORE") {
				t.Fatalf("补登记不能覆盖现有记录或忽略非唯一键错误: %s", state.exec)
			}
		})
	}
}

func TestTunnelSessionLookupScansRecord(t *testing.T) {
	expires := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	state := &fakeState{queryRows: &fakeRows{
		columns: []string{"robot_id", "pod_name", "pod_ip", "generation", "expires_at", "updated_at"},
		values: [][]driver.Value{{
			"robot-1", "robot-tunnel-1", "10.0.0.7", int64(42), expires, expires.Add(-time.Minute),
		}},
	}}
	db := newTestDB(t, state)
	repo, err := NewTunnelSessionRepository(db)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	record, err := repo.Lookup(context.Background(), "robot-1", expires.Add(-time.Minute))
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if record.PodName != "robot-tunnel-1" || record.Generation != 42 || record.PodIP != "10.0.0.7" {
		t.Fatalf("字段扫描错误: %+v", record)
	}
}

// 过期记录返回 ErrSessionRecordStale，与「从未登录」区分开。
func TestTunnelSessionLookupStale(t *testing.T) {
	expires := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	state := &fakeState{queryRows: &fakeRows{
		columns: []string{"robot_id", "pod_name", "pod_ip", "generation", "expires_at", "updated_at"},
		values: [][]driver.Value{{
			"robot-1", "robot-tunnel-0", "", int64(7), expires, expires.Add(-time.Minute),
		}},
	}}
	db := newTestDB(t, state)
	repo, err := NewTunnelSessionRepository(db)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	_, err = repo.Lookup(context.Background(), "robot-1", expires.Add(time.Second))
	if !errors.Is(err, domain.ErrSessionRecordStale) {
		t.Fatalf("期望 ErrSessionRecordStale，实际 %v", err)
	}
}

func TestTunnelSessionLookupNotFound(t *testing.T) {
	state := &fakeState{queryRows: &fakeRows{columns: []string{"robot_id"}}}
	db := newTestDB(t, state)
	repo, err := NewTunnelSessionRepository(db)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	if _, err := repo.Lookup(context.Background(), "robot-404", time.Now().UTC()); !errors.Is(err, domain.ErrSessionRecordNotFound) {
		t.Fatalf("期望 ErrSessionRecordNotFound，实际 %v", err)
	}
}

// 清理任务先按过期时刻取候选、再按主键删，且删除时二次校验 expires_at。
func TestTunnelSessionSweepExpiredTwoStep(t *testing.T) {
	state := &fakeState{queryRows: &fakeRows{
		columns: []string{"robot_id"},
		values:  [][]driver.Value{{"robot-1"}, {"robot-2"}},
	}}
	db := newTestDB(t, state)
	repo, err := NewTunnelSessionRepository(db)
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	removed, err := repo.SweepExpired(context.Background(), time.Now().UTC(), 10)
	if err != nil {
		t.Fatalf("清理失败: %v", err)
	}
	if removed != 1 {
		t.Fatalf("RowsAffected=1 时应报告 1，实际 %d", removed)
	}
	if !strings.Contains(strings.ToUpper(state.query), "ORDER BY EXPIRES_AT, ROBOT_ID LIMIT") {
		t.Fatalf("候选查询应带排序与上限: %s", state.query)
	}
	if !strings.Contains(strings.ToUpper(state.exec), "EXPIRES_AT <= ?") {
		t.Fatalf("删除时应二次校验过期: %s", state.exec)
	}
}

func TestTunnelSessionSweepExpiredZeroLimit(t *testing.T) {
	repo, err := NewTunnelSessionRepository(newTestDB(t, &fakeState{}))
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	removed, err := repo.SweepExpired(context.Background(), time.Now().UTC(), 0)
	if err != nil || removed != 0 {
		t.Fatalf("limit<=0 应无操作: removed=%d err=%v", removed, err)
	}
}

func TestTunnelSessionValidateRejectsMissingPod(t *testing.T) {
	repo, err := NewTunnelSessionRepository(newTestDB(t, &fakeState{}))
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	record := tunnelSessionRecord()
	record.PodName = ""
	if err := repo.Upsert(context.Background(), record); !errors.Is(err, domain.ErrInvalidSessionRecord) {
		t.Fatalf("空 pod_name 应报 ErrInvalidSessionRecord，实际 %v", err)
	}
}
