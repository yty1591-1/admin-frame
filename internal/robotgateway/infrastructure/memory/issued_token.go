package memory

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// IssuedTokenRepository 是签发台账的内存实现。
type IssuedTokenRepository struct {
	mu   sync.RWMutex
	byID map[string]domain.IssuedToken
}

// NewIssuedTokenRepository 构造内存签发台账。
func NewIssuedTokenRepository() *IssuedTokenRepository {
	return &IssuedTokenRepository{byID: make(map[string]domain.IssuedToken)}
}

// Register 登记签发记录。
func (r *IssuedTokenRepository) Register(ctx context.Context, token domain.IssuedToken) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byID[token.JTI]; exists {
		return domain.ErrDeviceConflict
	}
	r.byID[token.JTI] = token
	return nil
}

// Get 按 jti 查询。
func (r *IssuedTokenRepository) Get(ctx context.Context, jti string) (domain.IssuedToken, error) {
	if err := ctx.Err(); err != nil {
		return domain.IssuedToken{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	token, ok := r.byID[strings.TrimSpace(jti)]
	if !ok {
		return domain.IssuedToken{}, domain.ErrIssuedTokenNotFound
	}
	return token, nil
}

// MarkRevoked 标记吊销（幂等）。
func (r *IssuedTokenRepository) MarkRevoked(ctx context.Context, jti string, revokedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	token, ok := r.byID[strings.TrimSpace(jti)]
	if !ok {
		return domain.ErrIssuedTokenNotFound
	}
	if token.RevokedAt == nil {
		t := revokedAt.UTC()
		token.RevokedAt = &t
		r.byID[token.JTI] = token
	}
	return nil
}

var _ domain.IssuedTokenRepository = (*IssuedTokenRepository)(nil)
