package internalapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
)

const (
	minSubscriptionLeaseTTL     = 5 * time.Second
	maxSubscriptionLeaseTTL     = 30 * time.Second
	defaultSubscriptionLeaseTTL = 20 * time.Second
	maxSubscriptionOwnerLength  = 128
)

type subscriptionLeaseKey struct {
	robotID string
	topic   string
}

type subscriptionLease struct {
	expiresAt time.Time
	timer     *time.Timer
}

// subscriptionLeaseRegistry coordinates readers sharing a robot topic. Legacy
// direct subscriptions are treated as an external hold and are never removed by
// an admin telemetry lease.
type subscriptionLeaseRegistry struct {
	mu       sync.Mutex
	tunnel   Tunnel
	logger   *slog.Logger
	leases   map[subscriptionLeaseKey]map[string]*subscriptionLease
	external map[subscriptionLeaseKey]bool
}

func newSubscriptionLeaseRegistry(tunnel Tunnel, logger *slog.Logger) *subscriptionLeaseRegistry {
	return &subscriptionLeaseRegistry{
		tunnel: tunnel, logger: logger,
		leases:   make(map[subscriptionLeaseKey]map[string]*subscriptionLease),
		external: make(map[subscriptionLeaseKey]bool),
	}
}

func (m *subscriptionLeaseRegistry) acquire(ctx context.Context, robotID, topic, owner string, throttleMs int, ttl time.Duration) error {
	if !validLeaseOwner(owner) || strings.TrimSpace(topic) == "" {
		return errors.New("invalid subscription lease owner or topic")
	}
	if ttl != 0 && (ttl < minSubscriptionLeaseTTL || ttl > maxSubscriptionLeaseTTL) {
		return errors.New("subscription lease ttl out of range")
	}
	key := subscriptionLeaseKey{robotID: robotID, topic: topic}
	m.mu.Lock()
	defer m.mu.Unlock()

	owners := m.leases[key]
	deviceSubscribed := containsTopic(m.tunnel.Subscriptions(robotID), topic)
	if len(owners) > 0 && !deviceSubscribed {
		// A reconnect creates a fresh device session. Old logical leases must not
		// suppress the first subscription on that new session.
		m.clearOwnersLocked(key)
		owners = nil
	}
	if len(owners) == 0 {
		m.external[key] = deviceSubscribed
	}
	if !deviceSubscribed {
		if err := m.tunnel.Subscribe(ctx, robotID, topic, throttleMs); err != nil {
			delete(m.external, key)
			return err
		}
	}
	if owners == nil {
		owners = make(map[string]*subscriptionLease)
		m.leases[key] = owners
	}
	lease := owners[owner]
	if lease == nil {
		lease = &subscriptionLease{}
		owners[owner] = lease
	} else if lease.timer != nil {
		lease.timer.Stop()
	}
	if ttl == 0 {
		lease.expiresAt = time.Time{}
		lease.timer = nil
	} else {
		lease.expiresAt = time.Now().Add(ttl)
		lease.timer = time.AfterFunc(ttl, func() { m.expire(key, owner, lease) })
	}
	return nil
}

func serviceSubscriptionOwner(identity string) string {
	sum := sha256.Sum256([]byte(normalizeIdentity(identity)))
	return "service-owner-" + hex.EncodeToString(sum[:])
}

func (m *subscriptionLeaseRegistry) release(ctx context.Context, robotID, topic, owner string) error {
	if !validLeaseOwner(owner) || strings.TrimSpace(topic) == "" {
		return errors.New("invalid subscription lease owner or topic")
	}
	key := subscriptionLeaseKey{robotID: robotID, topic: topic}
	m.mu.Lock()
	owners := m.leases[key]
	lease := owners[owner]
	if lease == nil {
		m.mu.Unlock()
		return nil
	}
	if lease.timer != nil {
		lease.timer.Stop()
	}
	delete(owners, owner)
	if len(owners) > 0 {
		m.mu.Unlock()
		return nil
	}
	delete(m.leases, key)
	external := m.external[key]
	delete(m.external, key)
	if external || !containsTopic(m.tunnel.Subscriptions(robotID), topic) {
		m.mu.Unlock()
		return nil
	}
	err := m.tunnel.Unsubscribe(ctx, robotID, topic)
	m.mu.Unlock()
	if err != nil {
		m.scheduleCleanup(key, 1)
	}
	return err
}

func (m *subscriptionLeaseRegistry) expire(key subscriptionLeaseKey, owner string, expected *subscriptionLease) {
	m.mu.Lock()
	owners := m.leases[key]
	if owners[owner] != expected || time.Now().Before(expected.expiresAt) {
		m.mu.Unlock()
		return
	}
	if expected.timer != nil {
		expected.timer.Stop()
	}
	delete(owners, owner)
	if len(owners) > 0 {
		m.mu.Unlock()
		return
	}
	delete(m.leases, key)
	external := m.external[key]
	delete(m.external, key)
	shouldUnsubscribe := !external && containsTopic(m.tunnel.Subscriptions(key.robotID), key.topic)
	if shouldUnsubscribe {
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		err := m.tunnel.Unsubscribe(ctx, key.robotID, key.topic)
		cancel()
		m.mu.Unlock()
		if err != nil {
			m.scheduleCleanup(key, 1)
		}
		return
	}
	m.mu.Unlock()
}

func (m *subscriptionLeaseRegistry) scheduleCleanup(key subscriptionLeaseKey, attempt int) {
	if attempt > 3 {
		m.logger.Warn("robot telemetry subscription cleanup exhausted retries", "robot_id", key.robotID, "topic", key.topic)
		return
	}
	time.AfterFunc(time.Duration(attempt)*time.Second, func() {
		m.mu.Lock()
		if len(m.leases[key]) > 0 || m.external[key] || !containsTopic(m.tunnel.Subscriptions(key.robotID), key.topic) {
			m.mu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		err := m.tunnel.Unsubscribe(ctx, key.robotID, key.topic)
		cancel()
		m.mu.Unlock()
		if err != nil {
			m.scheduleCleanup(key, attempt+1)
		}
	})
}

func (m *subscriptionLeaseRegistry) clearOwnersLocked(key subscriptionLeaseKey) {
	for _, lease := range m.leases[key] {
		if lease.timer != nil {
			lease.timer.Stop()
		}
	}
	delete(m.leases, key)
	delete(m.external, key)
}

func validLeaseOwner(owner string) bool {
	if len(owner) < 16 || len(owner) > maxSubscriptionOwnerLength {
		return false
	}
	for _, ch := range owner {
		if (ch < 'a' || ch > 'z') && (ch < 'A' || ch > 'Z') &&
			(ch < '0' || ch > '9') && ch != '-' && ch != '_' {
			return false
		}
	}
	return true
}

func containsTopic(topics []string, topic string) bool {
	for _, candidate := range topics {
		if candidate == topic {
			return true
		}
	}
	return false
}
