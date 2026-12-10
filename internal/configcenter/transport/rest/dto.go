package rest

import (
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
)

// 配置中心 HTTP 契约结构。Handler 只做解析、映射和响应，不在方法里内嵌这些类型。

type namespaceView struct {
	Namespace string `json:"namespace"`
	Title     string `json:"title"`
	KeyCount  int    `json:"key_count"`
}

type namespaceListResponse struct {
	Items []namespaceView `json:"items"`
	Total int             `json:"total"`
}

type overviewResponse struct {
	ItemTotal       int `json:"item_total"`
	Namespaces      int `json:"namespaces"`
	ActiveSecrets   int `json:"active_secrets"`
	PendingReleases int `json:"pending_releases"`
}

type declaredKeyView struct {
	Key          string   `json:"key"`
	Group        string   `json:"group"`
	ValueType    string   `json:"value_type"`
	Default      string   `json:"default,omitempty"`
	Description  string   `json:"description"`
	Owner        string   `json:"owner"`
	ReloadMode   string   `json:"reload_mode"`
	HotWhitelist bool     `json:"hot_whitelist"`
	Sensitive    bool     `json:"sensitive"`
	Required     bool     `json:"required"`
	Deprecated   bool     `json:"deprecated"`
	Enum         []string `json:"enum,omitempty"`
	RelatedKeys  []string `json:"related_keys,omitempty"`
}

type declaredKeyListResponse struct {
	Items []declaredKeyView `json:"items"`
	Total int               `json:"total"`
}

// itemResponse 是配置键元数据视图；value / value_hash 仅在详情与
// 非敏感场景出现，敏感项不得输出 value。
type itemResponse struct {
	ID             int64   `json:"id"`
	Env            string  `json:"env"`
	Namespace      string  `json:"namespace"`
	Key            string  `json:"key"`
	ValueType      string  `json:"value_type"`
	Description    string  `json:"description"`
	Owner          string  `json:"owner"`
	Status         string  `json:"status"`
	CurrentVersion int64   `json:"current_version"`
	Version        int64   `json:"version"`
	Sensitive      bool    `json:"sensitive"`
	ExpiresAt      *string `json:"expires_at"`
	CreatedBy      string  `json:"created_by"`
	UpdatedBy      string  `json:"updated_by"`
	CreatedAt      string  `json:"created_at"`
	UpdatedAt      string  `json:"updated_at"`
	ValueHash      string  `json:"value_hash,omitempty"`
	Value          *string `json:"value,omitempty"`
}

type itemListResponse struct {
	Items    []itemResponse `json:"items"`
	Total    int            `json:"total"`
	Page     int            `json:"page"`
	PageSize int            `json:"page_size"`
}

type createItemRequest struct {
	Env           string     `json:"env"`
	Namespace     string     `json:"namespace"`
	Key           string     `json:"key"`
	Value         *string    `json:"value"`
	Description   string     `json:"description"`
	Owner         string     `json:"owner"`
	Status        string     `json:"status"`
	ExpiresAt     *time.Time `json:"expires_at"`
	ChangeSummary string     `json:"change_summary"`
}

type updateValueRequest struct {
	Value           *string `json:"value"`
	ChangeSummary   string  `json:"change_summary"`
	ExpectedVersion *int64  `json:"expected_version"`
}

type transitionItemRequest struct {
	To              string `json:"to"`
	ExpectedVersion *int64 `json:"expected_version"`
	Reason          string `json:"reason"`
}

type itemVersionResponse struct {
	ID            int64   `json:"id"`
	ItemID        int64   `json:"item_id"`
	Version       int64   `json:"version"`
	ValueHash     string  `json:"value_hash"`
	ChangeSummary string  `json:"change_summary"`
	CreatedBy     string  `json:"created_by"`
	CreatedAt     string  `json:"created_at"`
	Value         *string `json:"value,omitempty"`
}

type versionListResponse struct {
	Items    []itemVersionResponse `json:"items"`
	Total    int                   `json:"total"`
	Page     int                   `json:"page"`
	PageSize int                   `json:"page_size"`
}

