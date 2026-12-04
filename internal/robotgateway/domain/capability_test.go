package domain

import (
	"errors"
	"reflect"
	"testing"
)

func TestParseScopesRejectsUnknownAndCanonicalizes(t *testing.T) {
	got, err := ParseScopes([]string{" body.stand ", "state.subscribe", "body.stand"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Scope{ScopeBodyStand, ScopeStateSubscribe}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseScopes() = %v, want %v", got, want)
	}
	if _, err := ParseScopes([]string{"state.subscribe", "future.scope"}); !errors.Is(err, ErrUnknownScope) {
		t.Fatalf("ParseScopes unknown error = %v", err)
	}
	if _, err := ParseScopes([]string{" "}); !errors.Is(err, ErrUnknownScope) {
		t.Fatalf("ParseScopes blank error = %v", err)
	}
	if _, err := ParseScopes(nil); !errors.Is(err, ErrEmptyScope) {
		t.Fatalf("ParseScopes empty error = %v", err)
	}
}

func TestIntersectScopesUsesOnlyAuthorizedCapabilities(t *testing.T) {
	got, err := IntersectScopes([]string{"state.subscribe", "body.stand"}, []string{"body.stand"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []Scope{ScopeBodyStand}) {
		t.Fatalf("IntersectScopes() = %v", got)
	}
	if _, err := IntersectScopes([]string{"state.subscribe"}, []string{"body.stand"}); !errors.Is(err, ErrEmptyScope) {
		t.Fatalf("empty intersection error = %v", err)
	}
	if _, err := IntersectScopes([]string{"state.subscribe"}, []string{"future.scope"}); !errors.Is(err, ErrUnknownScope) {
		t.Fatalf("unknown authorized error = %v", err)
	}
}

// TestAllScopesStaysInSyncWithCatalog 防止 scopeOrder 与 scopeCatalog 漂移。
//
// 两者分离是为了让 AllScopes 有稳定顺序，但新增 scope 时极易只改一处；
// 这里双向断言：数量一致、每个声明值都被 ParseScopes 接受。
func TestAllScopesStaysInSyncWithCatalog(t *testing.T) {
	scopes := AllScopes()
	if len(scopes) != len(scopeCatalog) {
		t.Fatalf("AllScopes 有 %d 个，scopeCatalog 有 %d 个", len(scopes), len(scopeCatalog))
	}
	if len(scopes) != len(AllScopes()) {
		t.Fatal("AllScopes 返回长度不稳定")
	}
	seen := make(map[Scope]struct{}, len(scopes))
	for _, scope := range scopes {
		if _, dup := seen[scope]; dup {
			t.Fatalf("scope %q 在 AllScopes 中重复", scope)
		}
		seen[scope] = struct{}{}
		if _, err := ParseScopes([]string{string(scope)}); err != nil {
			t.Fatalf("scope %q 未被 ParseScopes 接受: %v", scope, err)
		}
	}
	for scope := range scopeCatalog {
		if _, ok := seen[scope]; !ok {
			t.Fatalf("scopeCatalog 中的 %q 未出现在 AllScopes", scope)
		}
	}
}

// TestAllScopesReturnsCopy 保证调用方改动返回值不会污染包内状态。
func TestAllScopesReturnsCopy(t *testing.T) {
	first := AllScopes()
	if len(first) == 0 {
		t.Fatal("AllScopes 不应为空")
	}
	first[0] = Scope("mutated.scope")
	if AllScopes()[0] == Scope("mutated.scope") {
		t.Fatal("AllScopes 必须返回副本")
	}
}

func TestControlActionsMappedInResourceCatalog(t *testing.T) {
	seen := make(map[string]struct{}, len(controlActionCatalog))
	for _, spec := range ControlActions() {
		if spec.Action == "" || spec.Resource == "" {
			t.Fatalf("invalid control action %#v", spec)
		}
		if _, dup := seen[spec.Action]; dup {
			t.Fatalf("duplicate action %q", spec.Action)
		}
		seen[spec.Action] = struct{}{}
		binding, ok := ResourceBindingOf(spec.Resource)
		if !ok {
			t.Fatalf("action %q maps to unregistered resource %q", spec.Action, spec.Resource)
		}
		if binding.Scope != spec.Scope {
			t.Fatalf("action %q scope=%q resource scope=%q", spec.Action, spec.Scope, binding.Scope)
		}
	}
}

func TestAuthorizeResource(t *testing.T) {
	tests := []struct {
		name     string
		resource string
		entry    EntryPoint
		scopes   []Scope
		want     error
	}{
		{"allowed", "/stand_up", EntryPointLAN, []Scope{ScopeBodyStand}, nil},
		{"scope denied", "/stand_up", EntryPointLAN, []Scope{ScopeStateSubscribe}, ErrScopeDenied},
		{"tunnel only", "/connect", EntryPointLAN, []Scope{ScopeBodyConnect}, ErrEntryPointDenied},
		{"tunnel allowed", "/connect", EntryPointTunnel, []Scope{ScopeBodyConnect}, nil},
		{"unknown resource", "/not-mapped", EntryPointLAN, []Scope{ScopeBodyStand}, ErrResourceNotFound},
		{"unknown token scope", "/stand_up", EntryPointLAN, []Scope{Scope("future.scope")}, ErrUnknownScope},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := AuthorizeResource(tt.resource, tt.entry, tt.scopes)
			if !errors.Is(err, tt.want) {
				t.Fatalf("AuthorizeResource() error = %v, want %v", err, tt.want)
			}
		})
	}
}
