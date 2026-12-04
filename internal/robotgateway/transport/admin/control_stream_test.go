package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

type streamActionStub struct {
	mu        sync.Mutex
	published []string
}

func (s *streamActionStub) CallService(context.Context, string, string, []byte, string) error {
	return nil
}

func (s *streamActionStub) Publish(_ context.Context, robotID, topic string, msg []byte, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.published = append(s.published, robotID+"|"+topic+"|"+string(msg))
	return nil
}

func (s *streamActionStub) topics() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.published))
	copy(out, s.published)
	return out
}

type streamMonitorStub struct {
	session TunnelSessionSnapshot
	err     error
}

func (s streamMonitorStub) Session(context.Context, string) (TunnelSessionSnapshot, error) {
	return s.session, s.err
}

func newStreamHandler(t *testing.T, actions *streamActionStub, monitor TunnelSessionReader) *Handler {
	t.Helper()
	devices := &stubDevices{devices: map[string]domain.Device{}}
	device, err := domain.NewDevice(1, "robot-1", "t-1", strings.Repeat("ab", 32), "rk3588", time.Unix(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	devices.devices["robot-1"] = device
	h, err := NewHandler(HandlerOptions{
		Devices: devices,
		Keys:    &stubKeys{staged: map[string]string{}},
		Audit:   &recordingAudit{},
		IDs:     &countingIDs{},
		Service: "admin-api",
		Monitor: monitor,
		Actions: actions,
		Now:     func() time.Time { return time.Unix(100, 0).UTC() },
	})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestControlStreamPublishesTwistAndZerosOnClose(t *testing.T) {
	actions := &streamActionStub{}
	handler := newStreamHandler(t, actions, streamMonitorStub{
		session: TunnelSessionSnapshot{
			Connected: true, KeysReady: true, Routable: true,
			GrantedScopes: []string{string(domain.ScopeMotionCommand)},
		},
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{
			SubjectID: "user-1", Channel: auth.ChannelAdmin,
		}))
		r.SetPathValue("robot_id", "robot-1")
		handler.ControlStream(w, r)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	var hello controlStreamServerMsg
	if err := wsjson.Read(ctx, conn, &hello); err != nil || !hello.OK {
		t.Fatalf("hello=%+v err=%v", hello, err)
	}
	if err := wsjson.Write(ctx, conn, controlStreamTwist{
		Linear:  &controlStreamVec3{X: 0.2},
		Angular: &controlStreamVec3{Z: 0.1},
	}); err != nil {
		t.Fatalf("write twist: %v", err)
	}
	// Allow publish to land before close.
	time.Sleep(50 * time.Millisecond)
	_ = conn.Close(websocket.StatusNormalClosure, "")
	time.Sleep(50 * time.Millisecond)

	pubs := actions.topics()
	if len(pubs) < 2 {
		t.Fatalf("expected twist + zero, got %v", pubs)
	}
	if !strings.Contains(pubs[0], "/cmd_vel_limited") || !strings.Contains(pubs[0], `"x":0.2`) {
		t.Fatalf("first publish=%s", pubs[0])
	}
	last := pubs[len(pubs)-1]
	if !strings.Contains(last, `"x":0`) || !strings.Contains(last, "/cmd_vel_limited") {
		t.Fatalf("last publish should be zero twist: %s", last)
	}
}

func TestControlStreamRejectsDisabledDevice(t *testing.T) {
	actions := &streamActionStub{}
	handler := newStreamHandler(t, actions, streamMonitorStub{
		session: TunnelSessionSnapshot{
			Connected: true, KeysReady: true, Routable: true,
			GrantedScopes: []string{string(domain.ScopeMotionCommand)},
		},
	})
	device := handler.devices.(*stubDevices).devices["robot-1"]
	device.Status = domain.DeviceDisabled
	handler.devices.(*stubDevices).devices["robot-1"] = device

	rec := httptest.NewRecorder()
	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/stream", http.NoBody), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	handler.ControlStream(rec, req)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestControlStreamRequiresMotionScope(t *testing.T) {
	actions := &streamActionStub{}
	handler := newStreamHandler(t, actions, streamMonitorStub{
		session: TunnelSessionSnapshot{
			Connected: true, KeysReady: true, Routable: true,
			GrantedScopes: []string{string(domain.ScopeStateRead)},
		},
	})
	rec := httptest.NewRecorder()
	req := withPrincipal(httptest.NewRequest(http.MethodGet, "/admin/v1/robots/robot-1/control/stream", http.NoBody), auth.ChannelAdmin)
	req.SetPathValue("robot_id", "robot-1")
	handler.ControlStream(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}
