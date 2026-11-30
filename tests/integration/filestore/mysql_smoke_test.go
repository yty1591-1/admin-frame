// Package filestore_test 是文件中心（ADR-0020 / FS-R07）的 MySQL 集成烟测。
//
// 覆盖：
//  1. 票据 FileID 经真实 MySQL 往返（防 persistence 缺列回归）；
//  2. 单次直传闭环：CreateTicket → 直传（内存 blob）→ Complete → Get → SoftDelete。
//
// 未设置 TEST_MYSQL_DSN 时由 testdb.MySQL 跳过（不允许静默假绿）。
package filestore_test

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/app"
	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/filestore/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/testdb"
)

func TestTicketFileIDMySQLRoundTrip(t *testing.T) {
	sqlDB := testdb.MySQL(t).SQL()
	resetFilestore(t, sqlDB)

	tickets, err := persistence.NewTicketRepository(sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	ticket, err := domain.NewUploadTicket(domain.UploadTicket{
		ID:           900001,
		TicketID:     "01JFSINTTICKET000000000001",
		FileID:       "01JFSINTFILE00000000000001",
		TenantID:     "t_int",
		OwnerID:      "u_int",
		Bucket:       "default",
		ObjectKey:    "attachment/t_int/2026/11/01JFSINTFILE00000000000001.pdf",
		Filename:     "a.pdf",
		ContentType:  "application/pdf",
		Category:     domain.CategoryAttachment,
		DeclaredSize: 128,
		Mode:         domain.ModeSingle,
		ExpiresAt:    now.Add(15 * time.Minute),
	}, now)
	if err != nil {
		t.Fatalf("NewUploadTicket: %v", err)
	}
	if err := tickets.Create(context.Background(), ticket); err != nil {
		t.Fatalf("Create: %v", err)
	}
	got, err := tickets.GetByTicketID(context.Background(), "t_int", ticket.TicketID)
	if err != nil {
		t.Fatalf("GetByTicketID: %v", err)
	}
	if got.FileID != ticket.FileID {
		t.Fatalf("FileID=%q, want %q", got.FileID, ticket.FileID)
	}
}

func TestUploadCompleteGetSoftDeleteMySQL(t *testing.T) {
	sqlDB := testdb.MySQL(t).SQL()
	resetFilestore(t, sqlDB)

	objects, err := persistence.NewObjectRepository(sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	tickets, err := persistence.NewTicketRepository(sqlDB)
	if err != nil {
		t.Fatal(err)
	}
	usage, err := persistence.NewUsageRepository(sqlDB)
	if err != nil {
		t.Fatal(err)
	}

	blobs := newSmokeBlob()
	clock := &fixedClock{now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	ids := &seqIDs{next: 910000}
	cfg := config.Config{
		Enabled:            true,
		MaxFileBytes:       64 << 10,
		PartSizeBytes:      5 << 20,
		TicketTTL:          15 * time.Minute,
		DownloadTTL:        5 * time.Minute,
		MultipartTTL:       time.Hour,
		AllowedCategories:  []string{"attachment"},
		QuotaEnforced:      boolPtr(false),
		TrashRetentionDays: intPtr(30),
		Sweep:              config.SweepConfig{BatchSize: 50, Interval: time.Minute},
	}
	single := int64(4 << 10)
	cfg.SinglePutMaxBytes = &single
	cfg.ApplyDefaults()

	upload, err := app.NewUploadService(app.UploadDependencies{
		Objects: objects, Tickets: tickets, Usage: usage, Blobs: blobs,
		Clock: clock, Audit: noopEmitter{}, IDs: ids,
	}, app.UploadOptions{Config: cfg, Bucket: "default", Service: "filestore-int"})
	if err != nil {
		t.Fatal(err)
	}
	download, err := app.NewDownloadService(app.DownloadDependencies{
		Objects: objects, Blobs: blobs, Clock: clock, Audit: noopEmitter{}, IDs: ids,
	}, app.UploadOptions{Config: cfg, Bucket: "default", Service: "filestore-int"})
	if err != nil {
		t.Fatal(err)
	}
	objectsSvc, err := app.NewObjectService(app.ObjectDependencies{
		Objects: objects, Usage: usage, Blobs: blobs, Clock: clock, Audit: noopEmitter{}, IDs: ids,
	}, app.UploadOptions{Config: cfg, Bucket: "default", Service: "filestore-int"})
	if err != nil {
		t.Fatal(err)
	}

	p := app.Principal{TenantID: "t_int", OwnerID: "u_int", Channel: "biz", TraceID: "trace-int"}
	body := append([]byte("%PDF-1.4"), bytes.Repeat([]byte("x"), 64)...)

	ticket, err := upload.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "doc.pdf", SizeBytes: int64(len(body)),
	})
	if err != nil {
		t.Fatalf("CreateTicket: %v", err)
	}
	if ticket.FileID == "" {
		t.Fatal("CreateTicket must return FileID")
	}
	if ticket.Form == nil {
		t.Fatal("single mode must return form")
	}
	key := ticket.Form.Fields["key"]
	blobs.put(key, body)

	object, err := upload.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID})
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	if object.FileID != ticket.FileID {
		t.Fatalf("Complete FileID=%q, want %q", object.FileID, ticket.FileID)
	}

	got, err := download.Get(context.Background(), p, object.FileID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Status != domain.StatusActive {
		t.Fatalf("status=%s, want active", got.Status)
	}

	if err := objectsSvc.SoftDelete(context.Background(), p, object.FileID); err != nil {
		t.Fatalf("SoftDelete: %v", err)
	}
	deleted, err := download.Get(context.Background(), p, object.FileID)
	if err != nil {
		t.Fatalf("Get after soft-delete: %v", err)
	}
	if deleted.Status != domain.StatusDeleted {
		t.Fatalf("status after soft-delete=%s, want deleted", deleted.Status)
	}

	stored, err := tickets.GetByTicketID(context.Background(), p.TenantID, ticket.TicketID)
	if err != nil {
		t.Fatalf("ticket after complete: %v", err)
	}
	if stored.FileID != ticket.FileID {
		t.Fatalf("persisted ticket FileID=%q, want %q", stored.FileID, ticket.FileID)
	}
}

