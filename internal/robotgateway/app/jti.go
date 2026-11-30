package app

import (
	"context"
	"errors"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ErrTokenReplay 表示同一 jti 已被消费。
var ErrTokenReplay = errors.New("robotgateway: token replay rejected")

// TokenReplayGuard 在签发侧登记 jti 以防重放。
type TokenReplayGuard struct{ store domain.JTIStore }

// NewTokenReplayGuard 构造 jti 防重放守卫。
func NewTokenReplayGuard(store domain.JTIStore) (*TokenReplayGuard, error) {
	if store == nil {
		return nil, errors.New("robotgateway: jti store required")
	}
	return &TokenReplayGuard{store: store}, nil
}

// Consume 尝试消费 jti，重复则返回 ErrTokenReplay。
func (g *TokenReplayGuard) Consume(ctx context.Context, robotID, jti string, expiresAt time.Time) error {
	consumed, err := g.store.Consume(ctx, robotID, jti, expiresAt)
	if err != nil {
		return err
	}
	if !consumed {
		return ErrTokenReplay
	}
	return nil
}
