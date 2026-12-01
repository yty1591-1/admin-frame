package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

type stubVersions struct {
	entries    []domain.DeviceLedgerEntry
	buckets    []domain.DeviceLedgerBucket
	err        error
	lastFilter domain.DeviceLedgerFilter
}

func (s *stubVersions) Get(_ context.Context, robotID string) (domain.DeviceLedgerEntry, error) {
	if s.err != nil {
		return domain.DeviceLedgerEntry{}, s.err
	}
	for _, entry := range s.entries {
		if entry.RobotID == robotID {
			return entry, nil
		}
	}
	return domain.DeviceLedgerEntry{}, domain.ErrLedgerEntryNotFound
}

func (s *stubVersions) List(_ context.Context, filter domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error) {
	s.lastFilter = filter
	if s.err != nil {
		return nil, 0, s.err
	}
	return s.entries, len(s.entries), nil
}

func (s *stubVersions) Distribution(context.Context) ([]domain.DeviceLedgerBucket, error) {
	if s.err != nil {
		return nil, s.err
	}
	return s.buckets, nil
}

func newVersionHandler(t *testing.T, versions DeviceLedgerService) *Handler {
	t.Helper()
	handler, err := NewHandler(HandlerOptions{
		Devices:  &stubDevices{devices: map[string]domain.Device{}},
		Keys:     &stubKeys{staged: map[string]string{}},
		Audit:    &recordingAudit{},
		IDs:      &countingIDs{},
		Service:  "admin-api",
		Versions: versions,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler
}

//nolint:gocritic // unnamedResult: 调用点按 (rec, body) 位置解构
func versionRequest(t *testing.T, handler *Handler, method, target string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	req := withPrincipal(httptest.NewRequest(method, target, http.NoBody), auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	switch target {
	case "/admin/v1/robots/versions":
		handler.ListVersions(rec, req)
	case "/admin/v1/robots/versions/summary":
		handler.VersionSummary(rec, req)
	default:
		req.SetPathValue("robot_id", "robot-1")
		handler.GetVersion(rec, req)
	}
	var body map[string]any
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
	}
	return rec, body
}

func sampleEntry() domain.DeviceLedgerEntry {
	return domain.DeviceLedgerEntry{
		RobotID: "robot-1", FirmwareVersion: "0.1.0", FirmwareKnown: true,
		ROSProfile: "rk3588", ProfileKnown: true, ROSDistro: "humble", DistroKnown: true,
		Issues: []string{}, ObservedAt: time.Date(2026, 12, 1, 2, 3, 4, 0, time.UTC),
	}
}

func TestGetVersionReturnsEntry(t *testing.T) {
	handler := newVersionHandler(t, &stubVersions{entries: []domain.DeviceLedgerEntry{sampleEntry()}})
	rec, body := versionRequest(t, handler, http.MethodGet, "/admin/v1/robots/devices/robot-1/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	data, _ := body["data"].(map[string]any)
	if data["firmware_version"] != "0.1.0" || data["ros_profile"] != "rk3588" || data["firmware_known"] != true {
		t.Fatalf("字段错误: %v", data)
	}
}

func TestGetVersionNotFound(t *testing.T) {
	handler := newVersionHandler(t, &stubVersions{})
	rec, body := versionRequest(t, handler, http.MethodGet, "/admin/v1/robots/devices/robot-404/version")
	if rec.Code != http.StatusNotFound {
		t.Fatalf("期望 404，实际 %d", rec.Code)
	}
	if body["code"] != float64(40400) {
		t.Fatalf("业务码应为 40400: %v", body["code"])
	}
}

func TestListVersionsPassesFilters(t *testing.T) {
	stub := &stubVersions{entries: []domain.DeviceLedgerEntry{sampleEntry()}}
	handler := newVersionHandler(t, stub)
	req := withPrincipal(httptest.NewRequest(http.MethodGet,
		"/admin/v1/robots/versions?ros_profile=rk3588&firmware_version=0.1.0&page=3&page_size=5", http.NoBody), auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	handler.ListVersions(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	// page=3 / page_size=5 → 仓储层 limit=5、offset=10。
	if stub.lastFilter.ROSProfile != "rk3588" || stub.lastFilter.FirmwareVersion != "0.1.0" ||
		stub.lastFilter.Limit != 5 || stub.lastFilter.Offset != 10 {
		t.Fatalf("过滤条件未透传: %+v", stub.lastFilter)
	}
}

func TestListVersionsRejectsInvalidPage(t *testing.T) {
	handler := newVersionHandler(t, &stubVersions{})
	for _, target := range []string{
		"/admin/v1/robots/versions?page=abc",
		"/admin/v1/robots/versions?page_size=101",
	} {
		req := withPrincipal(httptest.NewRequest(http.MethodGet, target, http.NoBody), auth.ChannelAdmin)
		rec := httptest.NewRecorder()
		handler.ListVersions(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: 应 400，实际 %d", target, rec.Code)
		}
	}
}

func TestVersionSummaryTotals(t *testing.T) {
	stub := &stubVersions{buckets: []domain.DeviceLedgerBucket{
		{ROSProfile: "rk3588", FirmwareVersion: "0.1.0", FirmwareKnown: true, Count: 7},
		{ROSProfile: "rk3588", FirmwareVersion: "", FirmwareKnown: false, Count: 2},
	}}
	handler := newVersionHandler(t, stub)
	rec, body := versionRequest(t, handler, http.MethodGet, "/admin/v1/robots/versions/summary")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	data, _ := body["data"].(map[string]any)
	if data["total"] != float64(9) {
		t.Fatalf("total 应为 9: %v", data["total"])
	}
	items, _ := data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("应有 2 档: %v", items)
	}
	second, _ := items[1].(map[string]any)
	if second["firmware_known"] != false {
		t.Fatalf("未知版本应标记 firmware_known=false: %v", second)
	}
}

func TestVersionSummaryMapsRepositoryError(t *testing.T) {
	handler := newVersionHandler(t, &stubVersions{err: errors.New("boom")})
	rec, _ := versionRequest(t, handler, http.MethodGet, "/admin/v1/robots/versions/summary")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("仓储错误应 500，实际 %d", rec.Code)
	}
}

// 未装配台账时不得注册版本路由，避免指向 nil 依赖。
func TestVersionRoutesRegisteredOnlyWhenAvailable(t *testing.T) {
	without := newVersionHandler(t, nil)
	rec := httptest.NewRecorder()
	NewRouter(without, nil, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/robots/versions", http.NoBody))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未装配台账时应 404，实际 %d", rec.Code)
	}

	with := newVersionHandler(t, &stubVersions{entries: []domain.DeviceLedgerEntry{sampleEntry()}})
	var hit bool
	authMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hit = true
			next.ServeHTTP(w, r)
		})
	}
	rec = httptest.NewRecorder()
	NewRouter(with, authMW, nil).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/v1/robots/versions", http.NoBody))
	if !hit || rec.Code != http.StatusOK {
		t.Fatalf("装配后路由应可达: hit=%v status=%d", hit, rec.Code)
	}
}
