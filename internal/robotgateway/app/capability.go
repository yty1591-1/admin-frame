package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

var (
	// ErrCapabilityDenied 表示授权无法装载（会话失效或策略不可用）。
	ErrCapabilityDenied = errors.New("robotgateway: capability negotiation denied")
	// ErrUnknownScopePolicy 表示策略配置里出现未登记的能力位。
	ErrUnknownScopePolicy = errors.New("robotgateway: unknown scope in capability policy")
)

// CapabilityPolicy 决定某台设备本次会话实际下发的能力位。
//
// 入参 candidates 已按「清单声明 ∩ 平台目录」过滤，实现只需再叠加
// 租户/工单维度的限制；返回值仍会被协商器与候选集求交，
// 因此策略多给不会造成越权下发。
type CapabilityPolicy interface {
	GrantedScopes(ctx context.Context, robotID, tenantID string, candidates []domain.Scope) ([]domain.Scope, error)
}

// ScopePolicy 是基于显式白名单/拒绝名单的裁剪策略。
//
// Allowed 为空表示不额外限制（等价候选集），Denied 优先于 Allowed。
// 工单系统接入前，默认策略就是 NewScopePolicy(nil, nil)：
// 候选集全量下发，只受设备清单与平台目录约束（规划 DD-4 的默认假设）。
type ScopePolicy struct {
	allowed map[domain.Scope]struct{}
	denied  map[domain.Scope]struct{}
}

// NewScopePolicy 构造裁剪策略；名单里出现未登记 scope 直接报错。
func NewScopePolicy(allowed, denied []string) (ScopePolicy, error) {
	allowedSet, err := scopeSet(allowed)
	if err != nil {
		return ScopePolicy{}, err
	}
	deniedSet, err := scopeSet(denied)
	if err != nil {
		return ScopePolicy{}, err
	}
	return ScopePolicy{allowed: allowedSet, denied: deniedSet}, nil
}

func scopeSet(values []string) (map[domain.Scope]struct{}, error) {
	if len(values) == 0 {
		return nil, nil
	}
	known, unknown := domain.FilterKnownScopes(values)
	if len(unknown) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrUnknownScopePolicy, strings.Join(unknown, ","))
	}
	set := make(map[domain.Scope]struct{}, len(known))
	for _, scope := range known {
		set[scope] = struct{}{}
	}
	return set, nil
}

// GrantedScopes 实现 CapabilityPolicy。
func (p ScopePolicy) GrantedScopes(_ context.Context, _, _ string, candidates []domain.Scope) ([]domain.Scope, error) {
	out := make([]domain.Scope, 0, len(candidates))
	for _, scope := range candidates {
		if len(p.allowed) > 0 {
			if _, ok := p.allowed[scope]; !ok {
				continue
			}
		}
		if _, denied := p.denied[scope]; denied {
			continue
		}
		out = append(out, scope)
	}
	return out, nil
}

// CapabilityGrant 是一次授权装载的结果。
type CapabilityGrant struct {
	// Revision 是设备清单摘要，必须原样回显到 capability_ack。
	Revision string
	// Granted 是实际下发的能力位（按目录顺序）。
	Granted []domain.Scope
	// Issues 是本次装载发现的契约偏差，供日志与台账展示。
	Issues []string
}

// Names 返回能力位的字符串形式，供帧渲染使用。
func (g CapabilityGrant) Names() []string {
	out := make([]string, len(g.Granted))
	for i, scope := range g.Granted {
		out[i] = string(scope)
	}
	return out
}

// CapabilityNegotiator 把设备清单裁剪成可下发的能力位并写入会话状态。
type CapabilityNegotiator struct {
	sessions *TunnelSessionRegistry
	policy   CapabilityPolicy
}

// NewCapabilityNegotiator 构造授权协商器。
func NewCapabilityNegotiator(sessions *TunnelSessionRegistry, policy CapabilityPolicy) (*CapabilityNegotiator, error) {
	if sessions == nil || policy == nil {
		return nil, errors.New("robotgateway: capability negotiator dependencies required")
	}
	return &CapabilityNegotiator{sessions: sessions, policy: policy}, nil
}

// Negotiate 校验清单、裁剪授权并覆盖写入会话状态。
//
// 三步顺序不可交换：
//  1. 候选集 = 清单声明 ∩ 平台目录（未知 scope 记问题后丢弃）；
//  2. 策略裁剪 = 候选集经 CapabilityPolicy（租户/工单维度）；
//  3. 会话写入 = 结果与候选集再求交，空集也写入（等价吊销）。
//
// revision 一律取本次清单的值，不使用缓存：ack 回显旧摘要会让设备
// 判为 internal 并保持旧授权，属于最难排查的一类错配。
func (n *CapabilityNegotiator) Negotiate(ctx context.Context, session TunnelSessionContext, manifest protocol.Manifest) (CapabilityGrant, error) {
	// tenant 可为空（与 SN 发号未绑商户一致）；仅 robot_id 为硬前置。
	if strings.TrimSpace(session.RobotID) == "" {
		return CapabilityGrant{}, ErrCapabilityDenied
	}
	grant := CapabilityGrant{Revision: manifest.Revision, Issues: manifest.Issues}

	if state, ok := n.sessions.Snapshot(session.RobotID); ok && state.ProfileKnown && manifest.Profile != "" && !strings.EqualFold(state.ROSProfile, manifest.Profile) {
		grant.Issues = append(grant.Issues, "capability_manifest profile mismatch: hello="+state.ROSProfile+" manifest="+manifest.Profile)
	}

	candidates, unknown := domain.FilterKnownScopes(manifest.CandidateScopes())
	for _, name := range unknown {
		grant.Issues = append(grant.Issues, "capability_manifest unknown scope: "+name)
	}

	chosen, err := n.policy.GrantedScopes(ctx, session.RobotID, session.TenantID, candidates)
	if err != nil {
		return CapabilityGrant{}, fmt.Errorf("%w: policy: %w", ErrCapabilityDenied, err)
	}
	allowed := make(map[domain.Scope]struct{}, len(candidates))
	for _, scope := range candidates {
		allowed[scope] = struct{}{}
	}
	for _, scope := range chosen {
		if _, ok := allowed[scope]; ok {
			grant.Granted = append(grant.Granted, scope)
		}
	}

	if err := n.sessions.CapabilitiesGranted(session.RobotID, manifest.Revision, grant.Names(), manifest.ReadTopics()); err != nil {
		return CapabilityGrant{}, fmt.Errorf("%w: %w", ErrCapabilityDenied, err)
	}
	return grant, nil
}

// Revoke 清空会话授权（等价于下发 granted:[]）。
//
// 与数据面的关系见契约 §8.4：设备不在推送路径复核 scope，
// 已建立的订阅仍会推送，撤权必须同时 unsubscribe。
func (n *CapabilityNegotiator) Revoke(robotID string) error {
	state, err := n.sessions.Capability(robotID)
	if err != nil {
		return err
	}
	return n.sessions.CapabilitiesGranted(robotID, state.Revision, nil, state.ReadTopics)
}
