// Package observability 提供文件中心核心指标（docs/design/filestore/filestore.md §13.1）。
//
// 标签纪律（OBS-05）：禁止 tenant_id / file_id / filename 作为指标标签；
// 租户维度报表走 A 端 usage 端点查库，不走指标。
package observability

import (
	"fmt"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
)

// Metrics 是文件中心指标集。
type Metrics struct {
	uploadTotal         *prometheus.CounterVec
	uploadBytesTotal    *prometheus.CounterVec
	presignTotal        *prometheus.CounterVec
	multipartTotal      *prometheus.CounterVec
	downloadTotal       *prometheus.CounterVec
	quotaRejectedTotal  prometheus.Counter
	sweepDeletedTotal   *prometheus.CounterVec
	pendingTickets      prometheus.GaugeFunc
	usageBytes          prometheus.GaugeFunc
	scanTotal           *prometheus.CounterVec
	mu                  sync.Mutex
	pendingTicketsValue float64
	usageBytesValue     float64
}

// NewMetrics 构造并注册指标；registerer 为 nil 时返回可用的 no-op 友好实例
// （Inc 方法对 nil receiver 安全，方便单测）。
//
// pendingReader / usageReader 可空：空时对应 Gauge 恒为 0（最小形态 / 单测）。
func NewMetrics(registerer prometheus.Registerer,
	pendingReader func() float64, usageReader func() float64) (*Metrics, error) {
	m := &Metrics{
		uploadTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_upload_total",
			Help: "确认上传结果计数，按 result(ok/rejected/error) 与 category 分桶。",
		}, []string{"result", "category"}),
		uploadBytesTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_upload_bytes_total",
			Help: "实际上传写入字节，按 category 分桶。",
		}, []string{"category"}),
		presignTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_presign_total",
			Help: "签名次数，按 op(policy_put/part_put/get) 与 result 分桶。",
		}, []string{"op", "result"}),
		multipartTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_multipart_total",
			Help: "分片会话生命周期，按 result(created/completed/aborted) 与 category 分桶。",
		}, []string{"result", "category"}),
		downloadTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_download_total",
			Help: "下载地址签发次数，按 result 分桶。",
		}, []string{"result"}),
		quotaRejectedTotal: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "filestore_quota_rejected_total",
			Help: "配额拒绝次数（不打 tenant 标签，避免基数爆炸）。",
		}),
		sweepDeletedTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_sweep_deleted_total",
			Help: "sweep 清理量，按 reason(ticket_expired/trash_expired/multipart_expired) 分桶。",
		}, []string{"reason"}),
		scanTotal: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "filestore_scan_total",
			Help: "内容扫描结果（M4），按 result(clean/infected/error) 分桶。",
		}, []string{"result"}),
	}

	m.pendingTickets = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "filestore_pending_tickets",
		Help: "待完成票据数；堆积即不健康。",
	}, func() float64 {
		if pendingReader != nil {
			return pendingReader()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.pendingTicketsValue
	})
	m.usageBytes = prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "filestore_usage_bytes",
		Help: "全平台用量字节（成本参考）。",
	}, func() float64 {
		if usageReader != nil {
			return usageReader()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.usageBytesValue
	})

	if registerer == nil {
		return m, nil
	}
	collectors := []prometheus.Collector{
		m.uploadTotal, m.uploadBytesTotal, m.presignTotal, m.multipartTotal,
		m.downloadTotal, m.quotaRejectedTotal, m.sweepDeletedTotal,
		m.pendingTickets, m.usageBytes, m.scanTotal,
	}
	for _, c := range collectors {
		if err := registerer.Register(c); err != nil {
			return nil, fmt.Errorf("filestore observability: register: %w", err)
		}
	}
	return m, nil
}

// Upload 记录确认上传结果。
func (m *Metrics) Upload(result, category string) {
	if m == nil {
		return
	}
	m.uploadTotal.WithLabelValues(result, category).Inc()
}

// UploadBytes 累加实际上传字节。
func (m *Metrics) UploadBytes(category string, bytes int64) {
	if m == nil || bytes <= 0 {
		return
	}
	m.uploadBytesTotal.WithLabelValues(category).Add(float64(bytes))
}

// Presign 记录签名操作。
func (m *Metrics) Presign(op, result string) {
	if m == nil {
		return
	}
	m.presignTotal.WithLabelValues(op, result).Inc()
}

// Multipart 记录分片会话生命周期。
func (m *Metrics) Multipart(result, category string) {
	if m == nil {
		return
	}
	m.multipartTotal.WithLabelValues(result, category).Inc()
}

// Download 记录下载地址签发。
func (m *Metrics) Download(result string) {
	if m == nil {
		return
	}
	m.downloadTotal.WithLabelValues(result).Inc()
}

// QuotaRejected 累加配额拒绝。
func (m *Metrics) QuotaRejected() {
	if m == nil {
		return
	}
	m.quotaRejectedTotal.Inc()
}

// SweepDeleted 累加 sweep 清理量。
func (m *Metrics) SweepDeleted(reason string, n int) {
	if m == nil || n <= 0 {
		return
	}
	m.sweepDeletedTotal.WithLabelValues(reason).Add(float64(n))
}

// Scan 记录扫描结果（M4）。
func (m *Metrics) Scan(result string) {
	if m == nil {
		return
	}
	m.scanTotal.WithLabelValues(result).Inc()
}

// SetPendingTickets 更新待完成票据 Gauge 缓存值（无 reader 时使用）。
func (m *Metrics) SetPendingTickets(n float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.pendingTicketsValue = n
	m.mu.Unlock()
}

// SetUsageBytes 更新全平台用量 Gauge 缓存值（无 reader 时使用）。
func (m *Metrics) SetUsageBytes(n float64) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.usageBytesValue = n
	m.mu.Unlock()
}
