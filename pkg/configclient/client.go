package configclient

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultRefreshInterval 是版本轮询默认间隔（CC-F-13 / 规划 §6.4）。
const DefaultRefreshInterval = 5 * time.Second

// Source 提供某 env + namespace 的当前生效快照（由 MySQL / 内存实现提供）。
type Source interface {
	Load(ctx context.Context, env, namespace string) (Snapshot, error)
}

// ClientConfig 是 Client 装配参数。
type ClientConfig struct {
	// Source 快照来源；必填。
	Source Source
	// Env 环境；必填。
	Env string
	// Namespace 单命名空间；Namespaces 为空时使用。
	Namespace string
	// Namespaces 是按开关启用的命名空间列表；非空时优先于 Namespace。
	Namespaces []string
	// PrimaryNamespace 是兼容读取使用的主 namespace；为空时取 Namespaces 首项。
	PrimaryNamespace string
	// Store 本地快照仓库；可选。多 namespace 时建议用 DirCache。
	Store SnapshotStore
	// Cache 按 namespace 落盘的目录缓存；优先于 Store 做逐 ns 回退。
	Cache *DirCache
	// Notifier 变更通知；非 nil 时 Run 走长轮询，否则按 interval 轮询。
	Notifier Notifier
	// Now 时钟；测试注入。
	Now func() time.Time
	// OnRefresh 在每次刷新尝试后按 namespace 回调；可为 nil。
	OnRefresh func(RefreshEvent)
	// OnWatchDropped 在 Watch 订阅者积压、事件被丢弃时回调；可为 nil。
	OnWatchDropped func()
}

// RefreshEvent 描述一次刷新尝试的结果。
//
// 多 namespace 模式下每个 namespace 触发一次事件；Err 非 nil 表示该
// namespace 本次拉取或验签失败，此时 Loaded 为 true 说明仍在使用该
// namespace 的上一份已验签快照（CFG-12）。
type RefreshEvent struct {
	// At 是刷新完成时间。
	At time.Time
	// Namespace 是本次事件的 namespace。
	Namespace string
	// Snapshot 是当前可读快照；无可用快照时为零值，Loaded=false。
	Snapshot Snapshot
	// Loaded 表示当前是否存在可读快照。
	Loaded bool
	// Degraded 表示当前取值依赖本地快照（中心不可用）。
	Degraded bool
	// Err 是本次刷新失败原因；nil 表示成功。
	Err error
}

// Client 是进程内配置读取客户端：拉取 → 完整性校验 → 原子替换 → 类型化读取。
//
// 多 namespace 模式下按 namespace 独立拉取与降级，取值合并到同一张表；
// 任一 namespace 失败不会清空其它 namespace 的已装载快照。
type Client struct {
	source     Source
	env        string
	namespaces []string
	primary    string
	store      SnapshotStore
	cache      *DirCache
	notifier   Notifier
	now        func() time.Time
	onRefresh  func(RefreshEvent)

	current  atomic.Pointer[loaded]
	degraded atomic.Bool
	mu       sync.Mutex
	lastErr  error

	watchMu        sync.Mutex
	watchers       map[chan RefreshEvent]struct{}
	onWatchDropped func()
}

// loaded 是一次成功刷新的不可变结果；写入后不再修改。
type loaded struct {
	snapshots map[string]Snapshot
	values    map[string]json.RawMessage
	items     []Item
	// primary 是首个 namespace 的快照元数据，供单 namespace 兼容读取。
	primary Snapshot
	at      time.Time
}

