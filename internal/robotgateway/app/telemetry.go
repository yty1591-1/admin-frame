package app

import (
	"encoding/json"
	"sort"
	"sync"
	"time"
)

// defaultTelemetryTopicsPerRobot 是每设备遥测缓存的话题上限。
//
// rk3588 profile 当前有 22 个只读话题（契约 §8.1），留一倍余量；
// 超限时按最久未更新淘汰，丢弃计入 cache_evicted（ADR-0022 决策 1 / 5）。
const defaultTelemetryTopicsPerRobot = 64

// TelemetrySink 接收设备遥测；隧道分派层只依赖该接口（ADR-0022）。
type TelemetrySink interface {
	// Publish 记录一条遥测；实现必须自行决定丢弃策略并计数。
	Publish(robotID, topic string, payload json.RawMessage, receivedAt time.Time)
}

// TelemetryReader 提供遥测快照读取；TelemetryCache 实现该接口。
//
// 与 TelemetrySink 分开：写入方可能是外部存储（只需 Publish），
// 只有进程内缓存能提供「本副本最新值」读取。
type TelemetryReader interface {
	Snapshot(robotID string, topics []string) []TelemetrySample
}

// TelemetrySample 是一条遥测最新值快照。
type TelemetrySample struct {
	// Topic 是遥测话题名。
	Topic string
	// Payload 是最新载荷原文。
	Payload json.RawMessage
	// ReceivedAt 是平台收到的时刻。
	ReceivedAt time.Time
	// ReceivedAgeMs 是平台侧投递龄期（多久之前收到），与设备侧样本龄期
	// age_ms 不同源，命名必须区分（ADR-0022 决策 2）。
	ReceivedAgeMs int64
}

// TelemetryCache 在进程内按 (robot, topic) 保留最新一条遥测。
//
// 只保留最新值，不做历史、聚合与回放；跨副本查询会落空（ADR-0022 后果）。
type TelemetryCache struct {
	mu        sync.RWMutex
	maxTopics int
	data      map[string]map[string]telemetryEntry
	now       func() time.Time
	// evictHook 在淘汰时回调，用于丢弃计数（ADR-0022 决策 5）。
	onEvict func(robotID, topic string)
}

type telemetryEntry struct {
	payload    json.RawMessage
	receivedAt time.Time
}

// NewTelemetryCache 构造缓存；maxTopics <= 0 时用默认上限。
func NewTelemetryCache(maxTopics int) *TelemetryCache {
	if maxTopics <= 0 {
		maxTopics = defaultTelemetryTopicsPerRobot
	}
	return &TelemetryCache{
		maxTopics: maxTopics,
		data:      make(map[string]map[string]telemetryEntry),
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// Publish 实现 TelemetrySink。
func (c *TelemetryCache) Publish(robotID, topic string, payload json.RawMessage, receivedAt time.Time) {
	if c == nil || robotID == "" || topic == "" || len(payload) == 0 {
		return
	}
	if receivedAt.IsZero() {
		receivedAt = c.now()
	}
	copied := make(json.RawMessage, len(payload))
	copy(copied, payload)

	c.mu.Lock()
	defer c.mu.Unlock()
	topics, ok := c.data[robotID]
	if !ok {
		topics = make(map[string]telemetryEntry, 8)
		c.data[robotID] = topics
	}
	if _, exists := topics[topic]; !exists && len(topics) >= c.maxTopics {
		if evicted := c.evictOldestLocked(topics); evicted != "" && c.onEvict != nil {
			c.onEvict(robotID, evicted)
		}
	}
	topics[topic] = telemetryEntry{payload: copied, receivedAt: receivedAt}
}

// SetEvictHook 注册淘汰回调；只能覆盖，不能累加（避免重复计数）。
func (c *TelemetryCache) SetEvictHook(hook func(robotID, topic string)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onEvict = hook
}

// evictOldestLocked 淘汰最久未更新的一条（按 receivedAt，而非访问时间），
// 返回被淘汰的话题名；没有可淘汰项时返回空串。
func (c *TelemetryCache) evictOldestLocked(topics map[string]telemetryEntry) string {
	var oldestTopic string
	var oldest time.Time
	for topic, entry := range topics {
		if oldestTopic == "" || entry.receivedAt.Before(oldest) {
			oldestTopic, oldest = topic, entry.receivedAt
		}
	}
	if oldestTopic != "" {
		delete(topics, oldestTopic)
	}
	return oldestTopic
}

// Snapshot 返回指定设备（可按话题过滤）的最新值，按话题名升序。
//
// topics 为空表示返回该设备全部已缓存话题。
func (c *TelemetryCache) Snapshot(robotID string, topics []string) []TelemetrySample {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	cached := c.data[robotID]
	copied := make(map[string]telemetryEntry, len(cached))
	for topic, entry := range cached {
		copied[topic] = entry
	}
	c.mu.RUnlock()
	if len(copied) == 0 {
		return nil
	}
	wanted := make(map[string]struct{}, len(topics))
	for _, topic := range topics {
		if topic != "" {
			wanted[topic] = struct{}{}
		}
	}
	now := c.now()
	out := make([]TelemetrySample, 0, len(copied))
	for topic, entry := range copied {
		if len(wanted) > 0 {
			if _, ok := wanted[topic]; !ok {
				continue
			}
		}
		payload := make(json.RawMessage, len(entry.payload))
		copy(payload, entry.payload)
		out = append(out, TelemetrySample{
			Topic: topic, Payload: payload, ReceivedAt: entry.receivedAt,
			ReceivedAgeMs: now.Sub(entry.receivedAt).Milliseconds(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Topic < out[j].Topic })
	return out
}

// Topics 返回该设备已缓存的话题名，按字典序。
func (c *TelemetryCache) Topics(robotID string) []string {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	topics := c.data[robotID]
	out := make([]string, 0, len(topics))
	for topic := range topics {
		out = append(out, topic)
	}
	sort.Strings(out)
	return out
}
