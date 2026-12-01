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
	ledger    *prometheus.GaugeVec
	// 会话亲和（ADR-0023）：查询分布与写入失败。
	affinityLookup *prometheus.CounterVec
	affinityWrite  prometheus.Counter
	registry       *app.TunnelSessionRegistry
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
	affinityLookup := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_affinity_lookup_total",
		Help: "Tunnel session registry lookups by result (hit/miss/stale/error)",
	}, []string{"result"})
	affinityWrite := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "robotgateway_affinity_write_failures_total",
		Help: "Session registry writes that failed during login; devices stay online but may be unroutable",
	})
	ledger := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "robotgateway_tunnel_ledger_devices",
		Help: "Devices in this process's in-memory version ledger, by ros_profile and firmware_version; not a cluster-wide distribution (use the admin API for that)",
	}, []string{"profile", "firmware"})
	telemetry := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_telemetry_total",
		Help: "Telemetry samples stored in the in-process latest-value cache",
	}, []string{"topic"})
	dropped := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "robotgateway_tunnel_telemetry_dropped_total",
		Help: "Telemetry samples dropped, by reason (unsubscribed/no_session/cache_evicted/malformed)",
	}, []string{"reason"})
	for _, collector := range []prometheus.Collector{
		listening, sessionsGauge, hello, manifests, pings, inbound, telemetry, dropped, ledger,
		affinityLookup, affinityWrite,
	} {
		if err := met.Register(collector); err != nil {
			return nil, err
		}
	}
	return &TunnelMetrics{
		listening: listening, sessions: sessionsGauge,
		hello: hello, manifests: manifests, pings: pings, inbound: inbound,
		telemetry: telemetry, dropped: dropped, ledger: ledger,
		affinityLookup: affinityLookup, affinityWrite: affinityWrite,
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

// RefreshLedger 按内存台账刷新版本分布 gauge。
//
// 只反映本进程启动以来登录过的设备，不是集群分布——集群分布以管理面
// `GET /admin/v1/robots/versions/summary` 为准。重启后 gauge 会从零开始，
// 因此不应用它做告警阈值，只用于观察「本副本正在服务哪些版本」。
func (m *TunnelMetrics) RefreshLedger(records []app.FirmwareRecord) {
	if m == nil || m.ledger == nil {
		return
	}
	type key struct{ profile, firmware string }
	counts := make(map[key]float64, len(records))
	for _, record := range records {
		profile := record.ROSProfile
		if !record.ProfileKnown || profile == "" {
			profile = "unknown"
		}
		firmware := record.FirmwareVersion
		if !record.FirmwareKnown || firmware == "" {
			firmware = "unknown"
		}
		counts[key{profile: profile, firmware: firmware}]++
	}
	m.ledger.Reset()
	for k, count := range counts {
		m.ledger.WithLabelValues(k.profile, k.firmware).Set(count)
	}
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

// ObserveAffinityWriteFailure 记录一次注册表写入失败。
func (m *TunnelMetrics) ObserveAffinityWriteFailure() {
	if m == nil || m.affinityWrite == nil {
		return
	}
	m.affinityWrite.Inc()
}

// ObserveAffinityLookup 记录一次注册表路由查询结果。
func (m *TunnelMetrics) ObserveAffinityLookup(result string) {
	if m == nil || m.affinityLookup == nil {
		return
	}
	m.affinityLookup.WithLabelValues(result).Inc()
}

// AffinityClientMetrics 是调用方进程的亲和指标（pod 不可达只在客户端可见）。
//
// 单独一个类型：隧道进程测不到「命中但连不上」，而调用方进程（admin-api）
// 没有隧道指标注册表；分开注册避免把两个进程的口径混在一个结构里。
type AffinityClientMetrics struct {
	podUnreachable prometheus.Counter
}

// RegisterAffinityClient 注册调用方侧的亲和指标。
func RegisterAffinityClient(met *metrics.Metrics) (*AffinityClientMetrics, error) {
	if met == nil {
		return nil, nil
	}
	counter := prometheus.NewCounter(prometheus.CounterOpts{
		Name: "robotgateway_affinity_pod_unreachable_total",
		Help: "Registry hits whose target pod could not be reached; device is online but unroutable",
	})
	if err := met.Register(counter); err != nil {
		return nil, err
	}
	return &AffinityClientMetrics{podUnreachable: counter}, nil
}

// ObserveAffinityPodUnreachable 记录一次「命中但连不上 pod」。
func (m *AffinityClientMetrics) ObserveAffinityPodUnreachable() {
	if m == nil || m.podUnreachable == nil {
		return
	}
	m.podUnreachable.Inc()
}

// ObserveInboundOp 记录一次入站帧处置结果。
func (m *TunnelMetrics) ObserveInboundOp(op, result string) {
	if m == nil || m.inbound == nil {
		return
	}
	m.inbound.WithLabelValues(op, result).Inc()
}
