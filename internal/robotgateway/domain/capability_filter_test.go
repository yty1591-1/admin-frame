package domain

import (
	"reflect"
	"testing"
)

func TestFilterKnownScopesKeepsKnownAndReportsUnknown(t *testing.T) {
	known, unknown := FilterKnownScopes([]string{
		"body.stand", "future.scope", " state.read ", "future.scope", "", "body.stand",
	})
	wantKnown := []Scope{ScopeStateRead, ScopeBodyStand}
	if !reflect.DeepEqual(known, wantKnown) {
		t.Fatalf("known = %v, want %v", known, wantKnown)
	}
	wantUnknown := []string{"future.scope"}
	if !reflect.DeepEqual(unknown, wantUnknown) {
		t.Fatalf("unknown = %v, want %v", unknown, wantUnknown)
	}
}

func TestFilterKnownScopesEmptyInput(t *testing.T) {
	known, unknown := FilterKnownScopes(nil)
	if len(known) != 0 || len(unknown) != 0 {
		t.Fatalf("FilterKnownScopes(nil) = %v, %v", known, unknown)
	}
}

func TestResourceBindingOf(t *testing.T) {
	binding, ok := ResourceBindingOf("/control/mode")
	if !ok {
		t.Fatal("expected /control/mode to be registered")
	}
	if binding.Scope != ScopeControlMode || !binding.TunnelOnly {
		t.Fatalf("unexpected binding: %+v", binding)
	}
	if _, ok := ResourceBindingOf("/not-mapped"); ok {
		t.Fatal("expected /not-mapped to be unknown")
	}
}
