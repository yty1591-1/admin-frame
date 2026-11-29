package memory

import (
	"context"
	"testing"
	"time"
)

func TestJTIStoreConsumesOnlyOnceUntilExpiry(t *testing.T) {
	store := NewJTIStore()
	expires := time.Now().Add(time.Minute)
	first, err := store.Consume(context.Background(), "robot-1", "jti-1", expires)
	if err != nil || !first {
		t.Fatalf("first consume = %v, %v", first, err)
	}
	second, err := store.Consume(context.Background(), "robot-1", "jti-1", expires)
	if err != nil || second {
		t.Fatalf("replay consume = %v, %v", second, err)
	}
	otherDevice, err := store.Consume(context.Background(), "robot-2", "jti-1", expires)
	if err != nil || !otherDevice {
		t.Fatalf("other device consume = %v, %v", otherDevice, err)
	}
}
