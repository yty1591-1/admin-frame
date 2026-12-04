package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// stubDispatcher 记录下发调用并可按需注入错误。
type stubDispatcher struct {
	revoked      []string
	provisioned  []string
	disconnected []string
	err          error
	disconnect   string
}

func (s *stubDispatcher) RevokeKeys(_ context.Context, robotID string) error {
	if s.err != nil {
		return s.err
	}
	s.revoked = append(s.revoked, robotID)
	return nil
}

func (s *stubDispatcher) ProvisionKeys(_ context.Context, robotID string) error {
	if s.err != nil {
		return s.err
	}
	s.provisioned = append(s.provisioned, robotID)
	return nil
}

func (s *stubDispatcher) DisconnectSession(_ context.Context, robotID string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	s.disconnected = append(s.disconnected, robotID)
	if s.disconnect != "" {
		return s.disconnect, nil
	}
	return "sent", nil
}

func newHandlerWithDispatcher(t *testing.T, dispatcher TunnelKeyDispatcher) (*Handler, *stubDevices, *stubKeys, *recordingAudit) {
	t.Helper()
	devices := &stubDevices{devices: map[string]domain.Device{}}
	keys := &stubKeys{staged: map[string]string{}}
	recorder := &recordingAudit{}
	handler, err := NewHandler(HandlerOptions{
		Devices: devices, Keys: keys, Audit: recorder, IDs: &countingIDs{},
		Service: "admin-api", Tunnel: dispatcher,
	})
	if err != nil {
		t.Fatal(err)
	}
	return handler, devices, keys, recorder
}

func revokeRequest(t *testing.T, handler *Handler) (*httptest.ResponseRecorder, revokeKeysResponse) {
	t.Helper()
	req := withPrincipal(httptest.NewRequest(http.MethodDelete, "/admin/v1/robots/robot-1/keys", http.NoBody), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.RevokeKeys(rec, req)
	var body struct {
		Data revokeKeysResponse `json:"data"`
	}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是 JSON: %s", rec.Body.String())
		}
	}
	return rec, body.Data
}

func setStatusRequest(t *testing.T, handler *Handler, status string) (*httptest.ResponseRecorder, deviceStatusResponse) {
	t.Helper()
	req := withPrincipal(httptest.NewRequest(http.MethodPost, "/admin/v1/robots/devices/robot-1/status",
		strings.NewReader(`{"status":"`+status+`"}`)), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	rec := httptest.NewRecorder()
	handler.SetStatus(rec, req)
	var body struct {
		Data deviceStatusResponse `json:"data"`
	}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("响应不是 JSON: %s", rec.Body.String())
		}
	}
	return rec, body.Data
}

