package persistence

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

type fakeDriver struct{}
type fakeConn struct{ state *fakeState }
type fakeState struct {
	mu        sync.Mutex
	queryRows *fakeRows
	// queryRowsList 按调用顺序逐次弹出，供「同一事务里先 UPDATE 再 SELECT」的路径使用。
	queryRowsList []*fakeRows
	queryErr      error
	execErr       error
	// rowsAffected 为 nil 时按 1 处理（既有用例的默认期望）。
	rowsAffected *int64
	query        string
	exec         string
}

func (c fakeConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("prepare unsupported") }
func (c fakeConn) Close() error                        { return nil }
func (c fakeConn) Begin() (driver.Tx, error)           { return fakeTx{}, nil }
func (c fakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.query = query
	if len(c.state.queryRowsList) > 0 {
		rows := c.state.queryRowsList[0]
		c.state.queryRowsList = c.state.queryRowsList[1:]
		return rows, c.state.queryErr
	}
	return c.state.queryRows, c.state.queryErr
}
func (c fakeConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.exec = query
	if c.state.execErr != nil {
		return nil, c.state.execErr
	}
	return fakeResult{owner: c.state}, nil
}

// fakeTx 是空事务：这些用例只校验 SQL 与分支，不验证真实提交语义。
type fakeTx struct{}

func (fakeTx) Commit() error   { return nil }
func (fakeTx) Rollback() error { return nil }

type fakeRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

func (r *fakeRows) Columns() []string { return r.columns }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
	return nil
}

type fakeResult struct{ owner *fakeState }

func (fakeResult) LastInsertId() (int64, error) { return 0, nil }

// RowsAffected 默认 1；需要模拟「幂等更新无变更」时由用例显式设 0。
func (r fakeResult) RowsAffected() (int64, error) {
	if r.owner != nil && r.owner.rowsAffected != nil {
		return *r.owner.rowsAffected, nil
	}
	return 1, nil
}

var driverOnce sync.Once

func newTestDB(t *testing.T, state *fakeState) *sql.DB {
	t.Helper()
	driverOnce.Do(func() { sql.Register("robotgateway-test", fakeDriver{}) })
	fakeDriverState = state
	db, err := sql.Open("robotgateway-test", "")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var fakeDriverState *fakeState

func (fakeDriver) Open(string) (driver.Conn, error) { return fakeConn{state: fakeDriverState}, nil }
func mustTime(value string) time.Time {
	parsed, err := time.ParseInLocation("2006-01-02 15:04:05", value, time.UTC)
	if err != nil {
		panic(err)
	}
	return parsed
}

func TestDeviceRepositoryCreateAndGet(t *testing.T) {
	now := mustTime("2026-11-27 00:00:00")
	state := &fakeState{queryRows: &fakeRows{columns: []string{"id", "robot_id", "tenant_id", "certificate_fingerprint", "profile", "status", "created_at", "updated_at"}, values: [][]driver.Value{{int64(1), "robot-1", "tenant-1", strings.Repeat("a", 64), "profile-v1", "active", now, now}}}}
	repo, err := NewDeviceRepository(newTestDB(t, state))
	if err != nil {
		t.Fatal(err)
	}
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "profile-v1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.exec, "INSERT INTO robot_gateway_device") {
		t.Fatalf("exec query = %q", state.exec)
	}
	got, err := repo.Get(context.Background(), "robot-1")
	if err != nil || got.RobotID != device.RobotID {
		t.Fatalf("Get() = %+v, %v", got, err)
	}
}
func TestDeviceRepositoryMapsDuplicateAndMissingRows(t *testing.T) {
	state := &fakeState{execErr: errors.New("Error 1062: Duplicate entry"), queryRows: &fakeRows{columns: []string{"id", "robot_id", "tenant_id", "certificate_fingerprint", "profile", "status", "created_at", "updated_at"}}}
	repo, err := NewDeviceRepository(newTestDB(t, state))
	if err != nil {
		t.Fatal(err)
	}
	device, _ := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "profile-v1", mustTime("2026-11-27 00:00:00"))
	if err := repo.Create(context.Background(), device); !errors.Is(err, domain.ErrDeviceConflict) {
		t.Fatalf("duplicate error = %v", err)
	}
	if _, err := repo.Get(context.Background(), "missing"); !errors.Is(err, domain.ErrDeviceNotFound) {
		t.Fatalf("missing error = %v", err)
	}
}