// NewClient 构造客户端；Source / Env 与至少一个 namespace 必填。
func NewClient(cfg ClientConfig) (*Client, error) {
	switch {
	case cfg.Source == nil:
		return nil, fmt.Errorf("configclient: client requires a snapshot source")
	case strings.TrimSpace(cfg.Env) == "":
		return nil, fmt.Errorf("configclient: client requires env")
	}
	namespaces, err := normalizeNamespaces(cfg.Namespace, cfg.Namespaces)
	if err != nil {
		return nil, err
	}
	primary := strings.TrimSpace(cfg.PrimaryNamespace)
	if primary == "" {
		primary = namespaces[0]
	}
	if !containsNamespace(namespaces, primary) {
		namespaces = append([]string{primary}, namespaces...)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Client{
		source:         cfg.Source,
		env:            cfg.Env,
		namespaces:     namespaces,
		primary:        primary,
		store:          cfg.Store,
		cache:          cfg.Cache,
		notifier:       cfg.Notifier,
		now:            now,
		onRefresh:      cfg.OnRefresh,
		watchers:       make(map[chan RefreshEvent]struct{}),
		onWatchDropped: cfg.OnWatchDropped,
	}, nil
}

// containsNamespace 判断列表是否包含指定 namespace。
func containsNamespace(namespaces []string, target string) bool {
	for _, namespace := range namespaces {
		if namespace == target {
			return true
		}
	}
	return false
}

// normalizeNamespaces 归一化 namespace 列表：去空白、去重、保序。
func normalizeNamespaces(single string, list []string) ([]string, error) {
	if len(list) == 0 {
		list = []string{single}
	}
	seen := make(map[string]struct{}, len(list))
	namespaces := make([]string, 0, len(list))
	for _, namespace := range list {
		trimmed := strings.TrimSpace(namespace)
		if trimmed == "" {
			continue
		}
		if _, ok := seen[trimmed]; ok {
			continue
		}
		seen[trimmed] = struct{}{}
		namespaces = append(namespaces, trimmed)
	}
	if len(namespaces) == 0 {
		return nil, fmt.Errorf("configclient: client requires at least one namespace")
	}
	return namespaces, nil
}

// Namespaces 返回消费的 namespace 列表副本。
func (c *Client) Namespaces() []string {
	return append([]string(nil), c.namespaces...)
}

// Refresh 逐个 namespace 拉取并验签；成功原子替换，失败保留旧快照。
//
// 返回所有 namespace 失败原因的合并错误；部分成功时仍返回错误，但成功
// namespace 的新快照已生效。
func (c *Client) Refresh(ctx context.Context) error {
	return c.refreshNamespaces(ctx, c.namespaces)
}

func (c *Client) refreshNamespaces(ctx context.Context, namespaces []string) error {
	type result struct {
		namespace string
		snapshot  Snapshot
		install   bool
		err       error
	}
	results := make([]result, 0, len(namespaces))
	var errs []error
	for _, namespace := range namespaces {
		snapshot, install, err := c.refreshNamespace(ctx, namespace)
		results = append(results, result{namespace: namespace, snapshot: snapshot, install: install, err: err})
		if err != nil {
			errs = append(errs, err)
		}
	}
	joined := errors.Join(errs...)
	if joined != nil {
		c.degraded.Store(true)
		c.setLastError(joined)
	} else {
		c.degraded.Store(false)
		c.setLastError(nil)
	}
	for _, item := range results {
		if item.install {
			c.installNamespace(item.namespace, item.snapshot)
		}
		c.observeNamespace(item.namespace, item.err)
	}
	return joined
}

// refreshNamespace 拉取并验签单个 namespace；主 namespace 失败时尝试本地快照。
//
// 返回的 install 表示是否应装载快照；使用本地兜底时仍返回原始错误，供
// 告警与指标记录降级。
func (c *Client) refreshNamespace(ctx context.Context, namespace string) (Snapshot, bool, error) {
	snapshot, err := c.source.Load(ctx, c.env, namespace)
	if err == nil {
		if verifyErr := c.verify(snapshot, namespace); verifyErr != nil {
			err = verifyErr
		} else {
			if c.cache != nil {
				_ = c.cache.SaveNamespace(ctx, snapshot)
			} else if c.store != nil && namespace == c.primary {
				_ = c.store.Save(ctx, snapshot)
			}
			return snapshot, true, nil
		}
	}
	wrapped := fmt.Errorf("configclient: load snapshot for %s: %w", namespace, err)
	// 已装载的内存版本优先于磁盘，防止落盘失败后回退到更旧的配置。
	if current, ok := c.SnapshotFor(namespace); ok {
		return current, false, wrapped
	}
	if fallback, ok := c.loadNamespaceFallback(ctx, namespace); ok {
		return fallback, true, wrapped
	}
	return Snapshot{}, false, wrapped
}

// observeNamespace 把单个 namespace 的刷新结果交给回调与 Watch 订阅者。
func (c *Client) observeNamespace(namespace string, err error) {
	event := RefreshEvent{
		At: c.now().UTC(), Namespace: namespace,
		Degraded: c.degraded.Load(), Err: err,
	}
	if snapshot, ok := c.SnapshotFor(namespace); ok {
		event.Snapshot = snapshot
		event.Loaded = true
	}
	if c.onRefresh != nil {
		c.onRefresh(event)
	}
	c.broadcast(event)
}

// Watch 订阅后续刷新事件，直到 ctx 取消。
//
// Watch 只订阅，不驱动拉取；调用方仍需 Run 或周期性 Refresh。订阅通道
// 缓冲 16 个事件，消费过慢时丢弃最新事件并触发 OnWatchDropped，避免阻塞
// 刷新 goroutine。
func (c *Client) Watch(ctx context.Context) <-chan RefreshEvent {
	events := make(chan RefreshEvent, 16)
	c.watchMu.Lock()
	c.watchers[events] = struct{}{}
	c.watchMu.Unlock()
	go func() {
		<-ctx.Done()
		c.watchMu.Lock()
		if _, ok := c.watchers[events]; ok {
			delete(c.watchers, events)
			close(events)
		}
		c.watchMu.Unlock()
	}()
	return events
}

// broadcast 非阻塞分发事件；慢订阅者只丢事件，不拖慢刷新。
func (c *Client) broadcast(event RefreshEvent) {
	c.watchMu.Lock()
	defer c.watchMu.Unlock()
	for events := range c.watchers {
		select {
		case events <- event:
		default:
			if c.onWatchDropped != nil {
				c.onWatchDropped()
			}
		}
	}
}

// installNamespace 替换单个 namespace 的快照并重算合并取值。
func (c *Client) installNamespace(namespace string, snapshot Snapshot) {
	previous := c.current.Load()
	snapshots := make(map[string]Snapshot, len(c.namespaces))
	if previous != nil {
		for key, value := range previous.snapshots {
			snapshots[key] = value
		}
	}
	snapshots[namespace] = snapshot
	c.storeSnapshots(snapshots)
}

// storeSnapshots 按 namespace 顺序合并取值与条目，并原子发布。
func (c *Client) storeSnapshots(snapshots map[string]Snapshot) {
	values := make(map[string]json.RawMessage)
	var items []Item
	for _, namespace := range c.namespaces {
		snapshot, ok := snapshots[namespace]
		if !ok {
			continue
		}
		for key, value := range snapshot.Values {
			values[key] = append(json.RawMessage(nil), value...)
		}
		items = append(items, snapshot.Items...)
	}
	primary := snapshots[c.primary]
	primary.Values = copyRawValues(values)
	primary.Items = append([]Item(nil), items...)
	c.current.Store(&loaded{
		snapshots: snapshots,
		values:    values,
		items:     items,
		primary:   primary,
		at:        c.now().UTC(),
	})
}

// loadNamespaceFallback 读取本地缓存；优先 DirCache，其次单文件 Store（仅 primary）。
func (c *Client) loadNamespaceFallback(ctx context.Context, namespace string) (Snapshot, bool) {
	if c.cache != nil {
		snapshot, err := c.cache.LoadNamespace(ctx, namespace)
		if err == nil && c.verify(snapshot, namespace) == nil {
			return snapshot, true
		}
	}
	if c.store != nil && namespace == c.primary {
		snapshot, err := c.store.Load(ctx)
		if err == nil && c.verify(snapshot, namespace) == nil {
			return snapshot, true
		}
	}
	return Snapshot{}, false
}

// verify 校验快照归属与完整性（哈希 / 取值；ADR-0016 无签名）。
func (c *Client) verify(snapshot Snapshot, namespace string) error {
	if snapshot.Env != "" && snapshot.Env != c.env {
		return fmt.Errorf("configclient: snapshot env does not match client")
	}
	if snapshot.Namespace != "" && snapshot.Namespace != namespace {
		return fmt.Errorf("configclient: snapshot namespace does not match client")
	}
	if snapshot.SchemaVersion != RequiredSchemaVersion {
		return ErrSnapshotSchemaVersion
	}
	if len(snapshot.Items) > 0 || snapshot.SnapshotHash != "" {
		return snapshot.ValidateIntegrity()
	}
	return nil
}

// PointerVersions 返回已装载 namespace 的 pointer_version，供长轮询使用。
func (c *Client) PointerVersions() map[string]int64 {
	current := c.current.Load()
	out := make(map[string]int64, len(c.namespaces))
	for _, namespace := range c.namespaces {
		if current != nil {
			if snap, ok := current.snapshots[namespace]; ok {
				out[namespace] = snap.PointerVersion
				continue
			}
		}
		out[namespace] = 0
	}
	return out
}

// Run 持续刷新直到 ctx 取消。
//
// 配置了 Notifier 时走长轮询；否则按 interval（±20% 抖动）轮询。
// 首次立即刷新一次；后续失败只记录，不终止循环。
func (c *Client) Run(ctx context.Context, interval time.Duration) error {
	if interval <= 0 {
		interval = DefaultRefreshInterval
	}
	_ = c.Refresh(ctx)
	if c.notifier != nil {
		return c.runLongPoll(ctx)
	}
	for {
		timer := time.NewTimer(jitter(interval))
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
			_ = c.Refresh(ctx)
		}
	}
}

