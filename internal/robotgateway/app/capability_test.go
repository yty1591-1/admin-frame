package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

func connectedRegistry(robotID string) *TunnelSessionRegistry {
	registry := NewTunnelSessionRegistry()
	registry.Connected(robotID)
	return registry
}

func mustManifest(t *testing.T, payload string) protocol.Manifest {
	t.Helper()
	manifest, err := protocol.ParseManifest([]byte(payload))
	if err != nil {
		t.Fatalf("解析清单失败: %v", err)
	}
	return manifest
}

func mustNegotiator(t *testing.T, registry *TunnelSessionRegistry, policy CapabilityPolicy) *CapabilityNegotiator {
	t.Helper()
	negotiator, err := NewCapabilityNegotiator(registry, policy)
	if err != nil {
		t.Fatalf("构造协商器失败: %v", err)
	}
	return negotiator
}

const capabilityManifest = `{"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588",
 "topics":[{"name":"/battery_state","dir":"read","scope":"state.subscribe"},
           {"name":"/cmd_vel_limited","dir":"write","scope":"motion.command"}],
 "services":[{"name":"/stand_up","scope":"body.stand","entry":"tunnel"}]}`

func TestNegotiateGrantsCandidates(t *testing.T) {
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	session := TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}

	grant, err := negotiator.Negotiate(context.Background(), session, mustManifest(t, capabilityManifest))
	if err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	if grant.Revision != "fnv1a:84ae266a5b320200" {
		t.Fatalf("revision 未原样回显: %q", grant.Revision)
	}
	if got := strings.Join(grant.Names(), ","); got != "state.subscribe,motion.command,body.stand" {
		t.Fatalf("授权集合错误（应按目录顺序）: %s", got)
	}
	if !registry.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("会话应记录 state.subscribe")
	}
	state, err := registry.Capability("robot-1")
	if err != nil || !state.Negotiated || state.Revision != grant.Revision {
		t.Fatalf("会话授权快照错误: %+v err=%v", state, err)
	}
}

// 契约 §5.4：granted 为空等价全部吊销，但会话仍算「已装载」。
func TestNegotiateEmptyCandidatesRevokes(t *testing.T) {
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	session := TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}
	empty := mustManifest(t, `{"op":"capability_manifest","schema":1,"revision":"fnv1a:0000000000000001","profile":"spike","topics":[]}`)

	grant, err := negotiator.Negotiate(context.Background(), session, empty)
	if err != nil {
		t.Fatalf("空清单不应报错: %v", err)
	}
	if len(grant.Granted) != 0 {
		t.Fatalf("空清单不应下发能力位: %v", grant.Names())
	}
	state, err := registry.Capability("robot-1")
	if err != nil || !state.Negotiated || len(state.Scopes) != 0 {
		t.Fatalf("会话应记录零权限: %+v err=%v", state, err)
	}
	if registry.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("零权限会话不应持有任何能力位")
	}
}

// 契约 §5.4 用例 6：未知 scope 忽略并记问题，其余照常生效。
func TestNegotiateDropsUnknownScopes(t *testing.T) {
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	session := TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}
	manifest := mustManifest(t, `{"op":"capability_manifest","schema":1,"revision":"fnv1a:0000000000000002","profile":"rk3588",
	 "topics":[{"name":"/battery_state","dir":"read","scope":"state.subscribe+drones.fly"}]}`)

	grant, err := negotiator.Negotiate(context.Background(), session, manifest)
	if err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	if got := strings.Join(grant.Names(), ","); got != "state.subscribe" {
		t.Fatalf("未知 scope 应被丢弃: %s", got)
	}
	if !strings.Contains(strings.Join(grant.Issues, "|"), "unknown scope: drones.fly") {
		t.Fatalf("应记录未知 scope: %v", grant.Issues)
	}
}

func TestScopePolicyAllowedListTrims(t *testing.T) {
	policy, err := NewScopePolicy([]string{"state.subscribe"}, nil)
	if err != nil {
		t.Fatalf("构造策略失败: %v", err)
	}
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, policy)
	grant, err := negotiator.Negotiate(context.Background(),
		TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}, mustManifest(t, capabilityManifest))
	if err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	if got := strings.Join(grant.Names(), ","); got != "state.subscribe" {
		t.Fatalf("白名单应裁剪到 state.subscribe，实际 %s", got)
	}
}

