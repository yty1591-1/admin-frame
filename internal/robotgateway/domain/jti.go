package domain

import (
	"context"
	"time"
)

// JTIStore provides atomic anti-replay claims shared by all WS ingress replicas.
type JTIStore interface {
	Consume(ctx context.Context, robotID, jti string, expiresAt time.Time) (bool, error)
}
