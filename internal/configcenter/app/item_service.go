package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/pkg/id"
)

// ItemService 是配置键管理用例：创建、改值（只追加版本）、治理状态迁移。
type ItemService struct {
	items domain.ItemRepository
	specs *spec.Registry
	audit auditContext
	ids   id.Generator
	now   func() time.Time
}

// NewItemService 构造配置键用例；仓储、key spec 注册表、审计出口与 ID 生成器必填。
func NewItemService(items domain.ItemRepository, specs *spec.Registry,
	emitter audit.Emitter, ids id.Generator, opts Options) (*ItemService, error) {
	switch {
	case items == nil:
		return nil, apperr.Internal("config item service requires a repository", nil)
	case specs == nil:
		return nil, apperr.Internal("config item service requires a key spec registry", nil)
	case emitter == nil:
		return nil, apperr.Internal("config item service requires an audit emitter", nil)
	case ids == nil:
		return nil, apperr.Internal("config item service requires an id generator", nil)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &ItemService{
		items: items,
		specs: specs,
		audit: newAuditContext(emitter, ids, opts, now),
		ids:   ids,
		now:   now,
	}, nil
}

// CreateItemInput 是新建配置键入参。
type CreateItemInput struct {
	Env           string
	Namespace     string
	Key           string
	Value         *string
	Description   string
	Owner         string
	Status        domain.ItemStatus
	ExpiresAt     *time.Time
	ChangeSummary string
	Actor         Actor
}

// CreateItem 创建配置键；提供 Value 时同时写入版本 1。
//
// 调用方须在同一事务内调用（Create 与 AppendVersion 需要原子生效），
// 事务由 transport 层通过 pkg/db.WithinUnitOfWork 开启。
func (s *ItemService) CreateItem(ctx context.Context, in CreateItemInput) (domain.Item, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.Item{}, err
	}
	if !domain.ValidEnv(in.Env) {
		return domain.Item{}, apperr.BadRequest(fmt.Sprintf("invalid env %q", in.Env))
	}
	keySpec, ok := s.specs.Lookup(in.Namespace, in.Key)
	if !ok {
		return domain.Item{}, apperr.BadRequest(fmt.Sprintf("key %q is not declared in code key spec", in.Key))
	}
	if in.Value != nil && keySpec.Sensitive {
		return domain.Item{}, apperr.BadRequest("sensitive key values are managed by config_secret (M2)")
	}
	nextValue := ""
	if in.Value != nil {
		nextValue = *in.Value
		raw, err := keySpec.LegacyTextJSON(nextValue)
		if err != nil {
			return domain.Item{}, apperr.BadRequest(err.Error())
		}
		if err := keySpec.ValidateValue(raw); err != nil {
			return domain.Item{}, apperr.BadRequest(err.Error())
		}
	}
	if err := s.ensureRelatedValues(ctx, in.Env, in.Namespace, in.Key, nextValue); err != nil {
		return domain.Item{}, err
	}

	status := in.Status
	if status == "" {
		status = domain.ItemStatusDraft
	}
	if !status.Valid() {
		return domain.Item{}, apperr.BadRequest(fmt.Sprintf("invalid item status %q", status))
	}

	itemID, err := s.ids.Next()
	if err != nil {
		return domain.Item{}, apperr.Internal("generate item id failed", err)
	}
	now := s.now().UTC()
	item := domain.Item{
		ID:             itemID,
		Env:            in.Env,
		Namespace:      in.Namespace,
		Key:            in.Key,
		ValueType:      keySpec.ValueType,
		Description:    defaultString(in.Description, keySpec.Description),
		Owner:          defaultString(in.Owner, keySpec.Owner),
		Status:         status,
		CurrentVersion: 0,
		Version:        1,
		Sensitive:      keySpec.Sensitive,
		ValidationJSON: keySpec.ValidationJSON(),
		ExpiresAt:      in.ExpiresAt,
		CreatedBy:      in.Actor.SubjectID,
		UpdatedBy:      in.Actor.SubjectID,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	if in.Value != nil {
		item.CurrentVersion = 1
	}
	if err := item.Validate(); err != nil {
		return domain.Item{}, apperr.BadRequest(err.Error())
	}

	if err := s.items.Create(ctx, item); err != nil {
		return domain.Item{}, translate(err)
	}
	attrs := map[string]string{
		"env":             item.Env,
		"namespace":       item.Namespace,
		"key":             item.Key,
		"value_type":      string(item.ValueType),
		"status":          string(item.Status),
		"current_version": fmt.Sprintf("%d", item.CurrentVersion),
	}
	if in.Value != nil {
		raw, rawErr := keySpec.LegacyTextJSON(*in.Value)
		if rawErr != nil {
			return domain.Item{}, apperr.BadRequest(rawErr.Error())
		}
		version, err := buildVersion(s.ids, item, 1, raw, in.ChangeSummary, in.Actor.SubjectID, now)
		if err != nil {
			return domain.Item{}, err
		}
		if err := s.items.AppendVersion(ctx, version); err != nil {
			return domain.Item{}, translate(err)
		}
		attrs["value_hash"] = version.ValueHash
	}

	if err := s.audit.emit(ctx, in.Actor, audit.ActionConfigItemCreate, ResourceTypeItem,
		itemResourceID(item), audit.OutcomeSuccess, "create", attrs); err != nil {
		return domain.Item{}, apperr.Internal("emit config audit failed", err)
	}
	return item, nil
}

// UpdateValueInput 是改值入参；值不可原地修改，只能追加新版本。
type UpdateValueInput struct {
	Env             string
	Namespace       string
	Key             string
	Value           string
	ChangeSummary   string
	ExpectedVersion *int64
	Actor           Actor
}

// UpdateValue 追加新版本并推进 current_version。
//
// 写入顺序：先 AppendVersion 再 CAS 元数据；调用方须包事务，否则 CAS 失败
// 会留下未引用的版本行。
func (s *ItemService) UpdateValue(ctx context.Context, in UpdateValueInput) (domain.Item, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.Item{}, err
	}
	item, err := s.get(ctx, in.Env, in.Namespace, in.Key)
	if err != nil {
		return domain.Item{}, err
	}
	keySpec, ok := s.specs.Lookup(item.Namespace, item.Key)
	if !ok {
		return domain.Item{}, apperr.BadRequest(fmt.Sprintf("key %q is not declared in code key spec", item.Key))
	}
	if item.Sensitive || keySpec.Sensitive {
		return domain.Item{}, apperr.BadRequest("sensitive key values are managed by config_secret (M2)")
	}
	if item.Status == domain.ItemStatusArchived {
		return domain.Item{}, apperr.Conflict("archived item is terminal and cannot accept new values")
	}
	raw, err := keySpec.LegacyTextJSON(in.Value)
	if err != nil {
		return domain.Item{}, apperr.BadRequest(err.Error())
	}
	if err := keySpec.ValidateValue(raw); err != nil {
		return domain.Item{}, apperr.BadRequest(err.Error())
	}
	if err := s.ensureRelatedValues(ctx, in.Env, in.Namespace, in.Key, in.Value); err != nil {
		return domain.Item{}, err
	}

	now := s.now().UTC()
	nextVersion := item.CurrentVersion + 1
	version, err := buildVersion(s.ids, item, nextVersion, raw, in.ChangeSummary, in.Actor.SubjectID, now)
	if err != nil {
		return domain.Item{}, err
	}
	if err := s.items.AppendVersion(ctx, version); err != nil {
		return domain.Item{}, translate(err)
	}

	expected := item.Version
	if in.ExpectedVersion != nil {
		expected = *in.ExpectedVersion
	}
	updated := item
	updated.CurrentVersion = nextVersion
	updated.Version = item.Version + 1
	updated.UpdatedBy = in.Actor.SubjectID
	updated.UpdatedAt = now
	if err := s.items.UpdateCAS(ctx, updated, expected); err != nil {
		return domain.Item{}, translate(err)
	}

	attrs := map[string]string{
		"env":             updated.Env,
		"namespace":       updated.Namespace,
		"key":             updated.Key,
		"current_version": fmt.Sprintf("%d", updated.CurrentVersion),
		"value_hash":      version.ValueHash,
	}
	if err := s.audit.emit(ctx, in.Actor, audit.ActionConfigChange, ResourceTypeItem,
		itemResourceID(updated), audit.OutcomeSuccess, "update_value", attrs); err != nil {
		return domain.Item{}, apperr.Internal("emit config audit failed", err)
	}
	return updated, nil
}

