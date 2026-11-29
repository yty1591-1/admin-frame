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
	devices    map[string]domain.Device
	listTotal  int
	statusCode error
}

func (s *stubDevices) Register(_ context.Context, in app.DeviceRegistration) (domain.Device, error) {
	if _, exists := s.devices[in.RobotID]; exists {
		return domain.Device{}, domain.ErrDeviceConflict
	}
	device, err := domain.NewDevice(1, in.RobotID, in.TenantID, in.CertificateFingerprint, in.Profile, time.Unix(1, 0))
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

func (s *stubDevices) List(context.Context, app.DeviceListQuery) ([]domain.Device, int, error) {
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
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/devices/missing", nil)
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
	req := withPrincipal(httptest.NewRequest(http.MethodDelete, "/admin/v1/robots/robot-1/keys", nil), auth.ChannelAdmin)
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

func TestListRejectsInvalidLimit(t *testing.T) {
	handler, _, _, _ := newTestHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/devices?limit=abc", nil)
	rec := httptest.NewRecorder()
	handler.List(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
