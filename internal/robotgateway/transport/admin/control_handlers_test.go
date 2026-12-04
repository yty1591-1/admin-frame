package admin

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// 可读测试向量，避免十六进制字面量触发 gitleaks generic-api-key。
const testControlIdempotencyKey = "idempotency-test-key-01"

type stubTunnelSessionReader struct {
	snapshot TunnelSessionSnapshot
	err      error
	called   bool
}

func (s *stubTunnelSessionReader) Session(context.Context, string) (TunnelSessionSnapshot, error) {
	s.called = true
	return s.snapshot, s.err
}

type stubTelemetryReader struct {
	topics   []string
	owner    string
	owners   []string
	released bool
}

type stubControlActionDispatcher struct {
	robotID string
	service string
	topic   string
	args    []byte
	key     string
	err     error
	calls   int
}

func (s *stubControlActionDispatcher) CallService(_ context.Context, robotID, service string, args []byte, key string) error {
	s.calls++
	s.robotID, s.service, s.args, s.key = robotID, service, append([]byte(nil), args...), key
	return s.err
}

func (s *stubControlActionDispatcher) Publish(_ context.Context, robotID, topic string, msg []byte, key string) error {
	s.calls++
	s.robotID, s.topic, s.args, s.key = robotID, topic, append([]byte(nil), msg...), key
	return s.err
}

func (s *stubTelemetryReader) Telemetry(_ context.Context, _, owner string, topics []string) ([]TelemetrySnapshot, error) {
	s.owner = owner
	s.owners = append(s.owners, owner)
	s.topics = append([]string(nil), topics...)
	return []TelemetrySnapshot{{Topic: topics[0], Message: []byte(`{"data":42}`), ReceivedAgeMs: 50}}, nil
}

func (s *stubTelemetryReader) ReleaseTelemetry(_ context.Context, _, owner string, topics []string) error {
	s.owner = owner
	s.topics = append([]string(nil), topics...)
	s.released = true
	return nil
}

func TestControlSessionReturnsTunnelState(t *testing.T) {
	h, devices, _, _ := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	monitor := &stubTunnelSessionReader{snapshot: TunnelSessionSnapshot{
		Connected: true, KeysReady: true, Routable: true,
		GrantedScopes: []string{"state.subscribe", "nav.mission"},
		UpdatedAt:     time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC),
	}}
	h.monitor = monitor
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/session", http.NoBody)
	req.SetPathValue("robot_id", "robot-1")
	h.ControlSession(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !monitor.called {
		t.Fatal("expected tunnel session lookup")
	}
	for _, want := range []string{`"availability":"ready"`, `"keys_ready":true`, `"nav.mission"`} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("response %q missing %q", rec.Body.String(), want)
		}
	}
}

