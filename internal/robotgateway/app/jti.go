package app

import (
	"context"
	"errors"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var ErrTokenReplay = errors.New("robotgateway: token replay rejected")

type TokenReplayGuard struct{ store domain.JTIStore }

func NewTokenReplayGuard(store domain.JTIStore) (*TokenReplayGuard, error) {
	if store == nil {
		return nil, errors.New("robotgateway: jti store required")
	}
	return &TokenReplayGuard{store: store}, nil
}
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
