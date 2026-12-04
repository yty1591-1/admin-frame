package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

const testFingerprint = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

type stubDevices struct {
	devices   map[string]domain.Device
	lastQuery app.DeviceListQuery
}

func (s *stubDevices) Register(_ context.Context, in app.DeviceRegistration) (domain.Device, error) {
	robotID := strings.TrimSpace(in.RobotID)
	if robotID == "" && strings.TrimSpace(in.ModelCode) != "" {
		code := strings.ToUpper(strings.TrimSpace(in.ModelCode))
		sn, err := domain.BuildSN(code, "2647", 1)
		if err != nil {
			return domain.Device{}, err
		}
		robotID = sn
	}
	profile := strings.TrimSpace(in.Profile)
	if profile == "" {
		profile = domain.DefaultDeviceProfile
	}
	if _, exists := s.devices[robotID]; exists {
		return domain.Device{}, domain.ErrDeviceConflict
	}
	device, err := domain.NewDevice(1, robotID, in.TenantID, in.CertificateFingerprint, profile, time.Unix(1, 0))
	if err != nil {
		return domain.Device{}, err
	}
	s.devices[device.RobotID] = device
	return device, nil
}

func (s *stubDevices) Get(_ context.Context, robotID string) (domain.Device, error) {
	device, ok := s.devices[robotID]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	return device, nil
}

func (s *stubDevices) List(_ context.Context, query app.DeviceListQuery) ([]domain.Device, int, error) {
	s.lastQuery = query
	out := make([]domain.Device, 0, len(s.devices))
	for _, d := range s.devices {
		out = append(out, d)
	}
	return out, len(out), nil
}

func (s *stubDevices) SetStatus(_ context.Context, robotID, status string) (domain.Device, error) {
	device, ok := s.devices[robotID]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	device.Status = domain.DeviceStatus(status)
	s.devices[robotID] = device
	return device, nil
}

func (s *stubDevices) ListModels(context.Context) ([]domain.DeviceModel, error) {
	return domain.BuiltinDeviceModels(), nil
}

type stubKeys struct {
	staged   map[string]string
	versions []domain.KeySetVersion
	revoked  bool
}

func (s *stubKeys) Stage(_ context.Context, robotID, version, jwks string) (domain.KeySet, error) {
	set, err := domain.NewKeySet(robotID, version, jwks, time.Unix(1, 0))
	if err != nil {
		return domain.KeySet{}, err
	}
	s.staged[robotID] = version
	return set, nil
}

func (s *stubKeys) Versions(_ context.Context, robotID string) ([]domain.KeySetVersion, error) {
	out := make([]domain.KeySetVersion, 0, len(s.versions))
	for _, v := range s.versions {
		if v.RobotID == robotID {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *stubKeys) RevokeAll(context.Context, string) error {
	s.revoked = true
	return nil
}

type recordingAudit struct{ events []audit.Event }

func (r *recordingAudit) Emit(_ context.Context, event audit.Event) error {
	r.events = append(r.events, event)
	return nil
}

type countingIDs struct{ n int }

func (c *countingIDs) NextString() (string, error) {
	c.n++
	return "audit-" + time.Unix(int64(c.n), 0).UTC().Format("150405"), nil
}

func newTestHandler(t *testing.T) (*Handler, *stubDevices, *stubKeys, *recordingAudit) {
	t.Helper()
	devices := &stubDevices{devices: map[string]domain.Device{}}
	keys := &stubKeys{staged: map[string]string{}}
	recorder := &recordingAudit{}
	handler, err := NewHandler(HandlerOptions{
		Devices: devices,
		Keys:    keys,
		Audit:   recorder,
		IDs:     &countingIDs{},
		Service: "admin-api",
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler, devices, keys, recorder
}

// withPrincipal 注入已鉴权主体；middleware 由 router 测试单独覆盖。
func withPrincipal(r *http.Request, channel auth.Channel) *http.Request {
	return r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{
		Channel: channel, SubjectID: "admin-1", MerchantID: "m-1",
	}))
}

func TestRegisterDeviceEmitsAudit(t *testing.T) {
	handler, _, _, recorder := newTestHandler(t)
	body := `{"robot_id":"robot-1","tenant_id":"t-1","certificate_fingerprint":"` + testFingerprint + `","profile":"rk3588"}`
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices", strings.NewReader(body)), auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	handler.Register(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != ActionDeviceRegister {
		t.Fatalf("audit events=%+v", recorder.events)
	}
	if recorder.events[0].ResourceID != "robot-1" || recorder.events[0].ActorID != "admin-1" {
		t.Fatalf("audit event=%+v", recorder.events[0])
	}
	// 审计里只能出现指纹摘要，绝不能出现证书或私钥。
	if recorder.events[0].Attrs["cert_sha256"] != testFingerprint {
		t.Fatalf("attrs=%v", recorder.events[0].Attrs)
	}
}

func TestRegisterDeviceByModelCodeEmitsAudit(t *testing.T) {
	handler, _, _, recorder := newTestHandler(t)
	body := `{"model_code":"Q21","tenant_id":"t-1"}`
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices", strings.NewReader(body)), auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	handler.Register(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "XSQ2126470000168") && !strings.Contains(rec.Body.String(), "XSQ21") {
		t.Fatalf("body missing allocated sn: %s", rec.Body.String())
	}
	if recorder.events[0].Attrs["model_code"] != "Q21" {
		t.Fatalf("attrs=%v", recorder.events[0].Attrs)
	}
}