func (c *Client) runLongPoll(ctx context.Context) error {
	for {
		versions := c.PointerVersions()
		changed, err := c.notifier.Wait(ctx, c.env, versions)
		if err != nil {
			// 单次 HTTP 请求的超时或取消不代表刷新任务结束。
			if ctx.Err() != nil {
				return ctx.Err()
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(jitter(time.Second)):
			}
			// 通知路径故障时主动校准，避免长期错过发布。
			_ = c.Refresh(ctx)
			continue
		}
		if len(changed) == 0 {
			// 正常长轮询超时也校准一次，以修复漏通知及启动期部分失败。
			_ = c.Refresh(ctx)
			continue
		}
		if c.Degraded() {
			// 任一 namespace 尚未恢复时完整校准，避免增量成功清除其它域的降级状态。
			_ = c.Refresh(ctx)
			continue
		}
		var namespaces []string
		for _, namespace := range c.namespaces {
			if containsNamespace(changed, namespace) {
				namespaces = append(namespaces, namespace)
			}
		}
		_ = c.refreshNamespaces(ctx, namespaces)
	}
}

// getRaw 返回合并后的原生 JSON 取值；未加载或未命中时 ok=false。
func (c *Client) getRaw(key string) (json.RawMessage, bool) {
	current := c.current.Load()
	if current == nil {
		return nil, false
	}
	value, ok := current.values[key]
	return value, ok
}

