package internalapi

import (
	"errors"
	"strings"
	"sync"
	"time"
)

// allowlist 是「服务身份 → 允许路径模式」的集合。
type allowlist struct {
	entries    map[string][]string
	configured bool
}

// parseAllowlist 解析 `admin-api:*;biz-api:*/internal/v1/robots/*` 形式的清单。
//
// 模式只支持精确匹配与后缀通配（`*` 结尾），不支持中间通配：
// 中间通配会让「允许 robots 前缀」变成意外放行其它端点，收益不足以抵风险。
func parseAllowlist(raw string) (allowlist, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return allowlist{}, nil
	}
	entries := make(map[string][]string)
	for _, group := range strings.Split(raw, ";") {
		group = strings.TrimSpace(group)
		if group == "" {
			continue
		}
		identity, patterns, ok := strings.Cut(group, ":")
		identity = strings.TrimSpace(identity)
		if !ok || identity == "" {
			return allowlist{}, errors.New("robotgateway internal api: allowlist entry must be service:pattern")
		}
		parsed := make([]string, 0, 2)
		for _, pattern := range strings.Split(patterns, ",") {
			pattern = strings.TrimSpace(pattern)
			if pattern == "" {
				continue
			}
			parsed = append(parsed, pattern)
		}
		if len(parsed) == 0 {
			return allowlist{}, errors.New("robotgateway internal api: allowlist entry has no pattern")
		}
		entries[identity] = append(entries[identity], parsed...)
	}
	if len(entries) == 0 {
		return allowlist{}, nil
	}
	return allowlist{entries: entries, configured: true}, nil
}

// permits 判断某身份是否可访问某路径。
//
// 未配置清单时：本地/开发/测试环境放行（本机冒烟），其余环境全拒。
func (a allowlist) permits(identity, path string, local bool) bool {
	if !a.configured {
		return local
	}
	patterns, ok := a.entries[identity]
	if !ok {
		return false
	}
	for _, pattern := range patterns {
		if matchPath(pattern, path) {
			return true
		}
	}
	return false
}

func matchPath(pattern, path string) bool {
	if pattern == "*" {
		return true
	}
	if trimmed := strings.TrimSuffix(pattern, "*"); trimmed != pattern {
		return strings.HasPrefix(path, trimmed)
	}
	return pattern == path
}

// normalizeIdentity 取服务身份的末段：兼容 spiffe://cluster/admin-api 这类
// 证书 SAN 形态，与 config-api 的取值口径保持一致。
func normalizeIdentity(raw string) string {
	identity := strings.TrimSpace(raw)
	if identity == "" {
		return ""
	}
	if idx := strings.LastIndex(identity, "/"); idx >= 0 {
		identity = identity[idx+1:]
	}
	return strings.TrimSpace(identity)
}

func isLocalEnv(env string) bool {
	switch strings.TrimSpace(env) {
	case "local", "test", "dev":
		return true
	}
	return false
}

// idemOutcome 是幂等键的三态结果。
type idemOutcome int

const (
	// idemExecute 表示首次请求，需要真正执行动作。
	idemExecute idemOutcome = iota
	// idemReplay 表示窗口内已成功执行，直接回放结果。
	idemReplay
	// idemBusy 表示同键请求正在处理中。
	idemBusy
)

// idempotencyCache 是进程内的幂等窗口。
//
// 不落库：窗口只有 5 分钟且短于人工重试节奏，落库收益不抵成本（ADR-0021 决策 4）。
type idempotencyCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	now     func() time.Time
	entries map[string]*idemEntry
}

type idemEntry struct {
	expiresAt time.Time
	pending   bool
	succeeded bool
}

func newIdempotencyCache(ttl time.Duration, maxSize int) *idempotencyCache {
	return &idempotencyCache{
		ttl: ttl, maxSize: maxSize,
		now:     func() time.Time { return time.Now().UTC() },
		entries: make(map[string]*idemEntry),
	}
}

func (c *idempotencyCache) tryStart(key string) idemOutcome {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if entry, ok := c.entries[key]; ok {
		switch {
		case !entry.expiresAt.IsZero() && now.After(entry.expiresAt):
			delete(c.entries, key)
		case entry.succeeded:
			return idemReplay
		case entry.pending:
			return idemBusy
		}
	}
	if len(c.entries) >= c.maxSize {
		c.evictLocked(now)
	}
	c.entries[key] = &idemEntry{pending: true}
	return idemExecute
}

func (c *idempotencyCache) commit(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = &idemEntry{succeeded: true, expiresAt: c.now().Add(c.ttl)}
}

// abandon 在动作失败后释放占位，让同一键可以重试。
func (c *idempotencyCache) abandon(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

// evictLocked 清理过期条目；仍然超限时删掉任意一条以保证有界。
func (c *idempotencyCache) evictLocked(now time.Time) {
	for key, entry := range c.entries {
		if entry.expiresAt.IsZero() || now.After(entry.expiresAt) {
			delete(c.entries, key)
		}
	}
	if len(c.entries) < c.maxSize {
		return
	}
	for key := range c.entries {
		delete(c.entries, key)
		break
	}
}