func seedDevice(t *testing.T, devices *stubDevices) {
	t.Helper()
	device, err := domain.NewDevice(1, "robot-1", "t-1", testFingerprint, "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices["robot-1"] = device
}

// 配置了隧道时：库侧吊销成功后必须下发，响应标记 sent。
func TestRevokeKeysDispatchesToTunnel(t *testing.T) {
	dispatcher := &stubDispatcher{}
	handler, _, keys, recorder := newHandlerWithDispatcher(t, dispatcher)
	rec, body := revokeRequest(t, handler)

	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !keys.revoked {
		t.Fatal("库侧应吊销")
	}
	if len(dispatcher.revoked) != 1 || dispatcher.revoked[0] != "robot-1" {
		t.Fatalf("应向隧道下发一次，实际 %v", dispatcher.revoked)
	}
	if body.TunnelDispatch != "sent" {
		t.Fatalf("dispatch=%q，期望 sent", body.TunnelDispatch)
	}
	if len(recorder.events) != 1 || recorder.events[0].Attrs["tunnel_dispatch"] != "sent" {
		t.Fatalf("审计应记录下发结果: %+v", recorder.events)
	}
}

// 设备离线：库侧吊销仍成功，响应标记 offline，不判整条请求失败。
func TestRevokeKeysMarksOfflineDevice(t *testing.T) {
	dispatcher := &stubDispatcher{err: app.ErrSessionUnavailable}
	handler, _, keys, _ := newHandlerWithDispatcher(t, dispatcher)
	rec, body := revokeRequest(t, handler)

	if rec.Code != http.StatusOK {
		t.Fatalf("设备离线不应让吊销失败: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if !keys.revoked {
		t.Fatal("库侧仍应吊销")
	}
	if body.TunnelDispatch != "offline" {
		t.Fatalf("dispatch=%q，期望 offline", body.TunnelDispatch)
	}
}

// 未配置隧道：下发结果标记 unconfigured，而不是假装成功。
func TestRevokeKeysWithoutTunnelIsMarked(t *testing.T) {
	handler, _, _, _ := newHandlerWithDispatcher(t, nil)
	rec, body := revokeRequest(t, handler)
	if rec.Code != http.StatusOK || body.TunnelDispatch != "unconfigured" {
		t.Fatalf("status=%d dispatch=%q", rec.Code, body.TunnelDispatch)
	}
}

// 下发失败（非离线）：库侧保持吊销，响应标记 failed。
func TestRevokeKeysMarksDispatchFailure(t *testing.T) {
	dispatcher := &stubDispatcher{err: errors.New("boom")}
	handler, _, keys, recorder := newHandlerWithDispatcher(t, dispatcher)
	rec, body := revokeRequest(t, handler)

	if rec.Code != http.StatusOK || !keys.revoked {
		t.Fatalf("库侧吊销应成功: status=%d", rec.Code)
	}
	if body.TunnelDispatch != "failed" {
		t.Fatalf("dispatch=%q，期望 failed", body.TunnelDispatch)
	}
	if len(recorder.events) != 1 || recorder.events[0].Attrs["tunnel_dispatch"] != "failed" {
		t.Fatalf("审计应记录失败: %+v", recorder.events)
	}
}

// unavailableStub 模拟隧道客户端的「设备离线」错误（实现 SessionUnavailable 接口，
// 管理面不需要导入具体客户端包也能分类）。
type unavailableStub struct{}

func (unavailableStub) Error() string                               { return "client: session unavailable" }
func (unavailableStub) SessionUnavailable() bool                    { return true }
func (unavailableStub) RevokeKeys(context.Context, string) error    { return unavailableStub{} }
func (unavailableStub) ProvisionKeys(context.Context, string) error { return unavailableStub{} }
func (unavailableStub) DisconnectSession(context.Context, string) (string, error) {
	return "", unavailableStub{}
}

func TestRevokeKeysTreatsClientUnavailableAsOffline(t *testing.T) {
	handler, _, keys, _ := newHandlerWithDispatcher(t, unavailableStub{})
	rec, body := revokeRequest(t, handler)
	if rec.Code != http.StatusOK || !keys.revoked {
		t.Fatalf("库侧吊销应成功: status=%d", rec.Code)
	}
	if body.TunnelDispatch != "offline" {
		t.Fatalf("客户端报设备离线应标记 offline，实际 %q", body.TunnelDispatch)
	}
}

func TestSetStatusDispatchesDisconnect(t *testing.T) {
	dispatcher := &stubDispatcher{}
	handler, devices, _, recorder := newHandlerWithDispatcher(t, dispatcher)
	seedDevice(t, devices)

	rec, body := setStatusRequest(t, handler, "disabled")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if body.Status != "disabled" || body.TunnelDisconnect != "sent" {
		t.Fatalf("body=%+v", body)
	}
	if len(dispatcher.disconnected) != 1 || dispatcher.disconnected[0] != "robot-1" {
		t.Fatalf("disconnect calls=%v", dispatcher.disconnected)
	}
	if recorder.events[0].Attrs["tunnel_disconnect"] != "sent" {
		t.Fatalf("audit=%v", recorder.events[0].Attrs)
	}
}

func TestSetStatusDisconnectOffline(t *testing.T) {
	dispatcher := &stubDispatcher{disconnect: "offline"}
	handler, devices, _, _ := newHandlerWithDispatcher(t, dispatcher)
	seedDevice(t, devices)

	rec, body := setStatusRequest(t, handler, "disabled")
	if rec.Code != http.StatusOK || body.TunnelDisconnect != "offline" {
		t.Fatalf("status=%d disconnect=%q", rec.Code, body.TunnelDisconnect)
	}
}

func TestSetStatusDisconnectUnconfigured(t *testing.T) {
	handler, devices, _, _ := newHandlerWithDispatcher(t, nil)
	seedDevice(t, devices)

	rec, body := setStatusRequest(t, handler, "disabled")
	if rec.Code != http.StatusOK || body.TunnelDisconnect != "unconfigured" {
		t.Fatalf("status=%d disconnect=%q", rec.Code, body.TunnelDisconnect)
	}
}

func TestSetStatusActiveSkipsDisconnect(t *testing.T) {
	dispatcher := &stubDispatcher{}
	handler, devices, _, recorder := newHandlerWithDispatcher(t, dispatcher)
	seedDevice(t, devices)

	rec, body := setStatusRequest(t, handler, "active")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if body.TunnelDisconnect != "" {
		t.Fatalf("恢复启用不应附带 tunnel_disconnect: %q", body.TunnelDisconnect)
	}
	if len(dispatcher.disconnected) != 0 {
		t.Fatalf("不应踢线: %v", dispatcher.disconnected)
	}
	if _, ok := recorder.events[0].Attrs["tunnel_disconnect"]; ok {
		t.Fatalf("审计不应含 tunnel_disconnect: %v", recorder.events[0].Attrs)
	}
}
