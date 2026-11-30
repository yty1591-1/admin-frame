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

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

type ticketFakeDriver struct{}
type ticketFakeConn struct{ state *ticketFakeState }
type ticketFakeState struct {
	mu        sync.Mutex
	queryRows *ticketFakeRows
	queryErr  error
	execErr   error
	query     string
	exec      string
	execArgs  []driver.NamedValue
}

func (c ticketFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("prepare unsupported")
}
func (c ticketFakeConn) Close() error              { return nil }
func (c ticketFakeConn) Begin() (driver.Tx, error) { return nil, errors.New("transactions unsupported") }
func (c ticketFakeConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.query = query
	if c.state.queryErr != nil {
		return nil, c.state.queryErr
	}
	return c.state.queryRows, nil
}
func (c ticketFakeConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.exec = query
	c.state.execArgs = append([]driver.NamedValue(nil), args...)
	if c.state.execErr != nil {
		return nil, c.state.execErr
	}
	return ticketFakeResult{}, nil
}

type ticketFakeRows struct {
	columns []string
	values  [][]driver.Value
	index   int
}

func (r *ticketFakeRows) Columns() []string { return r.columns }
func (r *ticketFakeRows) Close() error      { return nil }
func (r *ticketFakeRows) Next(dest []driver.Value) error {
	if r.index >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.index])
	r.index++
	return nil
}

type ticketFakeResult struct{}

func (ticketFakeResult) LastInsertId() (int64, error) { return 0, nil }
func (ticketFakeResult) RowsAffected() (int64, error) { return 1, nil }

var (
	ticketDriverOnce  sync.Once
	ticketFakeDBState *ticketFakeState
)

func (ticketFakeDriver) Open(string) (driver.Conn, error) {
	return ticketFakeConn{state: ticketFakeDBState}, nil
}

func newTicketTestDB(t *testing.T, state *ticketFakeState) *sql.DB {
	t.Helper()
	ticketDriverOnce.Do(func() { sql.Register("filestore-ticket-test", ticketFakeDriver{}) })
	ticketFakeDBState = state
	db, err := sql.Open("filestore-ticket-test", "")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func sampleTicket(t *testing.T, now time.Time) domain.UploadTicket {
	t.Helper()
	ticket, err := domain.NewUploadTicket(domain.UploadTicket{
		ID:           42,
		TicketID:     "01J8ZK4M2QX3N7P5RS9TVW6YB8",
		FileID:       "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:     "t_01HQ",
		OwnerID:      "u_1",
		Bucket:       "default",
		ObjectKey:    "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:     "avatar.png",
		ContentType:  "image/png",
		Category:     domain.CategoryAvatar,
		DeclaredSize: 1024,
		Mode:         domain.ModeSingle,
		ExpiresAt:    now.Add(15 * time.Minute),
	}, now)
	if err != nil {
		t.Fatalf("sampleTicket: %v", err)
	}
	return ticket
}

func TestTicketColumnsIncludeFileID(t *testing.T) {
	if !strings.Contains(ticketColumns, "file_id") {
		t.Fatalf("ticketColumns missing file_id: %s", ticketColumns)
	}
	nCols := 0
	for _, part := range strings.Split(ticketColumns, ",") {
		if strings.TrimSpace(part) != "" {
			nCols++
		}
	}
	const placeholders = 18
	if nCols != placeholders {
		t.Fatalf("columns=%d placeholders=%d", nCols, placeholders)
	}
}

func TestTicketRepositoryCreatePersistsFileID(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ticket := sampleTicket(t, now)
	state := &ticketFakeState{}
	repo, err := NewTicketRepository(newTicketTestDB(t, state))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(context.Background(), ticket); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(state.exec, "file_id") {
		t.Fatalf("INSERT missing file_id: %s", state.exec)
	}
	found := false
	for _, arg := range state.execArgs {
		if s, ok := arg.Value.(string); ok && s == ticket.FileID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("INSERT args missing FileID %q: %#v", ticket.FileID, state.execArgs)
	}
}

func TestTicketRepositoryGetByTicketIDReturnsFileID(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ticket := sampleTicket(t, now)
	state := &ticketFakeState{
		queryRows: &ticketFakeRows{
			columns: []string{"id", "ticket_id", "file_id", "tenant_id", "owner_id", "bucket", "object_key",
				"filename", "content_type", "category", "declared_size", "mode", "upload_id", "part_count",
				"status", "expires_at", "created_at", "updated_at"},
			values: [][]driver.Value{{
				ticket.ID, ticket.TicketID, ticket.FileID, ticket.TenantID, ticket.OwnerID,
				ticket.Bucket, ticket.ObjectKey, ticket.Filename, ticket.ContentType,
				string(ticket.Category), ticket.DeclaredSize, string(ticket.Mode),
				nil, nil, string(ticket.Status),
				ticket.ExpiresAt, ticket.CreatedAt, ticket.UpdatedAt,
			}},
		},
	}
	repo, err := NewTicketRepository(newTicketTestDB(t, state))
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.GetByTicketID(context.Background(), ticket.TenantID, ticket.TicketID)
	if err != nil {
		t.Fatal(err)
	}
	if got.FileID != ticket.FileID {
		t.Fatalf("FileID=%q, want %q", got.FileID, ticket.FileID)
	}
}
