// Package observability 暴露机器人网关隧道运行指标。
package observability

import (
	"strconv"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/pkg/metrics"
)

// TunnelMetrics 隧道进程的运行态指标。
type TunnelMetrics struct {
	listening prometheus.Gauge
	sessions  prometheus.Gauge
	hello     *prometheus.CounterVec
	manifests *prometheus.CounterVec
	pings     prometheus.Counter
	inbound   *prometheus.CounterVec
	telemetry *prometheus.CounterVec
	dropped   *prometheus.CounterVec
	registry  *app.TunnelSessionRegistry
}

// RegisterTunnel 注册隧道监听就绪、在线会话数与协议处置计数。
//
// sessions 非 nil 时，SetSessionsFrom 可按注册表刷新 gauge；listening
// 由宿主在 Listen 成功 / Serve 退出时置 1/0。
func RegisterTunnel(met *metrics.Metrics, sessions *app.TunnelSessionRegistry) (*TunnelMetrics, error) {
	if met == nil {
		return nil, nil
	}
	listening := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "robotgateway_tunnel_listening",
		Help: "1 when the robot mTLS tunnel listener is accepting connections",
	})
	sessionsGauge := prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "robotgateway_tunnel_sessions",
		Help: "Number of currently connected robot tunnel sessions",
	})
	hello := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_hello_total",
		Help: "Tunnel logins by device-declared profile and whether firmware_version is parseable",
	}, []string{"profile", "firmware_known"})
	manifests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_manifest_total",
		Help: "Capability manifest handling outcome (granted/empty/rejected)",
	}, []string{"result"})
	pings := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_ping_total",
		Help: "Inbound ping frames answered with pong",
	})
	inbound := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_inbound_op_total",
		Help: "Inbound frames by op and disposition (ok/ignored/rejected/unsupported)",
	}, []string{"op", "result"})
	telemetry := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_telemetry_total",
		Help: "Telemetry samples stored in the in-process latest-value cache",
	}, []string{"topic"})
	dropped := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_telemetry_dropped_total",
		Help: "Telemetry samples dropped, by reason (unsubscribed/no_session/cache_evicted/malformed)",
	}, []string{"reason"})
	for _, collector := range []prometheus.Collector{listening, sessionsGauge, hello, manifests, pings, inbound, telemetry, dropped} {
		if err := met.Register(collector); err != nil {
			return nil, err
		}
	}
	return &TunnelMetrics{
		listening: listening, sessions: sessionsGauge,
		hello: hello, manifests: manifests, pings: pings, inbound: inbound,
		telemetry: telemetry, dropped: dropped,
		registry: sessions,
	}, nil
}

// SetListening 更新监听就绪 gauge（1=就绪，0=未监听）。
func (m *TunnelMetrics) SetListening(ready bool) {
	if m == nil || m.listening == nil {
		return
	}
	if ready {
		m.listening.Set(1)
		return
	}
	m.listening.Set(0)
}

// RefreshSessions 按会话注册表刷新在线会话数。
func (m *TunnelMetrics) RefreshSessions() {
	if m == nil || m.sessions == nil {
		return
	}
	if m.registry == nil {
		m.sessions.Set(0)
		return
	}
	m.sessions.Set(float64(len(m.registry.List())))
}

// ObserveHello 记录一次登录及其版本可识别性。
func (m *TunnelMetrics) ObserveHello(firmwareKnown bool, profile string) {
	if m == nil || m.hello == nil {
		return
	}
	m.hello.WithLabelValues(profile, strconv.FormatBool(firmwareKnown)).Inc()
}

// ObserveManifest 记录一次清单装载结果。
func (m *TunnelMetrics) ObserveManifest(result string) {
	if m == nil || m.manifests == nil {
		return
	}
	m.manifests.WithLabelValues(result).Inc()
}

// ObservePing 记录一次心跳应答。
func (m *TunnelMetrics) ObservePing() {
	if m == nil || m.pings == nil {
		return
	}
	m.pings.Inc()
}

// ObserveTelemetry 记录一条已落缓存的遥测。
func (m *TunnelMetrics) ObserveTelemetry(topic string) {
	if m == nil || m.telemetry == nil {
		return
	}
	m.telemetry.WithLabelValues(topic).Inc()
}

// ObserveTelemetryDropped 记录一条被丢弃的遥测。
func (m *TunnelMetrics) ObserveTelemetryDropped(reason string) {
	if m == nil || m.dropped == nil {
		return
	}
	m.dropped.WithLabelValues(reason).Inc()
}

// ObserveInboundOp 记录一次入站帧处置结果。
func (m *TunnelMetrics) ObserveInboundOp(op, result string) {
	if m == nil || m.inbound == nil {
		return
	}
	m.inbound.WithLabelValues(op, result).Inc()
}
