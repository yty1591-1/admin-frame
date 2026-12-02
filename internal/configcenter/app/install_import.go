package app

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/pkg/config"
)

const maxImportKeys = 512

// ImportInput 是安装期配置文件导入入参。
type ImportInput struct {
	Env     string
	Owner   string
	Content []byte
	// Apply 为真时：校验全部通过后把 accepted 写入当前 installing 租约（等同 apply）。
	Apply bool
	Actor Actor
}

// ImportIssue 是单条导入拒绝 / 警告。
type ImportIssue struct {
	Path      string `json:"path"`
	Namespace string `json:"namespace,omitempty"`
	Key       string `json:"key,omitempty"`
	Reason    string `json:"reason"`
	Message   string `json:"message"`
}

// ImportResult 是导入校验（及可选 apply）结果。
type ImportResult struct {
	Env           string                       `json:"env"`
	AcceptedCount int                          `json:"accepted_count"`
	RejectedCount int                          `json:"rejected_count"`
	WarningCount  int                          `json:"warning_count"`
	Accepted      []ImportIssue                `json:"accepted"`
	Rejected      []ImportIssue                `json:"rejected"`
	Warnings      []ImportIssue                `json:"warnings"`
	Values        map[string]map[string]string `json:"values"`
	Applied       bool                         `json:"applied"`
	ApplyResult   *ApplyResult                 `json:"apply_result,omitempty"`
}

