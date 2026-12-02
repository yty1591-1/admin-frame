package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// stubDispatcher 记录下发调用并可按需注入错误。
type stubDispatcher struct {
	revoked     []string
	provisioned []string
	err         error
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

func newHandlerWithDispatcher(t *testing.T, dispatcher TunnelKeyDispatcher) (*Handler, *stubKeys, *recordingAudit) {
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
	return handler, keys, recorder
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

// 配置了隧道时：库侧吊销成功后必须下发，响应标记 sent。
func TestRevokeKeysDispatchesToTunnel(t *testing.T) {
	dispatcher := &stubDispatcher{}
	handler, keys, recorder := newHandlerWithDispatcher(t, dispatcher)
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
	handler, keys, _ := newHandlerWithDispatcher(t, dispatcher)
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
	handler, _, _ := newHandlerWithDispatcher(t, nil)
	rec, body := revokeRequest(t, handler)
	if rec.Code != http.StatusOK || body.TunnelDispatch != "unconfigured" {
		t.Fatalf("status=%d dispatch=%q", rec.Code, body.TunnelDispatch)
	}
}

// 下发失败（非离线）：库侧保持吊销，响应标记 failed。
func TestRevokeKeysMarksDispatchFailure(t *testing.T) {
	dispatcher := &stubDispatcher{err: errors.New("boom")}
	handler, keys, recorder := newHandlerWithDispatcher(t, dispatcher)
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

func TestRevokeKeysTreatsClientUnavailableAsOffline(t *testing.T) {
	handler, keys, _ := newHandlerWithDispatcher(t, unavailableStub{})
	rec, body := revokeRequest(t, handler)
	if rec.Code != http.StatusOK || !keys.revoked {
		t.Fatalf("库侧吊销应成功: status=%d", rec.Code)
	}
	if body.TunnelDispatch != "offline" {
		t.Fatalf("客户端报设备离线应标记 offline，实际 %q", body.TunnelDispatch)
	}
}