// Get 返回合并后的展示文本；未加载或未命中时 ok=false。
func (c *Client) Get(key string) (string, bool) {
	value, ok := c.getRaw(key)
	if !ok {
		return "", false
	}
	return ValueAsString(value), true
}

// String 返回字符串值；未命中或为空时返回默认值。
func (c *Client) String(key, defaultValue string) string {
	value, ok := c.Get(key)
	if !ok || value == "" {
		return defaultValue
	}
	return value
}

// Bool 返回布尔值；解析失败返回默认值。
func (c *Client) Bool(key string, defaultValue bool) bool {
	raw, ok := c.getRaw(key)
	if !ok {
		return defaultValue
	}
	var parsed bool
	if err := json.Unmarshal(raw, &parsed); err == nil {
		return parsed
	}
	fallback, err := strconv.ParseBool(ValueAsString(raw))
	if err != nil {
		return defaultValue
	}
	return fallback
}

// Int 返回整数值；解析失败返回默认值。
func (c *Client) Int(key string, defaultValue int64) int64 {
	raw, ok := c.getRaw(key)
	if !ok {
		return defaultValue
	}
	var parsed int64
	if err := json.Unmarshal(raw, &parsed); err == nil {
		return parsed
	}
	fallback, err := strconv.ParseInt(ValueAsString(raw), 10, 64)
	if err != nil {
		return defaultValue
	}
	return fallback
}