// Import 解析配置文件并按当前部署环境校验取值有效性。
//
// 规则：
//   - 仅接受已声明键；永久排除键 / 端别互斥叠加键拒绝；
//   - 普通键走 KeySpec + 环境硬约束；敏感键走 SecretRule；
//   - dry-run（Apply=false）不写库；Apply=true 时要求持有 installing 租约。
func (s *InstallService) Import(ctx context.Context, in ImportInput) (ImportResult, error) {
	if err := requireActor(in.Actor); err != nil {
		return ImportResult{}, err
	}
	if !domain.ValidEnv(in.Env) {
		return ImportResult{}, apperr.BadRequest("invalid env")
	}
	flat, err := config.FlatDocument(in.Content)
	if err != nil {
		return ImportResult{}, apperr.BadRequest(err.Error())
	}
	flat = config.NormalizeFlatKeys(flat)
	if len(flat) == 0 {
		return ImportResult{}, apperr.BadRequest("import document has no keys")
	}
	if len(flat) > maxImportKeys {
		return ImportResult{}, apperr.BadRequest(fmt.Sprintf(
			"import accepts at most %d keys", maxImportKeys))
	}

	result := ImportResult{
		Env:      in.Env,
		Accepted: make([]ImportIssue, 0, len(flat)),
		Rejected: make([]ImportIssue, 0),
		Warnings: make([]ImportIssue, 0),
		Values:   make(map[string]map[string]string),
	}
	overrides := make(map[string]string, len(flat))

	paths := make([]string, 0, len(flat))
	for path := range flat {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	for _, path := range paths {
		raw := flat[path]
		logical := spec.ReverseYAMLPath(path)
		issue := ImportIssue{Path: path, Key: logical}
		if strings.TrimSpace(raw) == "" {
			issue.Reason = spec.ImportReasonEmptyValue
			issue.Message = "empty value is ignored"
			result.Warnings = append(result.Warnings, issue)
			continue
		}
		if reason, excluded := spec.ImportExcludedKey(logical); excluded {
			issue.Reason = spec.ImportReasonExcluded
			issue.Message = reason
			result.Rejected = append(result.Rejected, issue)
			continue
		}
		if reason, forbidden := spec.OverlayForbiddenReason(logical); forbidden {
			issue.Reason = spec.ImportReasonForbiddenOverlay
			issue.Message = reason
			result.Rejected = append(result.Rejected, issue)
			continue
		}
		namespace, keySpec, ok := s.lookupDeclared(logical)
		if !ok {
			issue.Reason = spec.ImportReasonUndeclared
			issue.Message = fmt.Sprintf("key %q is not declared in code key spec", logical)
			result.Rejected = append(result.Rejected, issue)
			continue
		}
		issue.Namespace = namespace
		issue.Key = keySpec.Key
		if err := spec.ValidateImportValue(in.Env, keySpec, raw); err != nil {
			if keySpec.Sensitive {
				issue.Reason = spec.ImportReasonSensitiveRule
			} else if reason := spec.CheckEnvConstraint(in.Env, keySpec.Key, raw); reason != "" {
				issue.Reason = spec.ImportReasonEnvConstraint
			} else {
				issue.Reason = spec.ImportReasonValueInvalid
			}
			issue.Message = err.Error()
			result.Rejected = append(result.Rejected, issue)
			continue
		}
		issue.Reason = "accepted"
		issue.Message = "ok"
		result.Accepted = append(result.Accepted, issue)
		overrides[keySpec.Key] = strings.TrimSpace(raw)
		if result.Values[namespace] == nil {
			result.Values[namespace] = make(map[string]string)
		}
		result.Values[namespace][keySpec.Key] = strings.TrimSpace(raw)
	}

	// 跨键环境约束：例如 prod-like 启用幂等时禁止 memory 驱动。
	for key, message := range spec.CheckEnvConstraintsSet(in.Env, overrides) {
		namespace, keySpec, ok := s.lookupDeclared(key)
		issue := ImportIssue{
			Path: key, Key: key, Reason: spec.ImportReasonEnvConstraint, Message: message,
		}
		if ok {
			issue.Namespace = namespace
			issue.Key = keySpec.Key
		}
		result.Rejected = append(result.Rejected, issue)
		delete(overrides, key)
		if namespace != "" {
			delete(result.Values[namespace], key)
			if len(result.Values[namespace]) == 0 {
				delete(result.Values, namespace)
			}
		}
		// 从 accepted 列表剔除。
		filtered := result.Accepted[:0]
		for _, item := range result.Accepted {
			if item.Key == key {
				continue
			}
			filtered = append(filtered, item)
		}
		result.Accepted = filtered
	}

	result.AcceptedCount = len(result.Accepted)
	result.RejectedCount = len(result.Rejected)
	result.Warnings = append(result.Warnings, s.importConditionalWarnings(overrides)...)
	result.WarningCount = len(result.Warnings)

	if len(result.Rejected) > 0 {
		_ = s.audit.emit(ctx, in.Actor, audit.ActionConfigInstallImport, ResourceTypeInstall, in.Env,
			audit.OutcomeFailure, "import validation failed", map[string]string{
				"accepted": fmt.Sprintf("%d", result.AcceptedCount),
				"rejected": fmt.Sprintf("%d", result.RejectedCount),
				"apply":    fmt.Sprintf("%v", in.Apply),
			})
		if in.Apply {
			return result, apperr.BadRequest(fmt.Sprintf(
				"import rejected %d key(s); fix env/value issues before apply", result.RejectedCount))
		}
		// dry-run：返回结构化报告，便于向导逐项展示；HTTP 仍为 200。
		return result, nil
	}

	_ = s.audit.emit(ctx, in.Actor, audit.ActionConfigInstallImport, ResourceTypeInstall, in.Env,
		audit.OutcomeSuccess, "", map[string]string{
			"accepted": fmt.Sprintf("%d", result.AcceptedCount),
			"warnings": fmt.Sprintf("%d", result.WarningCount),
			"apply":    fmt.Sprintf("%v", in.Apply),
		})

	if !in.Apply {
		return result, nil
	}
	applyOut, err := s.Apply(ctx, ApplyInput{
		Env: in.Env, Owner: in.Owner, Overrides: overrides, Actor: in.Actor,
	})
	if err != nil {
		return result, err
	}
	result.Applied = true
	result.ApplyResult = &applyOut
	return result, nil
}

func (s *InstallService) lookupDeclared(key string) (string, domain.KeySpec, bool) {
	for _, namespace := range s.specs.Namespaces() {
		if keySpec, ok := s.specs.Lookup(namespace, key); ok {
			return namespace, keySpec, true
		}
	}
	return "", domain.KeySpec{}, false
}

// importConditionalWarnings 提示条件必填缺口（不阻断导入；complete 仍会拦截）。
func (s *InstallService) importConditionalWarnings(overrides map[string]string) []ImportIssue {
	if len(overrides) == 0 {
		return nil
	}
	out := make([]ImportIssue, 0, 4)
	for _, ref := range spec.MissingStorageRefs(overrides) {
		namespace, key, ok := strings.Cut(ref, "/")
		if !ok {
			continue
		}
		out = append(out, ImportIssue{
			Path: key, Namespace: namespace, Key: key,
			Reason:  "conditional_required",
			Message: "storage.driver requires this key before complete",
		})
	}
	for _, ref := range spec.MissingInfraRefs(overrides) {
		namespace, key, ok := strings.Cut(ref, "/")
		if !ok {
			continue
		}
		out = append(out, ImportIssue{
			Path: key, Namespace: namespace, Key: key,
			Reason:  "conditional_required",
			Message: "current values require this key before complete",
		})
	}
	return out
}