// TransitionInput 是治理状态迁移入参。
type TransitionInput struct {
	Env             string
	Namespace       string
	Key             string
	To              domain.ItemStatus
	ExpectedVersion *int64
	Reason          string
	Actor           Actor
}

// Transition 迁移配置键治理状态（draft/active/deprecated/archived）。
func (s *ItemService) Transition(ctx context.Context, in TransitionInput) (domain.Item, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.Item{}, err
	}
	if !in.To.Valid() {
		return domain.Item{}, apperr.BadRequest(fmt.Sprintf("invalid item status %q", in.To))
	}
	item, err := s.get(ctx, in.Env, in.Namespace, in.Key)
	if err != nil {
		return domain.Item{}, err
	}
	if !item.Status.CanTransitionTo(in.To) {
		return domain.Item{}, apperr.Conflict(
			fmt.Sprintf("cannot transition item from %s to %s", item.Status, in.To))
	}
	auditReason := "transition"
	if in.To == domain.ItemStatusArchived {
		auditReason, err = normalizeAuditReason(in.Reason)
		if err != nil {
			return domain.Item{}, err
		}
	}

	expected := item.Version
	if in.ExpectedVersion != nil {
		expected = *in.ExpectedVersion
	}
	updated := item
	updated.Status = in.To
	updated.Version = item.Version + 1
	updated.UpdatedBy = in.Actor.SubjectID
	updated.UpdatedAt = s.now().UTC()
	if err := s.items.UpdateCAS(ctx, updated, expected); err != nil {
		return domain.Item{}, translate(err)
	}

	attrs := map[string]string{
		"env":       updated.Env,
		"namespace": updated.Namespace,
		"key":       updated.Key,
		"from":      string(item.Status),
		"to":        string(updated.Status),
	}
	action := audit.ActionConfigChange
	if updated.Status == domain.ItemStatusArchived {
		action = audit.ActionConfigItemArchive
	}
	if err := s.audit.emit(ctx, in.Actor, action, ResourceTypeItem,
		itemResourceID(updated), audit.OutcomeSuccess, auditReason, attrs); err != nil {
		return domain.Item{}, apperr.Internal("emit config audit failed", err)
	}
	return updated, nil
}

