package internalapi

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"
)

func TestSubscriptionLeasesShareDeviceSubscription(t *testing.T) {
	tunnel := newFakeTunnel()
	leases := newSubscriptionLeaseRegistry(tunnel, slog.New(slog.NewTextHandler(io.Discard, nil)))
	const topic = "/battery_state"
	const ownerA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const ownerB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	if err := leases.acquire(context.Background(), "robot-1", topic, ownerA, 500, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := leases.acquire(context.Background(), "robot-1", topic, ownerB, 500, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(tunnel.subscribed) != 1 {
		t.Fatalf("device subscribe calls=%v, want one shared subscription", tunnel.subscribed)
	}
	if err := leases.release(context.Background(), "robot-1", topic, ownerA); err != nil {
		t.Fatal(err)
	}
	if len(tunnel.unsubbed) != 0 {
		t.Fatalf("released a topic still owned by another session: %v", tunnel.unsubbed)
	}
	if err := leases.release(context.Background(), "robot-1", topic, ownerB); err != nil {
		t.Fatal(err)
	}
	if len(tunnel.unsubbed) != 1 {
		t.Fatalf("device unsubscribe calls=%v, want one after last owner", tunnel.unsubbed)
	}
}

func TestSubscriptionLeaseDoesNotRemoveLegacySubscription(t *testing.T) {
	tunnel := newFakeTunnel()
	leases := newSubscriptionLeaseRegistry(tunnel, slog.New(slog.NewTextHandler(io.Discard, nil)))
	const topic = "/battery_state"
	const owner = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

	if err := tunnel.Subscribe(context.Background(), "robot-1", topic, 500); err != nil {
		t.Fatal(err)
	}
	if err := leases.acquire(context.Background(), "robot-1", topic, owner, 500, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := leases.release(context.Background(), "robot-1", topic, owner); err != nil {
		t.Fatal(err)
	}
	if len(tunnel.unsubbed) != 0 {
		t.Fatalf("admin lease removed a legacy subscription: %v", tunnel.unsubbed)
	}
}

func TestSubscriptionLeaseReacquiresAfterDeviceSessionReset(t *testing.T) {
	tunnel := newFakeTunnel()
	leases := newSubscriptionLeaseRegistry(tunnel, slog.New(slog.NewTextHandler(io.Discard, nil)))
	const topic = "/battery_state"
	const ownerA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const ownerB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	if err := leases.acquire(context.Background(), "robot-1", topic, ownerA, 500, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	tunnel.mu.Lock()
	delete(tunnel.activeSubs, "robot-1|"+topic)
	tunnel.mu.Unlock()
	if err := leases.acquire(context.Background(), "robot-1", topic, ownerB, 500, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(tunnel.subscribed) != 2 {
		t.Fatalf("device subscribe calls=%v, want a fresh session subscription", tunnel.subscribed)
	}
	if err := leases.release(context.Background(), "robot-1", topic, ownerB); err != nil {
		t.Fatal(err)
	}
	if len(tunnel.unsubbed) != 1 {
		t.Fatalf("device unsubscribe calls=%v, want cleanup of new session subscription", tunnel.unsubbed)
	}
}

func TestSubscriptionLeaseExpiryUnsubscribesLastOwner(t *testing.T) {
	tunnel := newFakeTunnel()
	leases := newSubscriptionLeaseRegistry(tunnel, slog.New(slog.NewTextHandler(io.Discard, nil)))
	const topic = "/battery_state"
	const owner = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := leases.acquire(context.Background(), "robot-1", topic, owner, 500, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	key := subscriptionLeaseKey{robotID: "robot-1", topic: topic}
	leases.mu.Lock()
	lease := leases.leases[key][owner]
	lease.expiresAt = time.Now().Add(-time.Second)
	leases.mu.Unlock()
	leases.expire(key, owner, lease)
	if len(tunnel.unsubbed) != 1 {
		t.Fatalf("expiry unsubscribe calls=%v, want one", tunnel.unsubbed)
	}
}
