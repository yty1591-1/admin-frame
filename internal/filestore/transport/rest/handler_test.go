package rest_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/app"
	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/filestore/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/filestore/transport/rest"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

func TestCreateTicketRejectsUnknownFields(t *testing.T) {
	h := newTestHandler(t, "biz")
	body := `{"category":"attachment","filename":"a.pdf","size_bytes":100,"tenant_id":"evil"}`
	req := httptest.NewRequest(http.MethodPost, "/biz/v1/files/tickets", bytes.NewBufferString(body))
	req = req.WithContext(withPrincipal(req.Context(), "biz", "merchant-a", "user-1"))
	rec := httptest.NewRecorder()
	h.CreateTicket(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func TestCreateTicketBizOK(t *testing.T) {
	h := newTestHandler(t, "biz")
	body := `{"category":"attachment","filename":"a.pdf","size_bytes":100}`
	req := httptest.NewRequest(http.MethodPost, "/biz/v1/files/tickets", bytes.NewBufferString(body))
	req = req.WithContext(withPrincipal(req.Context(), "biz", "merchant-a", "user-1"))
	rec := httptest.NewRecorder()
	h.CreateTicket(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201; body=%s", rec.Code, rec.Body.String())
	}
	var env apiresp.Envelope
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d message=%s", env.Code, env.Message)
	}
}

func TestCCreateTicketRejectsContract(t *testing.T) {
	h := newTestHandler(t, "c")
	body := `{"category":"contract","filename":"a.pdf","size_bytes":100}`
	req := httptest.NewRequest(http.MethodPost, "/c/v1/files/tickets", bytes.NewBufferString(body))
	req = req.WithContext(withPrincipal(req.Context(), "c", "merchant-a", "user-1"))
	rec := httptest.NewRecorder()
	h.CreateTicket(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
	}
}

func withPrincipal(ctx context.Context, channel, tenant, subject string) context.Context {
	return auth.WithPrincipal(ctx, auth.Principal{
		Channel:         auth.Channel(channel),
		SubjectID:       subject,
		MerchantID:      tenant,
		CurrentTenantID: tenant,
	})
}

func newTestHandler(t *testing.T, channel string) *rest.Handler {
	t.Helper()
	cfg := config.Config{}
	cfg.ApplyDefaults()
	cfg.Enabled = true

	objects := memory.NewObjectRepository()
	tickets := memory.NewTicketRepository()
	usageRepo := memory.NewUsageRepository()
	blobs := newFakeBlob()
	ids := &seqIDs{}
	clock := fixedClock{now: time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)}
	opts := app.UploadOptions{Config: cfg, Bucket: "default", Service: "filestore-test"}

	upload, err := app.NewUploadService(app.UploadDependencies{
		Objects: objects, Tickets: tickets, Usage: usageRepo, Blobs: blobs,
		Quota: unlimitedQuota{}, Clock: clock, IDs: ids,
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	download, err := app.NewDownloadService(app.DownloadDependencies{
		Objects: objects, Blobs: blobs, Clock: clock, IDs: ids,
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	objectSvc, err := app.NewObjectService(app.ObjectDependencies{
		Objects: objects, Usage: usageRepo, Blobs: blobs, Clock: clock, IDs: ids,
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	var usageSvc *app.UsageService
	if channel == "admin" {
		usageSvc, err = app.NewUsageService(app.UsageDependencies{Usage: usageRepo})
		if err != nil {
			t.Fatal(err)
		}
	}
	h, err := rest.NewHandler(rest.HandlerConfig{
		Upload: upload, Download: download, Objects: objectSvc, Usage: usageSvc,
		Channel: channel, PageLimits: pagination.Config{DefaultPageSize: 20, MaxPageSize: 100},
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

type seqIDs struct{ n int64 }

func (s *seqIDs) Next() (int64, error) { s.n++; return s.n, nil }
func (s *seqIDs) NextString() (string, error) {
	s.n++
	return "evt-" + time.Now().UTC().Format("150405.000"), nil
}

type unlimitedQuota struct{}

func (unlimitedQuota) Limit(context.Context, string, string) int64 { return domain.QuotaUnlimited }

type fakeBlob struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func newFakeBlob() *fakeBlob {
	return &fakeBlob{objects: make(map[string][]byte)}
}

func (f *fakeBlob) Stat(_ context.Context, _, key string) (domain.BlobInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.objects[key]
	if !ok {
		return domain.BlobInfo{}, domain.ErrObjectMissing
	}
	return domain.BlobInfo{Size: int64(len(body)), ContentType: "application/pdf"}, nil
}

func (f *fakeBlob) OpenHead(_ context.Context, _, key string, n int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.objects[key]
	if !ok {
		return nil, domain.ErrObjectMissing
	}
	if n > len(body) {
		n = len(body)
	}
	return append([]byte(nil), body[:n]...), nil
}

func (f *fakeBlob) Open(_ context.Context, _, key string) (io.ReadCloser, domain.BlobInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.objects[key]
	if !ok {
		return nil, domain.BlobInfo{}, domain.ErrObjectMissing
	}
	return io.NopCloser(strings.NewReader(string(body))), domain.BlobInfo{Size: int64(len(body))}, nil
}

func (f *fakeBlob) Delete(_ context.Context, _, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}

func (f *fakeBlob) PresignGet(_ context.Context, _, key string, ttl time.Duration) (string, time.Time, error) {
	return "https://cdn.example/get/" + key, time.Now().UTC().Add(ttl), nil
}

func (f *fakeBlob) SignPostPolicy(_ context.Context, req domain.PostPolicyRequest) (domain.PostPolicyForm, error) {
	return domain.PostPolicyForm{
		URL:       "https://cdn.example/post",
		Fields:    map[string]string{"key": req.Key, "Content-Type": req.ContentType},
		ExpiresAt: time.Now().UTC().Add(req.Expiry),
	}, nil
}

func (f *fakeBlob) CreateMultipart(context.Context, string, string, string) (string, error) {
	return "", domain.ErrStorageUnavailable
}
func (f *fakeBlob) PresignUploadPart(context.Context, string, string, string, int32, time.Duration) (string, error) {
	return "", domain.ErrStorageUnavailable
}
func (f *fakeBlob) ListParts(context.Context, string, string, string) ([]domain.UploadedPart, error) {
	return nil, domain.ErrStorageUnavailable
}
func (f *fakeBlob) CompleteMultipart(context.Context, string, string, string, []domain.CompletedPart) (domain.BlobInfo, error) {
	return domain.BlobInfo{}, domain.ErrStorageUnavailable
}
func (f *fakeBlob) AbortMultipart(context.Context, string, string, string) error { return nil }

var _ domain.BlobStore = (*fakeBlob)(nil)
