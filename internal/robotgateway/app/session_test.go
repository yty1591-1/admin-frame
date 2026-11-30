package app

import (
	"errors"
	"testing"
)

func TestTunnelSessionRequiresProvisionedKeys(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	if _, err := registry.Ready("robot-1"); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("offline error = %v", err)
	}
	registry.Connected("robot-1")
	if _, err := registry.Ready("robot-1"); !errors.Is(err, ErrKeysNotReady) {
		t.Fatalf("unprovisioned error = %v", err)
	}
	if err := registry.KeysProvisioned("robot-1", "set-v1"); err != nil {
		t.Fatal(err)
	}
	state, err := registry.Ready("robot-1")
	if err != nil || state.KeySetVersion != "set-v1" {
		t.Fatalf("ready state = %+v, %v", state, err)
	}
	registry.Disconnected("robot-1")
	if _, err := registry.Ready("robot-1"); !errors.Is(err, ErrSessionUnavailable) {
		t.Fatalf("disconnected error = %v", err)
	}
}
