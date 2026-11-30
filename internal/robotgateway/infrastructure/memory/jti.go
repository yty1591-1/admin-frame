package memory

import (
	"context"
	"sync"
	"time"
)

// JTIStore 在进程内记录已消费的 JWT ID，用于防重放。
type JTIStore struct {
	mu   sync.Mutex
	used map[string]time.Time
	now  func() time.Time
}

// NewJTIStore 构造内存版 JTI 存储。
func NewJTIStore() *JTIStore {
	return &JTIStore{used: make(map[string]time.Time), now: func() time.Time { return time.Now().UTC() }}
}

// Consume 尝试登记 jti；已存在且未过期则返回 false。
func (s *JTIStore) Consume(ctx context.Context, robotID, jti string, expiresAt time.Time) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if robotID == "" || jti == "" || !expiresAt.After(s.now()) {
		return false, nil
	}
	key := robotID + "\x00" + jti
	s.mu.Lock()
	defer s.mu.Unlock()
	for current, expiry := range s.used {
		if !expiry.After(s.now()) {
			delete(s.used, current)
		}
	}
	if expiry, exists := s.used[key]; exists && expiry.After(s.now()) {
		return false, nil
	}
	s.used[key] = expiresAt.UTC()
	return true, nil
}
