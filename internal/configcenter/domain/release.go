package domain

import (
	"fmt"
	"strings"
	"time"
)

// ReleaseStatus 是发布单状态。
type ReleaseStatus string

// 发布单状态枚举。
const (
	ReleaseStatusDraft      ReleaseStatus = "draft"
	ReleaseStatusActive     ReleaseStatus = "active"
	ReleaseStatusSuperseded ReleaseStatus = "superseded"
	ReleaseStatusRolledBack ReleaseStatus = "rolled_back"
	ReleaseStatusCancelled  ReleaseStatus = "cancelled"
)

// Valid 判断发布状态枚举合法性。
func (s ReleaseStatus) Valid() bool {
	switch s {
	case ReleaseStatusDraft, ReleaseStatusActive, ReleaseStatusSuperseded,
		ReleaseStatusRolledBack, ReleaseStatusCancelled:
		return true
	default:
		return false
	}
}

// releaseTransitions 是发布单状态迁移矩阵。
//
// active 只能通过 pointer CAS 切换为 superseded / rolled_back。
var releaseTransitions = map[ReleaseStatus][]ReleaseStatus{
	ReleaseStatusDraft:      {ReleaseStatusActive, ReleaseStatusCancelled},
	ReleaseStatusActive:     {ReleaseStatusSuperseded, ReleaseStatusRolledBack},
	ReleaseStatusSuperseded: {},
	ReleaseStatusRolledBack: {},
	ReleaseStatusCancelled:  {},
}

// CanTransitionTo 判断发布状态迁移是否合法。
func (s ReleaseStatus) CanTransitionTo(target ReleaseStatus) bool {
	for _, allowed := range releaseTransitions[s] {
		if allowed == target {
			return true
		}
	}
	return false
}

// ReleaseStrategy 是发布策略。
//
// M1 只实现 StrategyAll：发布即切换 env+namespace 的生效指针，读路径不做目标匹配。
// 其余取值是 P1 的契约占位（config-center-plan §4.2.2 / §6.6），服务端不会签发；
// 保留枚举是为了让 P1 上线时只做加法，不破坏已生成的客户端类型。
type ReleaseStrategy string

// 灰度策略枚举。
const (
	StrategyAll          ReleaseStrategy = "all"
	StrategyPercentage   ReleaseStrategy = "percentage"
	StrategyTenantList   ReleaseStrategy = "tenant_list"
	StrategyChannelList  ReleaseStrategy = "channel_list"
	StrategyInstanceList ReleaseStrategy = "instance_list"
)

// Valid 判断灰度策略枚举合法性。
func (s ReleaseStrategy) Valid() bool {
	switch s {
	case StrategyAll, StrategyPercentage, StrategyTenantList, StrategyChannelList, StrategyInstanceList:
		return true
	default:
		return false
	}
}

// Release 是不可变发布快照头；内容由 ReleaseItem 固定。
type Release struct {
	ID                int64
	Env               string
	Namespace         string
	ReleaseNo         int64
	Name              string
	Description       string
	Status            ReleaseStatus
	Strategy          ReleaseStrategy
	TargetRuleJSON    string
	SnapshotHash      string
	SnapshotSize      int
	SnapshotSignature string
	SnapshotKeyID     string
	BasedOnReleaseID  *int64
	CreatedBy         string
	SubmittedBy       string
	ApprovedBy        string
	ApprovedAt        *time.Time
	PublishedAt       *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	// ItemCount 是快照成员条数。不落库，由创建与读取路径填充。
	ItemCount int
}

// ReleaseListFilter 是发布单列表过滤条件（CC-R-16）。
//
// Keyword 对 Name / Description 做大小写不敏感子串匹配；Owner 精确匹配 CreatedBy。
type ReleaseListFilter struct {
	Env       string
	Namespace string
	Status    ReleaseStatus
	Keyword   string
	Owner     string
}

// Validate 校验发布单的不变量。
func (r Release) Validate() error {
	if r.ID <= 0 {
		return fmt.Errorf("configcenter: release id is required")
	}
	if !ValidEnv(r.Env) {
		return fmt.Errorf("configcenter: invalid env %q", r.Env)
	}
	if !ValidNamespace(r.Namespace) {
		return fmt.Errorf("configcenter: invalid namespace %q", r.Namespace)
	}
	if r.ReleaseNo < 1 {
		return fmt.Errorf("configcenter: release_no must be >= 1")
	}
	if strings.TrimSpace(r.Name) == "" || len(r.Name) > MaxReleaseName {
		return fmt.Errorf("configcenter: name is required and must not exceed %d bytes", MaxReleaseName)
	}
	if !r.Status.Valid() {
		return fmt.Errorf("configcenter: invalid release status %q", r.Status)
	}
	if !r.Strategy.Valid() {
		return fmt.Errorf("configcenter: invalid strategy %q", r.Strategy)
	}
	if err := validateJSON(r.TargetRuleJSON); err != nil {
		return fmt.Errorf("configcenter: target_rule_json: %w", err)
	}
	if r.Strategy != StrategyAll && strings.TrimSpace(r.TargetRuleJSON) == "" {
		return fmt.Errorf("configcenter: target_rule_json is required for strategy %q", r.Strategy)
	}
	if !ValidSHA256(r.SnapshotHash) {
		return fmt.Errorf("configcenter: snapshot_hash must be 64 lowercase hex characters")
	}
	if r.SnapshotSize < 0 {
		return fmt.Errorf("configcenter: snapshot_size must be >= 0")
	}
	if (r.SnapshotSignature == "") != (r.SnapshotKeyID == "") {
		return fmt.Errorf("configcenter: snapshot_signature and snapshot_key_id must be set together")
	}
	if strings.TrimSpace(r.CreatedBy) == "" {
		return fmt.Errorf("configcenter: created_by is required")
	}
	if r.CreatedAt.IsZero() || r.UpdatedAt.IsZero() {
		return fmt.Errorf("configcenter: created_at and updated_at are required")
	}
	return nil
}

// ReleaseItem 是发布快照中的一条键版本映射。
type ReleaseItem struct {
	ReleaseID   int64
	ItemID      int64
	ItemVersion int64
	ConfigKey   string
	ValueHash   string
}

// Validate 校验快照条目的不变量。
func (i ReleaseItem) Validate() error {
	if i.ReleaseID <= 0 || i.ItemID <= 0 {
		return fmt.Errorf("configcenter: release_id and item_id are required")
	}
	if i.ItemVersion < 1 {
		return fmt.Errorf("configcenter: item_version must be >= 1")
	}
	if !ValidKey(i.ConfigKey) {
		return fmt.Errorf("configcenter: invalid config_key %q", i.ConfigKey)
	}
	if !ValidSHA256(i.ValueHash) {
		return fmt.Errorf("configcenter: value_hash must be 64 lowercase hex characters")
	}
	return nil
}

// ReviewDecision 是密钥审批结论。
type ReviewDecision string

// 审批结论枚举。
const (
	DecisionApproved ReviewDecision = "approved"
	DecisionRejected ReviewDecision = "rejected"
)

// Valid 判断审批结论合法性。
func (d ReviewDecision) Valid() bool {
	return d == DecisionApproved || d == DecisionRejected
}