// Get 读取配置键。
func (s *ItemService) Get(ctx context.Context, env, namespace, key string) (domain.Item, error) {
	return s.get(ctx, env, namespace, key)
}

// GetByID 按主键读取配置键（管理面路径参数）。
func (s *ItemService) GetByID(ctx context.Context, itemID int64) (domain.Item, error) {
	if itemID <= 0 {
		return domain.Item{}, apperr.BadRequest("invalid item id")
	}
	item, err := s.items.GetByID(ctx, itemID)
	if err != nil {
		return domain.Item{}, translate(err)
	}
	return item, nil
}

// GetVersion 读取指定版本（版本内容不可变）。
func (s *ItemService) GetVersion(ctx context.Context, itemID, version int64) (domain.ItemVersion, error) {
	if itemID <= 0 || version < 1 {
		return domain.ItemVersion{}, apperr.BadRequest("invalid item id or version")
	}
	itemVersion, err := s.items.GetVersion(ctx, itemID, version)
	if err != nil {
		return domain.ItemVersion{}, translate(err)
	}
	return itemVersion, nil
}

// ListAllCap 是 all=true 一次返回的硬上限（admin-console-api §2.2）。
const ListAllCap = 5000

// ListKeywordMaxRunes 是列表 keyword 的字符上限。
const ListKeywordMaxRunes = 64