func TestListModelsReturnsBuiltinCatalog(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/admin/v1/robots/models", http.NoBody), auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	handler.ListModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	for _, name := range []string{"四足导盲", "四足展示", "四足消防"} {
		if !strings.Contains(rec.Body.String(), name) {
			t.Fatalf("missing model %q in %s", name, rec.Body.String())
		}
	}
}

func TestRegisterDeviceRejectsUnknownField(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	body := `{"robot_id":"robot-1","tenant_id":"t-1","certificate_fingerprint":"` + testFingerprint + `","profile":"rk3588","extra":1}`
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices", strings.NewReader(body)), auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	handler.Register(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRegisterDeviceDuplicateMapsToConflict(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	body := `{"robot_id":"robot-1","tenant_id":"t-1","certificate_fingerprint":"` + testFingerprint + `","profile":"rk3588"}`
	for i := 0; i < 2; i++ {
		req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices", strings.NewReader(body)), auth.ChannelAdmin)
		rec := httptest.NewRecorder()
		handler.Register(rec, req)
		if i == 1 && rec.Code != http.StatusConflict {
			t.Fatalf("second register status=%d body=%s", rec.Code, rec.Body.String())
		}
	}
}

func TestGetDeviceNotFound(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/devices/missing", http.NoBody)
	req.SetPathValue("robot_id", "missing")
	rec := httptest.NewRecorder()
	handler.Get(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestSetStatusEmitsAudit(t *testing.T) {
	handler, devices, _, recorder := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "t-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices["robot-1"] = device

	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices/robot-1/status",
		strings.NewReader(`{"status":"disabled"}`)), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.SetStatus(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != ActionDeviceStatus {
		t.Fatalf("events=%+v", recorder.events)
	}
	if recorder.events[0].Attrs["status"] != "disabled" {
		t.Fatalf("attrs=%v", recorder.events[0].Attrs)
	}
}

func TestSetStatusRejectsUnknownStatus(t *testing.T) {
	handler, devices, _, _ := newTestHandler(t)
	device, _ := domain.NewDevice(1, "robot-1", "t-1", testFingerprint, "rk3588", time.Unix(1, 0))
	devices.devices["robot-1"] = device

	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices/robot-1/status",
		strings.NewReader(`{"status":"retired"}`)), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.SetStatus(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestStageKeysRejectsPrivateKeyMaterial(t *testing.T) {
	handler, devices, keys, _ := newTestHandler(t)
	device, _ := domain.NewDevice(1, "robot-1", "t-1", testFingerprint, "rk3588", time.Unix(1, 0))
	devices.devices["robot-1"] = device

	// 带 "d" 的 JWK 是私钥，必须被拒绝：下发私钥等于把验签信任根交给设备。
	jwks := `{"keys":[{"kid":"k1","kty":"EC","d":"secret"}]}`
	raw, _ := json.Marshal(stageKeysRequest{Version: "v1", JWKS: jwks})
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/robot-1/keys", strings.NewReader(string(raw))), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.StageKeys(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(keys.staged) != 0 {
		t.Fatalf("private JWKS must not be staged: %v", keys.staged)
	}
}

func TestStageKeysEmitsAuditWithoutJWKSBody(t *testing.T) {
	handler, devices, keys, recorder := newTestHandler(t)
	device, _ := domain.NewDevice(1, "robot-1", "t-1", testFingerprint, "rk3588", time.Unix(1, 0))
	devices.devices["robot-1"] = device

	jwks := `{"keys":[{"kid":"k1","kty":"EC"}]}`
	raw, _ := json.Marshal(stageKeysRequest{Version: "v1", JWKS: jwks})
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/robot-1/keys", strings.NewReader(string(raw))), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.StageKeys(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if keys.staged["robot-1"] != "v1" {
		t.Fatalf("staged=%v", keys.staged)
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != ActionKeysStage {
		t.Fatalf("events=%+v", recorder.events)
	}
	if _, ok := recorder.events[0].Attrs["jwks"]; ok {
		t.Fatal("JWKS 本体不得进入审计 attrs")
	}
}

func TestRevokeKeysEmitsAudit(t *testing.T) {
	handler, _, keys, recorder := newTestHandler(t)
	req := withPrincipal(httptest.NewRequest(http.MethodDelete, "/admin/v1/robots/robot-1/keys", http.NoBody), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.RevokeKeys(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !keys.revoked {
		t.Fatal("expected RevokeAll")
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != ActionKeysRevoke {
		t.Fatalf("events=%+v", recorder.events)
	}
}

func TestListRejectsInvalidPage(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	for _, target := range []string{
		"/admin/v1/robots/devices?page=abc",
		"/admin/v1/robots/devices?page=0",
		"/admin/v1/robots/devices?page_size=0",
		"/admin/v1/robots/devices?page_size=xyz",
	} {
		req := httptest.NewRequest(http.MethodGet, target, http.NoBody)
		rec := httptest.NewRecorder()
		handler.List(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%s", target, rec.Code, rec.Body.String())
		}
	}
}

// TestListRejectsOversizePageSize 守 API-05：page_size 上限 100，超限返回 40000 而不是夹紧。
//
// 夹紧会让调用方「以为这一页就是全部」，与它自己算的偏移不一致，表现成静默漏数据。
func TestListRejectsOversizePageSize(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/devices?page_size=101", http.NoBody)
	rec := httptest.NewRecorder()
	handler.List(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Code int `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Code != 40000 {
		t.Fatalf("code=%d, want 40000", body.Code)
	}
}

// TestListMapsPageToOffset 验证 1-based 页码换成 0-based 偏移，并原样回显分页字段。
func TestListMapsPageToOffset(t *testing.T) {
	handler, devices, _, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/devices?page=3&page_size=5", http.NoBody)
	rec := httptest.NewRecorder()
	handler.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if devices.lastQuery.Limit != 5 || devices.lastQuery.Offset != 10 {
		t.Fatalf("query=%+v, want limit=5 offset=10", devices.lastQuery)
	}
	var body struct {
		Data struct {
			Page     int `json:"page"`
			PageSize int `json:"page_size"`
			Total    int `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.Data.Page != 3 || body.Data.PageSize != 5 {
		t.Fatalf("echo page=%d size=%d, want 3/5", body.Data.Page, body.Data.PageSize)
	}
}

// TestListDefaultsToFirstPage 验证省略参数时按 page=1 / page_size=20 处理。
func TestListDefaultsToFirstPage(t *testing.T) {
	handler, devices, _, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/devices", http.NoBody)
	rec := httptest.NewRecorder()
	handler.List(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if devices.lastQuery.Limit != 20 || devices.lastQuery.Offset != 0 {
		t.Fatalf("query=%+v, want limit=20 offset=0", devices.lastQuery)
	}
}
