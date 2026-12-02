package persistence

import (
	"context"
	"database/sql/driver"
	"errors"
	"strings"
	"testing"
)

// seqIDs 是测试用主键生成器：这些用例不写入新版本，只需要非 nil。
type seqIDs struct{ n int64 }

func (s *seqIDs) Next() (int64, error) {
	s.n++
	return s.n, nil
}

// statusRows 构造「按版本查状态」的查询结果；values 为空表示查不到该版本。
func statusRows(values ...string) *fakeRows {
	rows := &fakeRows{columns: []string{"status"}}
	for _, v := range values {
		rows.values = append(rows.values, []driver.Value{v})
	}
	return rows
}

func newKeySetRepo(t *testing.T, state *fakeState) *KeySetRepository {
	t.Helper()
	repo, err := NewKeySetRepository(newTestDB(t, state), &seqIDs{})
	if err != nil {
		t.Fatalf("构造失败: %v", err)
	}
	return repo
}

// 设备对已生效版本回执是正常情况：MySQL 的 UPDATE 不产生变更时 RowsAffected
// 为 0，不能据此判定版本不存在，否则每次回执都记一条 ERROR。
func TestActivateAfterProvisionIsIdempotentWhenAlreadyActive(t *testing.T) {
	zero := int64(0)
	state := &fakeState{rowsAffected: &zero, queryRows: statusRows("active")}
	repo := newKeySetRepo(t, state)

	if err := repo.ActivateAfterProvision(context.Background(), "robot-1", "v1"); err != nil {
		t.Fatalf("已 active 的版本重复回执应成功，实际: %v", err)
	}
	if !strings.Contains(strings.ToUpper(state.query), "SELECT STATUS") {
		t.Fatalf("RowsAffected=0 时应回查状态，实际 query = %q", state.query)
	}
}

// 版本确实不存在时才按 not found 处理。
func TestActivateAfterProvisionReportsMissingVersion(t *testing.T) {
	zero := int64(0)
	state := &fakeState{rowsAffected: &zero, queryRows: statusRows()}
	repo := newKeySetRepo(t, state)

	err := repo.ActivateAfterProvision(context.Background(), "robot-1", "v9")
	if !errors.Is(err, ErrKeySetNotFound) {
		t.Fatalf("期望 ErrKeySetNotFound，实际: %v", err)
	}
}

// 已吊销 / 已被取代的版本不允许通过回执重新激活：那等于把作废密钥复活。
func TestActivateAfterProvisionRejectsInactiveStatus(t *testing.T) {
	for _, status := range []string{"revoked", "retired"} {
		zero := int64(0)
		state := &fakeState{rowsAffected: &zero, queryRows: statusRows(status)}
		repo := newKeySetRepo(t, state)
		if err := repo.ActivateAfterProvision(context.Background(), "robot-1", "v1"); !errors.Is(err, ErrKeySetNotFound) {
			t.Fatalf("status=%s 期望 ErrKeySetNotFound，实际: %v", status, err)
		}
	}
}

// 正常转正（provisioning → active）时不应多查一次。
func TestActivateAfterProvisionSkipsStatusLookupWhenUpdated(t *testing.T) {
	state := &fakeState{}
	repo := newKeySetRepo(t, state)

	if err := repo.ActivateAfterProvision(context.Background(), "robot-1", "v2"); err != nil {
		t.Fatalf("转正失败: %v", err)
	}
	if state.query != "" {
		t.Fatalf("RowsAffected=1 时不应回查，实际 query = %q", state.query)
	}
	if !strings.Contains(strings.ToUpper(state.exec), "SET STATUS = 'ACTIVE'") {
		t.Fatalf("exec 缺少转正语句: %q", state.exec)
	}
}