type releaseResponse struct {
	ID                int64             `json:"id"`
	Env               string            `json:"env"`
	Namespace         string            `json:"namespace"`
	ReleaseNo         int64             `json:"release_no"`
	Name              string            `json:"name"`
	Description       string            `json:"description"`
	Status            string            `json:"status"`
	Strategy          string            `json:"strategy"`
	TargetRuleJSON    string            `json:"target_rule_json"`
	SnapshotHash      string            `json:"snapshot_hash"`
	SnapshotSize      int               `json:"snapshot_size"`
	SnapshotKeyID     string            `json:"snapshot_key_id,omitempty"`
	SnapshotSignature string            `json:"snapshot_signature,omitempty"`
	BasedOnReleaseID  *int64            `json:"based_on_release_id"`
	CreatedBy         string            `json:"created_by"`
	PublishedAt       *string           `json:"published_at"`
	CreatedAt         string            `json:"created_at"`
	UpdatedAt         string            `json:"updated_at"`
	ItemCount         int               `json:"item_count"`
	Items             []releaseItemView `json:"items,omitempty"`
}

type releaseItemView struct {
	ItemID      int64  `json:"item_id"`
	ItemVersion int64  `json:"item_version"`
	ConfigKey   string `json:"config_key"`
	ValueHash   string `json:"value_hash"`
}

type releaseListResponse struct {
	Items    []releaseResponse `json:"items"`
	Total    int               `json:"total"`
	Page     int               `json:"page"`
	PageSize int               `json:"page_size"`
}

type releaseEntryRequest struct {
	ItemID      int64 `json:"item_id"`
	ItemVersion int64 `json:"item_version"`
}

type createReleaseRequest struct {
	Env              string                `json:"env"`
	Namespace        string                `json:"namespace"`
	Name             string                `json:"name"`
	Description      string                `json:"description"`
	Strategy         string                `json:"strategy"`
	TargetRuleJSON   string                `json:"target_rule_json"`
	Entries          []releaseEntryRequest `json:"entries"`
	BasedOnReleaseID *int64                `json:"based_on_release_id"`
}

type cancelReleaseRequest struct {
	Reason string `json:"reason"`
}

type publishRequest struct {
	ExpectedPointerVersion *int64 `json:"expected_pointer_version"`
}

type rollbackRequest struct {
	ExpectedPointerVersion *int64 `json:"expected_pointer_version"`
	Reason                 string `json:"reason"`
}

type secretResponse struct {
	ID                 int64   `json:"id"`
	Env                string  `json:"env"`
	Namespace          string  `json:"namespace"`
	Name               string  `json:"name"`
	Description        string  `json:"description"`
	Owner              string  `json:"owner"`
	Status             string  `json:"status"`
	ActiveVersion      *int64  `json:"active_version"`
	Version            int64   `json:"version"`
	Fingerprint        string  `json:"fingerprint"`
	RotateIntervalDays int     `json:"rotate_interval_days"`
	DualVersion        bool    `json:"dual_version"`
	Algorithm          string  `json:"algorithm"`
	LastRotatedAt      *string `json:"last_rotated_at"`
	ExpiresAt          *string `json:"expires_at"`
	CreatedBy          string  `json:"created_by"`
	UpdatedBy          string  `json:"updated_by"`
	CreatedAt          string  `json:"created_at"`
	UpdatedAt          string  `json:"updated_at"`
}

type secretListResponse struct {
	Items    []secretResponse `json:"items"`
	Total    int              `json:"total"`
	Page     int              `json:"page"`
	PageSize int              `json:"page_size"`
}

type createSecretRequest struct {
	Env                string     `json:"env"`
	Namespace          string     `json:"namespace"`
	Name               string     `json:"name"`
	Description        string     `json:"description"`
	Owner              string     `json:"owner"`
	Plaintext          string     `json:"plaintext"`
	DualVersion        bool       `json:"dual_version"`
	RotateIntervalDays int        `json:"rotate_interval_days"`
	ExpiresAt          *time.Time `json:"expires_at"`
}

// rotateRequest 是轮换请求解析后的材料。文件内容只留在 Plaintext，不进入响应。
type rotateRequest struct {
	Source    string
	Plaintext string
	Reason    string
	FileName  string
}

type rotateJSONRequest struct {
	Source    string `json:"source"`
	Plaintext string `json:"plaintext"`
	Reason    string `json:"reason"`
}

type revokeSecretRequest struct {
	Comment string `json:"comment"`
}

type secretVersionResponse struct {
	Version     int64   `json:"version"`
	Fingerprint string  `json:"fingerprint"`
	Status      string  `json:"status"`
	Algorithm   string  `json:"algorithm"`
	CreatedBy   string  `json:"created_by"`
	CreatedAt   string  `json:"created_at"`
	RevokedAt   *string `json:"revoked_at"`
}

type secretVersionListResponse struct {
	Items    []secretVersionResponse `json:"items"`
	Total    int                     `json:"total"`
	Page     int                     `json:"page"`
	PageSize int                     `json:"page_size"`
}

