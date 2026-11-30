package observability

import (
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	pkgmetrics "github.com/admin-frame/admin-frame/pkg/metrics"
)

func TestRegisterTunnelMetrics(t *testing.T) {
	met, err := pkgmetrics.New(pkgmetrics.Options{Service: "robot-tunnel", Channel: "internal", Env: "test"})
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	sessions := app.NewTunnelSessionRegistry()
	tm, err := RegisterTunnel(met, sessions)
	if err != nil {
		t.Fatalf("RegisterTunnel: %v", err)
	}
	tm.SetListening(true)
	if got := testutil.ToFloat64(tm.listening); got != 1 {
		t.Fatalf("listening = %v, want 1", got)
	}
	sessions.Connected("robot-1")
	tm.RefreshSessions()
	if got := testutil.ToFloat64(tm.sessions); got != 1 {
		t.Fatalf("sessions = %v, want 1", got)
	}
	body, err := met.Gatherer().Gather()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, mf := range body {
		names = append(names, mf.GetName())
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, "robotgateway_tunnel_listening") ||
		!strings.Contains(joined, "robotgateway_tunnel_sessions") {
		t.Fatalf("metrics missing tunnel gauges: %s", joined)
	}
}
