package memory

import (
	"context"
	"sync"
	"time"
)

type JTIStore struct {
	mu   sync.Mutex
	used map[string]time.Time
	now  func() time.Time
}

func NewJTIStore() *JTIStore {
	return &JTIStore{used: make(map[string]time.Time), now: func() time.Time { return time.Now().UTC() }}
}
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