func resetFilestore(t *testing.T, sqlDB *sql.DB) {
	t.Helper()
	// 表名写死在字面量里，避免 gosec G202 把常量拼接误判为动态 SQL。
	for _, stmt := range []string{
		`DELETE FROM file_upload_ticket`,
		`DELETE FROM file_object`,
		`DELETE FROM file_tenant_usage`,
	} {
		if _, err := sqlDB.Exec(stmt); err != nil {
			t.Fatalf("reset with %s: %v", stmt, err)
		}
	}
}

type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time { return c.now.UTC() }

type seqIDs struct {
	mu   sync.Mutex
	next int64
}

func (s *seqIDs) Next() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return s.next, nil
}

func (s *seqIDs) NextString() (string, error) {
	value, err := s.Next()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d", value), nil
}

type noopEmitter struct{}

func (noopEmitter) Emit(context.Context, audit.Event) error { return nil }

func boolPtr(v bool) *bool { return &v }
func intPtr(v int) *int    { return &v }

type smokeBlob struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newSmokeBlob() *smokeBlob {
	return &smokeBlob{objects: make(map[string][]byte)}
}

func (b *smokeBlob) put(key string, body []byte) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.objects[key] = append([]byte(nil), body...)
}

func (b *smokeBlob) Stat(_ context.Context, _, key string) (domain.BlobInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, ok := b.objects[key]
	if !ok {
		return domain.BlobInfo{}, fmt.Errorf("%w: %s", domain.ErrObjectMissing, key)
	}
	return domain.BlobInfo{Size: int64(len(body)), ContentType: "application/pdf", ETag: "etag"}, nil
}

func (b *smokeBlob) OpenHead(_ context.Context, _, key string, n int) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	body, ok := b.objects[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrObjectMissing, key)
	}
	if len(body) < n {
		return append([]byte(nil), body...), nil
	}
	return append([]byte(nil), body[:n]...), nil
}

func (b *smokeBlob) Open(_ context.Context, _, key string) (io.ReadCloser, domain.BlobInfo, error) {
	info, err := b.Stat(context.Background(), "", key)
	if err != nil {
		return nil, domain.BlobInfo{}, err
	}
	b.mu.Lock()
	body := append([]byte(nil), b.objects[key]...)
	b.mu.Unlock()
	return io.NopCloser(bytes.NewReader(body)), info, nil
}

func (b *smokeBlob) Delete(_ context.Context, _, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.objects, key)
	return nil
}

func (b *smokeBlob) PresignGet(_ context.Context, _, key string, ttl time.Duration) (string, time.Time, error) {
	return "https://example.test/get/" + key, time.Now().UTC().Add(ttl), nil
}

func (b *smokeBlob) SignPostPolicy(_ context.Context, req domain.PostPolicyRequest) (domain.PostPolicyForm, error) {
	return domain.PostPolicyForm{
		URL: "https://example.test/upload",
		Fields: map[string]string{
			"key":              req.Key,
			"Content-Type":     req.ContentType,
			"policy":           "p",
			"x-amz-signature":  "s",
			"x-fake-min-bytes": fmt.Sprintf("%d", req.MinBytes),
			"x-fake-max-bytes": fmt.Sprintf("%d", req.MaxBytes),
		},
		ExpiresAt: time.Now().UTC().Add(req.Expiry),
	}, nil
}

func (b *smokeBlob) CreateMultipart(context.Context, string, string, string) (string, error) {
	return "upload-1", nil
}
func (b *smokeBlob) PresignUploadPart(context.Context, string, string, string, int32, time.Duration) (string, error) {
	return "https://example.test/part", nil
}
func (b *smokeBlob) ListParts(context.Context, string, string, string) ([]domain.UploadedPart, error) {
	return nil, nil
}
func (b *smokeBlob) CompleteMultipart(context.Context, string, string, string, []domain.CompletedPart) (domain.BlobInfo, error) {
	return domain.BlobInfo{}, nil
}
func (b *smokeBlob) AbortMultipart(context.Context, string, string, string) error { return nil }
