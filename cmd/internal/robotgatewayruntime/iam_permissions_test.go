package robotgatewayruntime

import (
	"context"
	"testing"

	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/iam/catalog"
	iamdomain "github.com/admin-frame/admin-frame/internal/iam/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

type snapshotStub struct {
	snapshot *iamdomain.SubjectSnapshot
	err      error
}

func (s snapshotStub) Load(context.Context, iamdomain.SubjectQuery) (*iamdomain.SubjectSnapshot, error) {
	return s.snapshot, s.err
}

func TestIAMPermissionProviderMapsOnlyGrantedRobotScopes(t *testing.T) {
	provider := IAMPermissionProvider{Snapshots: snapshotStub{snapshot: &iamdomain.SubjectSnapshot{
		Channel: iamdomain.ChannelBiz, SubjectID: "operator", MerchantID: "tenant",
		Permissions: []iam.PermissionCode{"robot:state:read", "robot:body:stand"},
	}}}
	scopes, err := provider.AuthorizedScopes(context.Background(), "operator", "tenant", "robot-1")
	if err != nil || len(scopes) != 2 {
		t.Fatalf("scopes=%v err=%v", scopes, err)
	}
	got := map[string]bool{}
	for _, scope := range scopes {
		got[scope] = true
	}
	if !got[string(domain.ScopeStateRead)] || !got[string(domain.ScopeBodyStand)] {
		t.Fatalf("unexpected scopes: %v", scopes)
	}
}

func TestIAMPermissionProviderRejectsMismatchedSnapshot(t *testing.T) {
	provider := IAMPermissionProvider{Snapshots: snapshotStub{snapshot: &iamdomain.SubjectSnapshot{
		Channel: iamdomain.ChannelBiz, SubjectID: "another", MerchantID: "tenant",
	}}}
	if _, err := provider.AuthorizedScopes(context.Background(), "operator", "tenant", "robot-1"); err == nil {
		t.Fatal("expected fail-closed snapshot validation")
	}
}

// TestRobotScopeCatalogCoversEveryScope 钉住 scope 与权限码目录的对应关系。
//
// 17 条能力授权码与 domain.Scope 是一一对应的契约：少了任何一侧，
// 签发的 token 就会拿到一个永远无法被授予的 scope（恒 403），
// 或者目录里残留一条无 scope 消费方的死权限点。
// 这些码必须 channel=biz 且 active：B 端操作员才是实际控制机器人的主体，
// deprecated 会让 validateGrant 直接拒绝授予。
func TestRobotScopeCatalogCoversEveryScope(t *testing.T) {
	assertCatalogEntry := func(code iam.PermissionCode) {
		t.Helper()
		entry, ok := catalog.ByCode(code)
		if !ok {
			t.Fatalf("权限码 %q 不在 IAM 目录中", code)
		}
		if entry.Channel != catalog.ChannelBiz {
			t.Fatalf("权限码 %q 的 channel=%q，scope 授权码必须是 biz", code, entry.Channel)
		}
		if entry.Status != catalog.StatusActive {
			t.Fatalf("权限码 %q 的 status=%q，必须是 active 才允许新授", code, entry.Status)
		}
	}

	scopes := domain.AllScopes()
	if len(scopes) != len(robotScopes) {
		t.Fatalf("domain 有 %d 个 scope，映射表有 %d 条", len(scopes), len(robotScopes))
	}
	for _, scope := range scopes {
		code, ok := robotScopes[scope]
		if !ok {
			t.Fatalf("scope %q 缺少权限码映射", scope)
		}
		assertCatalogEntry(code)
	}

	// 反向：映射表不得包含 domain 未声明的 scope，也不得重复映射同一权限码。
	declared := make(map[domain.Scope]struct{}, len(scopes))
	for _, scope := range scopes {
		declared[scope] = struct{}{}
	}
	seenCode := make(map[iam.PermissionCode]domain.Scope, len(robotScopes))
	for scope, code := range robotScopes {
		if _, ok := declared[scope]; !ok {
			t.Fatalf("映射表包含未声明的 scope %q", scope)
		}
		if first, dup := seenCode[code]; dup {
			t.Fatalf("scope %q 与 %q 映射到同一权限码 %q", first, scope, code)
		}
		seenCode[code] = scope
	}
}
