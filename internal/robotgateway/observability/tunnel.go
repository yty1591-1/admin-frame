// Package observability 暴露机器人网关隧道运行指标。
package observability

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/pkg/metrics"
)

// TunnelMetrics 隧道进程的运行态指标。
type TunnelMetrics struct {
	listening prometheus.Gauge
	sessions  prometheus.Gauge
	registry  *app.TunnelSessionRegistry
}

// RegisterTunnel 注册隧道监听就绪与在线会话数指标。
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
	if err := met.Register(listening); err != nil {
		return nil, err
	}
	if err := met.Register(sessionsGauge); err != nil {
		return nil, err
	}
	return &TunnelMetrics{listening: listening, sessions: sessionsGauge, registry: sessions}, nil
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