func TestScopePolicyDeniedListWins(t *testing.T) {
	policy, err := NewScopePolicy(nil, []string{"motion.command"})
	if err != nil {
		t.Fatalf("构造策略失败: %v", err)
	}
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, policy)
	grant, err := negotiator.Negotiate(context.Background(),
		TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}, mustManifest(t, capabilityManifest))
	if err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	if strings.Contains(strings.Join(grant.Names(), ","), "motion.command") {
		t.Fatalf("拒绝名单优先: %v", grant.Names())
	}
}

func TestNewScopePolicyRejectsUnknownScope(t *testing.T) {
	if _, err := NewScopePolicy([]string{"drones.fly"}, nil); !errors.Is(err, ErrUnknownScopePolicy) {
		t.Fatalf("未知 scope 应报错，实际 %v", err)
	}
}

// ack 必须用本次清单的 revision，不能沿用上一次的缓存值。
func TestNegotiateEchoesLatestRevision(t *testing.T) {
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	session := TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}
	if _, err := negotiator.Negotiate(context.Background(), session, mustManifest(t, capabilityManifest)); err != nil {
		t.Fatalf("首次授权失败: %v", err)
	}
	second := mustManifest(t, `{"op":"capability_manifest","schema":1,"revision":"fnv1a:00000000000000ff","profile":"rk3588",
	 "topics":[{"name":"/battery_state","dir":"read","scope":"state.subscribe"}]}`)
	grant, err := negotiator.Negotiate(context.Background(), session, second)
	if err != nil {
		t.Fatalf("二次授权失败: %v", err)
	}
	if grant.Revision != "fnv1a:00000000000000ff" {
		t.Fatalf("revision 应取最新清单: %q", grant.Revision)
	}
	state, _ := registry.Capability("robot-1")
	if state.Revision != "fnv1a:00000000000000ff" || len(state.Scopes) != 1 {
		t.Fatalf("会话应被覆盖式更新: %+v", state)
	}
}

func TestNegotiateProfileMismatchRecorded(t *testing.T) {
	registry := connectedRegistry("robot-1")
	if err := registry.HelloRecorded("robot-1", HelloInfo{ROSProfile: "rk3588", ProfileKnown: true}); err != nil {
		t.Fatalf("记录 hello 失败: %v", err)
	}
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	manifest := mustManifest(t, `{"op":"capability_manifest","schema":1,"revision":"fnv1a:0000000000000003","profile":"spike"}`)
	grant, err := negotiator.Negotiate(context.Background(), TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}, manifest)
	if err != nil {
		t.Fatalf("profile 不一致不应拒绝授权: %v", err)
	}
	if !strings.Contains(strings.Join(grant.Issues, "|"), "profile mismatch") {
		t.Fatalf("应记录 profile 不一致: %v", grant.Issues)
	}
}

func TestNegotiateRequiresConnectedSession(t *testing.T) {
	registry := NewTunnelSessionRegistry()
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	_, err := negotiator.Negotiate(context.Background(),
		TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}, mustManifest(t, capabilityManifest))
	if !errors.Is(err, ErrCapabilityDenied) {
		t.Fatalf("离线会话应拒绝授权，实际 %v", err)
	}
}

func TestNegotiateAllowsEmptyTenant(t *testing.T) {
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	grant, err := negotiator.Negotiate(context.Background(),
		TunnelSessionContext{RobotID: "robot-1"}, mustManifest(t, capabilityManifest))
	if err != nil {
		t.Fatalf("无租户设备应可协商授权: %v", err)
	}
	if len(grant.Granted) == 0 {
		t.Fatal("期望下发能力位")
	}
}

func TestRevokeClearsGrantedScopes(t *testing.T) {
	registry := connectedRegistry("robot-1")
	negotiator := mustNegotiator(t, registry, ScopePolicy{})
	session := TunnelSessionContext{RobotID: "robot-1", TenantID: "tenant-1"}
	if _, err := negotiator.Negotiate(context.Background(), session, mustManifest(t, capabilityManifest)); err != nil {
		t.Fatalf("授权失败: %v", err)
	}
	if err := negotiator.Revoke("robot-1"); err != nil {
		t.Fatalf("吊销失败: %v", err)
	}
	if registry.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("吊销后不应持有能力位")
	}
	state, err := registry.Capability("robot-1")
	if err != nil || state.Revision != "fnv1a:84ae266a5b320200" {
		t.Fatalf("吊销应保留 revision: %+v err=%v", state, err)
	}
}
