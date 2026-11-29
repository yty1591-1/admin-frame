package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

func TestTokenReplayGuardFailsClosedOnDuplicate(t *testing.T) {
	guard, err := NewTokenReplayGuard(memory.NewJTIStore())
	if err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Minute)
	if err := guard.Consume(context.Background(), "robot-1", "jti", expires); err != nil {
		t.Fatal(err)
	}
	if err := guard.Consume(context.Background(), "robot-1", "jti", expires); !errors.Is(err, ErrTokenReplay) {
		t.Fatalf("replay = %v", err)
	}
}
