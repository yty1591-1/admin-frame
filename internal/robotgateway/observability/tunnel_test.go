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

func TestAffinityMetricOutcomes(t *testing.T) {
	met, err := pkgmetrics.New(pkgmetrics.Options{Service: "robot-tunnel", Channel: "internal", Env: "test"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := RegisterTunnel(met, app.NewTunnelSessionRegistry())
	if err != nil {
		t.Fatal(err)
	}
	for _, result := range []string{"hit", "miss", "stale", "error"} {
		m.ObserveAffinityLookup(result)
		if got := testutil.ToFloat64(m.affinityLookup.WithLabelValues(result)); got != 1 {
			t.Fatalf("%s=%v", result, got)
		}
	}
	m.ObserveAffinityWriteFailure()
	if testutil.ToFloat64(m.affinityWrite) != 1 {
		t.Fatal("写失败未计数")
	}
	client, err := RegisterAffinityClient(met)
	if err != nil {
		t.Fatal(err)
	}
	client.ObserveAffinityPodUnreachable()
	if testutil.ToFloat64(client.podUnreachable) != 1 {
		t.Fatal("不可达未计数")
	}
}

// 台账 gauge 只反映本进程内存台账，未知版本归入 unknown 档。
func TestRefreshLedgerLabels(t *testing.T) {
	met, err := pkgmetrics.New(pkgmetrics.Options{Service: "robot-tunnel", Channel: "internal", Env: "test"})
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	tunnelMet, err := RegisterTunnel(met, app.NewTunnelSessionRegistry())
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	tunnelMet.RefreshLedger([]app.FirmwareRecord{
		{RobotID: "robot-1", FirmwareVersion: "0.1.0", FirmwareKnown: true, ROSProfile: "rk3588", ProfileKnown: true},
		{RobotID: "robot-2", FirmwareVersion: "0.1.0", FirmwareKnown: true, ROSProfile: "rk3588", ProfileKnown: true},
		{RobotID: "robot-3"},
	})
	if got := testutil.ToFloat64(tunnelMet.ledger.WithLabelValues("rk3588", "0.1.0")); got != 2 {
		t.Fatalf("rk3588/0.1.0 应为 2，实际 %v", got)
	}
	if got := testutil.ToFloat64(tunnelMet.ledger.WithLabelValues("unknown", "unknown")); got != 1 {
		t.Fatalf("未知版本应归入 unknown，实际 %v", got)
	}
	// 空刷新后 gauge 必须清空，否则灰度观察会看到已经离线的旧版本。
	tunnelMet.RefreshLedger(nil)
	if got := testutil.ToFloat64(tunnelMet.ledger.WithLabelValues("rk3588", "0.1.0")); got != 0 {
		t.Fatalf("刷新后应清零，实际 %v", got)
	}
}

// 亲和指标：查询四态标签齐全，写失败计数可读（ADR-0023 §8）。
func TestAffinityMetrics(t *testing.T) {
	met, err := pkgmetrics.New(pkgmetrics.Options{Service: "robot-tunnel", Channel: "internal", Env: "test"})
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	tunnelMet, err := RegisterTunnel(met, app.NewTunnelSessionRegistry())
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	for _, result := range []string{"hit", "miss", "stale", "error"} {
		tunnelMet.ObserveAffinityLookup(result)
	}
	tunnelMet.ObserveAffinityWriteFailure()
	if got := testutil.ToFloat64(tunnelMet.affinityLookup.WithLabelValues("stale")); got != 1 {
		t.Fatalf("stale 应为 1，实际 %v", got)
	}
	if got := testutil.ToFloat64(tunnelMet.affinityWrite); got != 1 {
		t.Fatalf("写失败应为 1，实际 %v", got)
	}

	clientMet, err := RegisterAffinityClient(met)
	if err != nil {
		t.Fatalf("client register: %v", err)
	}
	clientMet.ObserveAffinityPodUnreachable()
	if got := testutil.ToFloat64(clientMet.podUnreachable); got != 1 {
		t.Fatalf("pod 不可达应为 1，实际 %v", got)
	}
	// nil 接收者必须安全：未配置指标时业务照常跑。
	var nilMetrics *AffinityClientMetrics
	nilMetrics.ObserveAffinityPodUnreachable()
	var nilTunnel *TunnelMetrics
	nilTunnel.ObserveAffinityLookup("hit")
	nilTunnel.ObserveAffinityWriteFailure()
}