func TestControlSessionDistinguishesOfflineAndDisabled(t *testing.T) {
	for _, test := range []struct {
		name       string
		status     domain.DeviceStatus
		monitorErr error
		want       string
		callTunnel bool
	}{
		{name: "offline", status: domain.DeviceActive, monitorErr: app.ErrSessionUnavailable, want: `"availability":"offline"`, callTunnel: true},
		{name: "disabled", status: domain.DeviceDisabled, want: `"availability":"disabled"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			h, devices, _, _ := newTestHandler(t)
			device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
			if err != nil {
				t.Fatal(err)
			}
			device.Status = test.status
			devices.devices[device.RobotID] = device
			monitor := &stubTunnelSessionReader{err: test.monitorErr}
			h.monitor = monitor
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/session", http.NoBody)
			req.SetPathValue("robot_id", "robot-1")
			h.ControlSession(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), test.want) {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
			if monitor.called != test.callTunnel {
				t.Fatalf("monitor called=%t want %t", monitor.called, test.callTunnel)
			}
		})
	}
}

func TestControlSessionHidesTunnelDependencyFailure(t *testing.T) {
	h, devices, _, _ := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	h.monitor = &stubTunnelSessionReader{err: errors.New("internal endpoint unavailable")}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/session", http.NoBody)
	req.SetPathValue("robot_id", "robot-1")
	h.ControlSession(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestControlTelemetryRequiresManifestTopicAndUsesOpaqueOwner(t *testing.T) {
	h, devices, _, _ := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	h.monitor = &stubTunnelSessionReader{snapshot: TunnelSessionSnapshot{
		Connected: true, KeysReady: true, Routable: true,
		GrantedScopes: []string{"state.subscribe"}, ReadTopics: []string{"/battery_state"},
	}}
	telemetry := &stubTelemetryReader{}
	h.telemetry = telemetry
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/telemetry?topics="+url.QueryEscape("/battery_state")+"&lease_id="+strings.Repeat("a", 32), http.NoBody)
	req.SetPathValue("robot_id", "robot-1")
	req = withPrincipal(req, auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	h.ControlTelemetry(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(telemetry.topics) != 1 || telemetry.topics[0] != "/battery_state" {
		t.Fatalf("topics=%v", telemetry.topics)
	}
	if telemetry.owner == "" || telemetry.owner == "admin-1" {
		t.Fatalf("owner must be opaque, got %q", telemetry.owner)
	}
	if !strings.Contains(rec.Body.String(), `"received_age_ms":50`) {
		t.Fatalf("missing sample metadata: %s", rec.Body.String())
	}
	secondReq := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/telemetry?topics="+url.QueryEscape("/battery_state")+"&lease_id="+strings.Repeat("b", 32), http.NoBody)
	secondReq.SetPathValue("robot_id", "robot-1")
	secondReq = withPrincipal(secondReq, auth.ChannelAdmin)
	h.ControlTelemetry(httptest.NewRecorder(), secondReq)
	if len(telemetry.owners) != 2 || telemetry.owners[0] == telemetry.owners[1] {
		t.Fatalf("distinct page lease IDs should have distinct owners: %v", telemetry.owners)
	}
}

func TestControlTelemetryRejectsTopicOutsideManifest(t *testing.T) {
	h, devices, _, _ := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	h.monitor = &stubTunnelSessionReader{snapshot: TunnelSessionSnapshot{
		Connected: true, KeysReady: true, Routable: true,
		GrantedScopes: []string{"state.subscribe"}, ReadTopics: []string{"/battery_state"},
	}}
	telemetry := &stubTelemetryReader{}
	h.telemetry = telemetry
	req := httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/telemetry?topics="+url.QueryEscape("/arbitrary_topic")+"&lease_id="+strings.Repeat("a", 32), http.NoBody)
	req.SetPathValue("robot_id", "robot-1")
	req = withPrincipal(req, auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	h.ControlTelemetry(rec, req)
	if rec.Code != http.StatusBadRequest || len(telemetry.topics) != 0 {
		t.Fatalf("status=%d body=%s topics=%v", rec.Code, rec.Body.String(), telemetry.topics)
	}
}

func TestControlTelemetryReleaseUsesCurrentOwner(t *testing.T) {
	h, _, _, _ := newTestHandler(t)
	telemetry := &stubTelemetryReader{}
	h.telemetry = telemetry
	req := httptest.NewRequest(http.MethodDelete, "/admin/v1/robots/robot-1/control/telemetry?topics="+url.QueryEscape("/battery_state")+"&lease_id="+strings.Repeat("a", 32), http.NoBody)
	req.SetPathValue("robot_id", "robot-1")
	req = withPrincipal(req, auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	h.ReleaseControlTelemetry(rec, req)
	if rec.Code != http.StatusOK || !telemetry.released || telemetry.owner == "" {
		t.Fatalf("status=%d body=%s telemetry=%+v", rec.Code, rec.Body.String(), telemetry)
	}
}

func TestControlActionMapsFixedServiceAndAuditsReason(t *testing.T) {
	h, devices, _, recorder := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	actions := &stubControlActionDispatcher{}
	h.actions = actions
	h.monitor = &stubTunnelSessionReader{snapshot: TunnelSessionSnapshot{
		Connected: true, KeysReady: true, Routable: true, GrantedScopes: []string{"nav.mission"},
	}}
	req := httptest.NewRequest(http.MethodPost, "/admin/v1/robots/robot-1/control/actions",
		strings.NewReader(`{"action":"navigation.pause","reason":"pause for site check"}`))
	req.SetPathValue("robot_id", "robot-1")
	req.Header.Set("Idempotency-Key", testControlIdempotencyKey)
	req = withPrincipal(req, auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	h.ControlAction(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if actions.calls != 1 || actions.robotID != "robot-1" || actions.service != "/navigation/mission/pause" || string(actions.args) != `{}` || actions.key != testControlIdempotencyKey {
		t.Fatalf("action dispatch=%+v", actions)
	}
	if len(recorder.events) != 1 || recorder.events[0].Action != "robot.control.action" || recorder.events[0].Reason != "pause for site check" || recorder.events[0].Outcome != audit.OutcomeSuccess {
		t.Fatalf("audit events=%+v", recorder.events)
	}
}

func TestControlActionRejectsUnknownActionAndMissingIdempotencyKey(t *testing.T) {
	h, devices, _, _ := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	actions := &stubControlActionDispatcher{}
	h.actions = actions
	for _, test := range []struct {
		name string
		body string
		key  string
	}{
		{name: "unknown action", body: `{"action":"/arbitrary/service","reason":"site test"}`, key: testControlIdempotencyKey},
		{name: "missing idempotency", body: `{"action":"motion.stop","reason":"site test"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/admin/v1/robots/robot-1/control/actions", strings.NewReader(test.body))
			req.SetPathValue("robot_id", "robot-1")
			if test.key != "" {
				req.Header.Set("Idempotency-Key", test.key)
			}
			rec := httptest.NewRecorder()
			h.ControlAction(rec, req)
			if rec.Code != http.StatusBadRequest || actions.calls != 0 {
				t.Fatalf("status=%d calls=%d body=%s", rec.Code, actions.calls, rec.Body.String())
			}
		})
	}
}

func TestControlActionAuditsDeviceFailure(t *testing.T) {
	h, devices, _, recorder := newTestHandler(t)
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices[device.RobotID] = device
	h.actions = &stubControlActionDispatcher{err: errors.New("device rejected")}
	h.monitor = &stubTunnelSessionReader{snapshot: TunnelSessionSnapshot{
		Connected: true, KeysReady: true, Routable: true, GrantedScopes: []string{"motion.command"},
	}}
	req := httptest.NewRequest(http.MethodPost, "/admin/v1/robots/robot-1/control/actions",
		strings.NewReader(`{"action":"motion.stop","reason":"operator stop"}`))
	req.SetPathValue("robot_id", "robot-1")
	req.Header.Set("Idempotency-Key", testControlIdempotencyKey)
	req = withPrincipal(req, auth.ChannelAdmin)
	rec := httptest.NewRecorder()
	h.ControlAction(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(recorder.events) != 1 || recorder.events[0].Outcome != audit.OutcomeFailure {
		t.Fatalf("audit events=%+v", recorder.events)
	}
}