// Duration 返回时长值；解析失败返回默认值。
func (c *Client) Duration(key string, defaultValue time.Duration) time.Duration {
	raw, ok := c.getRaw(key)
	if !ok {
		return defaultValue
	}
	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		if parsed, err := time.ParseDuration(asString); err == nil {
			return parsed
		}
	}
	parsed, err := time.ParseDuration(ValueAsString(raw))
	if err != nil {
		return defaultValue
	}
	return parsed
}

// Values 返回合并取值的展示文本副本；不含敏感项。
//
// 在 BindValues 切到 RawMessage 前，展示文本保持与旧 string 快照兼容。
func (c *Client) Values() map[string]string {
	current := c.current.Load()
	if current == nil {
		return map[string]string{}
	}
	return ValuesAsStrings(current.values)
}

// Snapshot 返回主 namespace 的快照副本，Values 为全部 namespace 合并结果。
func (c *Client) Snapshot() (Snapshot, bool) {
	current := c.current.Load()
	if current == nil {
		return Snapshot{}, false
	}
	snapshot := current.primary
	snapshot.Values = copyRawValues(current.values)
	snapshot.Items = append([]Item(nil), current.items...)
	return snapshot, true
}

// SnapshotFor 返回指定 namespace 的已验签快照副本。
func (c *Client) SnapshotFor(namespace string) (Snapshot, bool) {
	current := c.current.Load()
	if current == nil {
		return Snapshot{}, false
	}
	snapshot, ok := current.snapshots[namespace]
	if !ok {
		return Snapshot{}, false
	}
	snapshot.Values = copyRawValues(snapshot.Values)
	snapshot.Items = append([]Item(nil), snapshot.Items...)
	return snapshot, true
}

// Age 返回最近一次成功装载在本进程的存活时长；未加载时返回 0。
func (c *Client) Age() time.Duration {
	current := c.current.Load()
	if current == nil {
		return 0
	}
	age := c.now().UTC().Sub(current.at)
	if age < 0 {
		return 0
	}
	return age
}

// LastError 返回最近一次刷新失败原因；成功后清空。
func (c *Client) LastError() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// Degraded 表示当前取值来自本地文件快照（中心刷新失败）。
func (c *Client) Degraded() bool {
	return c.degraded.Load()
}

func (c *Client) setLastError(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastErr = err
}

// copyRawValues 复制原生 JSON 取值映射；nil 安全。
func copyRawValues(values map[string]json.RawMessage) map[string]json.RawMessage {
	copied := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		copied[key] = append(json.RawMessage(nil), value...)
	}
	return copied
}

// jitter 在 [0.8, 1.2) 区间抖动，摊平多实例同时拉取（R-05）。
//
// 使用 crypto/rand 避免安全扫描把抖动随机源误判为弱随机；读取失败时退回原间隔。
func jitter(interval time.Duration) time.Duration {
	var buffer [8]byte
	if _, err := cryptorand.Read(buffer[:]); err != nil {
		return interval
	}
	ratio := float64(binary.BigEndian.Uint64(buffer[:])%1000) / 1000
	factor := 0.8 + 0.4*ratio
	return time.Duration(float64(interval) * factor)
}
