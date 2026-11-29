package app_test

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/filestore/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// fixture 汇总一个可用例跑通的完整装配（内存仓储 + 伪桶 + 时钟 + 审计）。
type fixture struct {
	objects *memory.ObjectRepository
	tickets *memory.TicketRepository
	usage   *memory.UsageRepository
	blobs   *fakeBlob
	clock   *fakeClock
	events  *recordingEmitter
	ids     *sequenceIDs
	metrics *recordingMetrics
	cfg     config.Config
	service string
	bucket  string
	quota   *fakeQuota
}

// newFixture 构造默认装配：单次上限 4 KiB、全局上限 64 KiB、分片 5 MiB。
//
// 上限刻意取小值：真实 1 GiB 在单测里无法构造有效样本，而 4 KiB 能让
// 「超过上限」的用例只需几十字节。
func newFixture(t interface{ Helper() }) *fixture {
	t.Helper()
	cfg := config.Config{
		Enabled:           true,
		MaxFileBytes:      64 << 10,
		PartSizeBytes:     5 << 20,
		MultipartTTL:      time.Hour,
		TicketTTL:         15 * time.Minute,
		DownloadTTL:       5 * time.Minute,
		TrashRetentionDays: ptr(30),
		QuotaEnforced:     ptr(true),
		AllowedCategories: []string{"avatar", "attachment", "contract", "receipt", "export"},
		Sweep:             config.SweepConfig{BatchSize: 50, Interval: time.Minute},
	}
	singlePut := int64(4 << 10)
	cfg.SinglePutMaxBytes = &singlePut

	return &fixture{
		objects: memory.NewObjectRepository(),
		tickets: memory.NewTicketRepository(),
		usage:   memory.NewUsageRepository(),
		blobs:   newFakeBlob(),
		clock:   &fakeClock{now: time.Date(2026, time.November, 29, 10, 0, 0, 0, time.UTC)},
		events:  &recordingEmitter{},
		ids:     &sequenceIDs{next: 1000},
		metrics: &recordingMetrics{},
		cfg:     cfg,
		service: "filestore-test",
		bucket:  "default",
		// 默认不限配额：绝大多数用例不应被配额干扰。
		quota: &fakeQuota{limit: domain.QuotaUnlimited},
	}
}

// recordingMetrics 记录用例层打点，供 FS-R03 断言。
type recordingMetrics struct {
	mu     sync.Mutex
	upload []string
	bytes  int64
	quota  int
}

func (m *recordingMetrics) Upload(result, category string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.upload = append(m.upload, result+"/"+category)
}
func (m *recordingMetrics) UploadBytes(_ string, bytes int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bytes += bytes
}
func (m *recordingMetrics) Presign(string, string)            {}
func (m *recordingMetrics) Multipart(string, string)          {}
func (m *recordingMetrics) Download(string)                   {}
func (m *recordingMetrics) QuotaRejected()                   { m.mu.Lock(); m.quota++; m.mu.Unlock() }
func (m *recordingMetrics) uploadHits() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.upload))
	copy(out, m.upload)
	return out
}

// ptr 返回值的指针（配置三态字段需要）。
func ptr[T any](value T) *T { return &value }

// fakeClock 是可推进的时钟。
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

// Now 实现 domain.Clock。
func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// advance 推进时钟。
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// recordingEmitter 记录全部审计事件，供断言「有没有发、发的是哪个动作」。
type recordingEmitter struct {
	mu     sync.Mutex
	events []audit.Event
	err    error
	// silence 为 true 时 Emit 返回 nil 但不记录（模拟未装配）。
	silence bool
}

// Emit 实现 audit.Emitter。
func (e *recordingEmitter) Emit(_ context.Context, event audit.Event) error {
	if e.err != nil {
		return e.err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.silence {
		return nil
	}
	e.events = append(e.events, event)
	return nil
}

// actions 返回已记录的动作序列。
func (e *recordingEmitter) actions() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]string, 0, len(e.events))
	for _, event := range e.events {
		out = append(out, event.Action)
	}
	sort.Strings(out)
	return out
}

// find 返回首个匹配动作的事件。
func (e *recordingEmitter) find(action string) (audit.Event, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, event := range e.events {
		if event.Action == action {
			return event, true
		}
	}
	return audit.Event{}, false
}

// sequenceIDs 是确定性的 ID 生成器。
type sequenceIDs struct {
	mu   sync.Mutex
	next int64
}

// Next 实现 app.IDGenerator。
func (s *sequenceIDs) Next() (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	return s.next, nil
}

// NextString 实现 app.IDGenerator。
func (s *sequenceIDs) NextString() (string, error) {
	value, err := s.Next()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d", value), nil
}

// fakeQuota 是 domain.QuotaPort 的可控实现。
type fakeQuota struct {
	limit int64
	calls int
}

// Limit 实现 domain.QuotaPort。
func (q *fakeQuota) Limit(_ context.Context, _ string, _ string) int64 {
	q.calls++
	return q.limit
}