// ItemCurrentValue 是列表在 include_value 时附带的当前值。
type ItemCurrentValue struct {
	Text string
	Hash string
}

// List 按环境、命名空间、状态与关键字列出配置键。
func (s *ItemService) List(ctx context.Context, filter domain.ItemListFilter, limit, offset int) ([]domain.Item, int, error) {
	if !domain.ValidEnv(filter.Env) || !domain.ValidNamespace(filter.Namespace) {
		return nil, 0, apperr.BadRequest("invalid env or namespace")
	}
	if filter.Status != "" && !filter.Status.Valid() {
		return nil, 0, apperr.BadRequest(fmt.Sprintf("invalid item status %q", filter.Status))
	}
	filter.Keyword = strings.TrimSpace(filter.Keyword)
	if utf8.RuneCountInString(filter.Keyword) > ListKeywordMaxRunes {
		return nil, 0, apperr.BadRequest("keyword must be at most 64 characters")
	}
	items, total, err := s.items.List(ctx, filter, limit, offset)
	if err != nil {
		return nil, 0, translate(err)
	}
	return items, total, nil
}

// CountByEnv 统计某环境下的配置项数量，跨命名空间。
func (s *ItemService) CountByEnv(ctx context.Context, env string) (int, error) {
	if !domain.ValidEnv(env) {
		return 0, apperr.BadRequest("invalid env")
	}
	total, err := s.items.CountByEnv(ctx, env)
	if err != nil {
		return 0, translate(err)
	}
	return total, nil
}

// CurrentValues 读取非敏感项的当前版本值。敏感项与尚无版本的项不出现在结果中。
func (s *ItemService) CurrentValues(ctx context.Context, items []domain.Item) (map[int64]ItemCurrentValue, error) {
	refs := make([]domain.VersionRef, 0, len(items))
	for _, item := range items {
		if item.Sensitive || item.CurrentVersion <= 0 {
			continue
		}
		refs = append(refs, domain.VersionRef{ItemID: item.ID, Version: item.CurrentVersion})
	}
	loaded, err := s.items.CurrentValues(ctx, refs)
	if err != nil {
		return nil, translate(err)
	}
	types := make(map[int64]domain.ValueType, len(items))
	for _, item := range items {
		types[item.ID] = item.ValueType
	}
	out := make(map[int64]ItemCurrentValue, len(loaded))
	for id, version := range loaded {
		text, textErr := domain.LegacyDisplayText(types[id], version.ValueJSON)
		if textErr != nil {
			return nil, apperr.Internal("decode current value failed", textErr)
		}
		out[id] = ItemCurrentValue{Text: text, Hash: version.ValueHash}
	}
	return out, nil
}

// ListVersions 列出版本（版本升序）。
func (s *ItemService) ListVersions(ctx context.Context, itemID int64, limit, offset int) ([]domain.ItemVersion, int, error) {
	versions, total, err := s.items.ListVersions(ctx, itemID, limit, offset)
	if err != nil {
		return nil, 0, translate(err)
	}
	return versions, total, nil
}

// ensureRelatedValues 保证开关为 true 时，其关联键在同一环境与命名空间下非空。
//
// 两条路径都要拦：把开关写成 true，或在开关已为 true 时把关联键写成空。
func (s *ItemService) ensureRelatedValues(ctx context.Context, env, namespace, key, nextValue string) error {
	keySpec, ok := s.specs.Lookup(namespace, key)
	if !ok {
		return nil
	}
	if err := s.ensureSwitchCanTurnOn(ctx, env, namespace, keySpec, nextValue); err != nil {
		return err
	}
	return s.ensureRelatedKeyStaysFilled(ctx, env, namespace, key, nextValue)
}