type activateSecretVersionRequest struct {
	BreakGlass       bool   `json:"break_glass"`
	BreakGlassReason string `json:"break_glass_reason"`
}

type secretGrantResponse struct {
	ID              int64   `json:"id"`
	Env             string  `json:"env"`
	Namespace       string  `json:"namespace"`
	ServiceIdentity string  `json:"service_identity"`
	Permission      string  `json:"permission"`
	ExpiresAt       *string `json:"expires_at"`
	CreatedBy       string  `json:"created_by"`
	CreatedAt       string  `json:"created_at"`
}

type secretGrantListResponse struct {
	Items []secretGrantResponse `json:"items"`
	Total int                   `json:"total"`
}

type secretAccessView struct {
	OccurredAt      string `json:"occurred_at"`
	ServiceIdentity string `json:"service_identity"`
	SecretName      string `json:"secret_name"`
	SecretVersion   int64  `json:"secret_version"`
	Result          string `json:"result"`
	TraceID         string `json:"trace_id"`
}

type secretAccessListResponse struct {
	Items    []secretAccessView `json:"items"`
	Total    int                `json:"total"`
	Page     int                `json:"page"`
	PageSize int                `json:"page_size"`
}

type resolvedSecretView struct {
	Name           string  `json:"name"`
	Version        int64   `json:"version"`
	Value          string  `json:"value"`
	LeaseExpiresAt string  `json:"lease_expires_at"`
	GraceVersion   *int64  `json:"grace_version,omitempty"`
	GraceValue     *string `json:"grace_value,omitempty"`
}

type resolvedSecretListResponse struct {
	Items []resolvedSecretView `json:"items"`
}

type createSecretGrantRequest struct {
	ServiceIdentity string     `json:"service_identity"`
	ExpiresAt       *time.Time `json:"expires_at"`
	Reason          string     `json:"reason"`
}

type revokeSecretGrantRequest struct {
	Reason string `json:"reason"`
}

type resolveSecretsRequest struct {
	Env       string   `json:"env"`
	Namespace string   `json:"namespace"`
	Names     []string `json:"names"`
}

type beginInstallRequest struct {
	Owner  string `json:"owner"`
	Reason string `json:"reason"`
	// DeclaredKeys 是运维声明的额外阻塞键（namespace/key），只在 repair 轮次有效。
	DeclaredKeys []string `json:"declared_keys"`
}

type applyInstallRequest struct {
	Owner string `json:"owner"`
	// Values 按 namespace 分组。Overrides 是扁平键值。
	Values    map[string]map[string]string `json:"values"`
	Overrides map[string]string            `json:"overrides"`
}

type importInstallRequest struct {
	Owner   string `json:"owner"`
	Content string `json:"content"`
	Apply   bool   `json:"apply"`
}

type completeInstallRequest struct {
	Owner string `json:"owner"`
}

type resetDefaultsRequest struct {
	Env  string   `json:"env"`
	Refs []string `json:"refs"`
}

type namespaceConfigResponse struct {
	Env            string            `json:"env"`
	Namespace      string            `json:"namespace"`
	ReleaseID      int64             `json:"release_id"`
	ReleaseNo      int64             `json:"release_no"`
	PointerVersion int64             `json:"pointer_version"`
	ReleaseKey     string            `json:"release_key"`
	Values         map[string]string `json:"values"`
	GeneratedAt    string            `json:"generated_at"`
}

type namespaceNotificationListResponse struct {
	Items []app.NamespaceNotification `json:"items"`
}

type installStateResponse struct {
	Env         string   `json:"env"`
	Mode        string   `json:"mode"`
	Status      string   `json:"status"`
	Owner       string   `json:"owner"`
	Version     int64    `json:"version"`
	LastError   string   `json:"last_error"`
	UpdatedAt   string   `json:"updated_at"`
	RepairKeys  []string `json:"repair_keys"`
	LeaseUntil  *string  `json:"lease_until,omitempty"`
	CompletedAt *string  `json:"completed_at,omitempty"`
}

type applyInstallResponse struct {
	Namespaces    int                  `json:"namespaces"`
	ItemCount     int                  `json:"item_count"`
	RemainingGaps []app.RequiredGap    `json:"remaining_gaps"`
	State         installStateResponse `json:"state"`
}

type installStatusResponse struct {
	installStateResponse
	Gaps          []app.RequiredGap `json:"gaps"`
	BlockingCount int               `json:"blocking_count"`
}