func (s *ItemService) ensureSwitchCanTurnOn(ctx context.Context, env, namespace string, keySpec domain.KeySpec, nextValue string) error {
	if keySpec.ValueType != domain.ValueTypeBool || len(keySpec.RelatedKeys) == 0 {
		return nil
	}
	on, err := strconv.ParseBool(nextValue)
	if err != nil || !on {
		return nil
	}
	var missing []string
	for _, related := range keySpec.RelatedKeys {
		value, valueErr := s.currentValue(ctx, env, namespace, related)
		if valueErr != nil {
			return valueErr
		}
		if strings.TrimSpace(value) == "" {
			missing = append(missing, related)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	return apperr.BadRequest(fmt.Sprintf(
		"switch %q requires non-empty related keys: %s", keySpec.Key, strings.Join(missing, ", ")))
}

func (s *ItemService) ensureRelatedKeyStaysFilled(ctx context.Context, env, namespace, key, nextValue string) error {
	if strings.TrimSpace(nextValue) != "" {
		return nil
	}
	var blocking []string
	for _, keySpec := range s.specs.List(namespace) {
		if keySpec.ValueType != domain.ValueTypeBool || !containsString(keySpec.RelatedKeys, key) {
			continue
		}
		value, err := s.currentValue(ctx, env, namespace, keySpec.Key)
		if err != nil {
			return err
		}
		on, parseErr := strconv.ParseBool(value)
		if parseErr != nil || !on {
			continue
		}
		blocking = append(blocking, keySpec.Key)
	}
	if len(blocking) == 0 {
		return nil
	}
	return apperr.BadRequest(fmt.Sprintf(
		"related key %q cannot be empty while switches are true: %s", key, strings.Join(blocking, ", ")))
}

func (s *ItemService) currentValue(ctx context.Context, env, namespace, key string) (string, error) {
	item, err := s.items.GetByKey(ctx, env, namespace, key)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", translate(err)
	}
	if item.CurrentVersion <= 0 {
		return "", nil
	}
	version, err := s.items.GetVersion(ctx, item.ID, item.CurrentVersion)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", translate(err)
	}
	text, textErr := domain.LegacyDisplayText(item.ValueType, version.ValueJSON)
	if textErr != nil {
		return "", apperr.Internal("decode current value failed", textErr)
	}
	return text, nil
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// get 读取并校验作用域。
func (s *ItemService) get(ctx context.Context, env, namespace, key string) (domain.Item, error) {
	if !domain.ValidEnv(env) || !domain.ValidNamespace(namespace) || !domain.ValidKey(key) {
		return domain.Item{}, apperr.BadRequest("invalid env, namespace or key")
	}
	item, err := s.items.GetByKey(ctx, env, namespace, key)
	if err != nil {
		return domain.Item{}, translate(err)
	}
	return item, nil
}

// buildVersion 构造并校验一条不可变版本。
func buildVersion(ids id.Generator, item domain.Item, versionNo int64, valueJSON json.RawMessage,
	summary, actorID string, now time.Time) (domain.ItemVersion, error) {
	versionID, err := ids.Next()
	if err != nil {
		return domain.ItemVersion{}, apperr.Internal("generate version id failed", err)
	}
	version := domain.ItemVersion{
		ID:            versionID,
		ItemID:        item.ID,
		Version:       versionNo,
		ValueJSON:     valueJSON,
		ValueHash:     domain.HashValueJSON(valueJSON),
		ChangeSummary: summary,
		CreatedBy:     actorID,
		CreatedAt:     now,
	}
	if err := version.Validate(); err != nil {
		return domain.ItemVersion{}, apperr.BadRequest(err.Error())
	}
	return version, nil
}

// itemResourceID 返回审计资源标识：env/namespace/key。
func itemResourceID(item domain.Item) string {
	return item.Env + "/" + item.Namespace + "/" + item.Key
}

// defaultString 返回显式值，空值时回落到默认值。
func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
