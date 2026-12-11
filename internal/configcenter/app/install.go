package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/pkg/id"
)

const (
	// DefaultInstallLease 是 begin 默认租约时长。
	DefaultInstallLease = 15 * time.Minute
	// ResourceTypeInstall 审计资源类型。
	ResourceTypeInstall = "config_install"
	setupTokenEnv       = "CONFIG_INSTALL_SETUP_TOKEN" //nolint:gosec // G101: 环境变量名常量，非凭据。
	setupTokenHeader    = "X-Config-Install-Token"     //nolint:gosec // G101: 请求头名常量，非凭据。
)

// InstallService 管理首次安装状态机与 apply/complete（ADR-0017）。
type InstallService struct {
	install   domain.InstallRepository
	pointers  domain.PointerRepository
	bootstrap *BootstrapService
	secrets   *SecretService
	specs     *spec.Registry
	audit     auditContext
	ids       id.Generator
	now       func() time.Time
	lease     time.Duration
	setupTok  string

	probeCacheAt  time.Time
	probeCacheEnv string
	probeCache    []RequiredGap
}

// InstallServiceConfig 是 InstallService 装配参数。
type InstallServiceConfig struct {
	Install   domain.InstallRepository
	Pointers  domain.PointerRepository
	Bootstrap *BootstrapService
	Secrets   *SecretService
	Specs     *spec.Registry
	Emitter   audit.Emitter
	IDs       id.Generator
	Options   Options
	Lease     time.Duration
	SetupTok  string
}

// NewInstallService 构造安装用例。
func NewInstallService(cfg InstallServiceConfig) (*InstallService, error) {
	switch {
	case cfg.Install == nil:
		return nil, apperr.Internal("install service requires install repository", nil)
	case cfg.Pointers == nil:
		return nil, apperr.Internal("install service requires pointer repository", nil)
	case cfg.Bootstrap == nil:
		return nil, apperr.Internal("install service requires bootstrap service", nil)
	case cfg.Specs == nil:
		return nil, apperr.Internal("install service requires key spec registry", nil)
	case cfg.Emitter == nil:
		return nil, apperr.Internal("install service requires audit emitter", nil)
	case cfg.IDs == nil:
		return nil, apperr.Internal("install service requires id generator", nil)
	}
	now := cfg.Options.Now
	if now == nil {
		now = time.Now
	}
	lease := cfg.Lease
	if lease <= 0 {
		lease = DefaultInstallLease
	}
	tok := strings.TrimSpace(cfg.SetupTok)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv(setupTokenEnv))
	}
	return &InstallService{
		install:   cfg.Install,
		pointers:  cfg.Pointers,
		bootstrap: cfg.Bootstrap,
		secrets:   cfg.Secrets,
		specs:     cfg.Specs,
		audit:     newAuditContext(cfg.Emitter, cfg.IDs, cfg.Options, now),
		ids:       cfg.IDs,
		now:       now,
		lease:     lease,
		setupTok:  tok,
	}, nil
}

// SetupTokenHeader 返回写路径鉴权头名。
func SetupTokenHeader() string { return setupTokenHeader }

// RequireSetupToken 校验 setup token；prod-like 未配置 token 时拒绝。
func (s *InstallService) RequireSetupToken(provided string) error {
	want := strings.TrimSpace(s.setupTok)
	got := strings.TrimSpace(provided)
	if want == "" {
		return apperr.Unauthorized("setup token is not configured")
	}
	if !secureTokenEqual(want, got) {
		return apperr.Unauthorized("invalid setup token")
	}
	return nil
}

// RequireSetupTokenConfigured 在启动时断言 token 已配置。
//
// 所有环境统一走安装流程（ADR-0018），因此 token 不再按 prod-like 豁免：
// 缺失时安装态只能停在 pending，业务进程无法就绪。
func RequireSetupTokenConfigured(env string) error {
	if strings.TrimSpace(os.Getenv(setupTokenEnv)) == "" {
		return fmt.Errorf("%s is required for env %q (install wizard is the only seeding path)", setupTokenEnv, env)
	}
	return nil
}

// EnsureState 保证 env 有安装态行；initial 为无行时的初始 status。
func (s *InstallService) EnsureState(ctx context.Context, env string, initial domain.InstallStatus) (domain.InstallState, error) {
	if !domain.ValidEnv(env) {
		return domain.InstallState{}, apperr.BadRequest("invalid env")
	}
	if !domain.ValidInstallStatus(initial) {
		return domain.InstallState{}, apperr.BadRequest("invalid install status")
	}
	now := s.now().UTC()
	return s.install.Ensure(ctx, domain.InstallState{
		Env: env, Status: initial, Mode: domain.InstallModeFirstInstall, Version: 1, UpdatedAt: now,
	})
}

// Status 返回当前安装态。
func (s *InstallService) Status(ctx context.Context, env string) (domain.InstallState, error) {
	state, err := s.install.Get(ctx, env)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	return state, nil
}

// Gaps 返回当前阻塞键：缺键 + 条件缺键 + 敏感条件缺密 + 连通性失败。
func (s *InstallService) Gaps(ctx context.Context, env string) ([]RequiredGap, error) {
	if !domain.ValidEnv(env) {
		return nil, apperr.BadRequest("invalid env")
	}
	gaps, err := s.bootstrap.MissingRequired(ctx, env)
	if err != nil {
		return nil, err
	}
	secretGaps, err := s.missingInfraSecretGaps(ctx, env)
	if err != nil {
		return nil, err
	}
	gaps = mergeGaps(gaps, secretGaps)
	probeGaps, err := s.connectivityGaps(ctx, env)
	if err != nil {
		return nil, err
	}
	return mergeGaps(gaps, probeGaps), nil
}

// BeginInput 是 begin 入参。
type BeginInput struct {
	Env   string
	Owner string
	// Reason 取 first_install 或 repair；空值时按当前状态推断（ready → repair）。
	Reason string
	// DeclaredKeys 是运维声明的额外阻塞键（namespace/key），只在 repair 轮次有效。
	// 用于服务端算不出阻塞键、但进程确实起不来的场景（ADR-0018 待定 5）：
	// 键必须已声明、非敏感，且尚未进入生效快照（已有值的键走配置审批流）。
	DeclaredKeys []string
	Actor        Actor
}

// Begin 抢安装锁：pending|failed → installing(first_install)；ready → installing(repair)。
//
// repair 轮次在 begin 时冻结阻塞键白名单，apply 只接受白名单内的键（ADR-0018）。
func (s *InstallService) Begin(ctx context.Context, in BeginInput) (domain.InstallState, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.InstallState{}, err
	}
	if !domain.ValidEnv(in.Env) {
		return domain.InstallState{}, apperr.BadRequest("invalid env")
	}
	owner := strings.TrimSpace(in.Owner)
	if owner == "" {
		owner = newInstallOwner()
	}
	cur, err := s.install.Get(ctx, in.Env)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	mode, repairKeys, err := s.beginMode(ctx, in, cur)
	if err != nil {
		return domain.InstallState{}, err
	}
	now := s.now().UTC()
	if cur.Status == domain.InstallInstalling && cur.LeaseActive(now) && cur.Owner != owner {
		return cur, apperr.New(apperr.CodeInstallInProgress,
			fmt.Sprintf("install in progress by %s", cur.Owner), nil)
	}
	switch cur.Status {
	case domain.InstallPending, domain.InstallFailed, domain.InstallInstalling, domain.InstallReady:
		// ok；ready 仅在 mode=repair 时到达这里。
	default:
		return domain.InstallState{}, apperr.Conflict("cannot begin install from status " + string(cur.Status))
	}
	leaseUntil := now.Add(s.lease)
	next := cur
	next.Status = domain.InstallInstalling
	next.Mode = mode
	next.RepairKeys = repairKeys
	next.Owner = owner
	next.LeaseUntil = &leaseUntil
	next.LastError = ""
	next.UpdatedAt = now
	next.CompletedAt = nil
	updated, err := s.install.CompareAndSwap(ctx, next, cur.Version)
	if err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			return domain.InstallState{}, apperr.New(apperr.CodeInstallInProgress,
				"install begin lost race", nil)
		}
		return domain.InstallState{}, translate(err)
	}
	_ = s.audit.emit(ctx, in.Actor, audit.ActionConfigInstallBegin, ResourceTypeInstall, in.Env,
		audit.OutcomeSuccess, "", map[string]string{
			"owner": owner, "status": string(updated.Status),
			"mode": string(mode), "repair_keys": strings.Join(repairKeys, ","),
			"declared_keys": strings.Join(in.DeclaredKeys, ","),
		})
	return updated, nil
}

// beginMode 解析本轮 begin 的性质，并在 repair 时冻结阻塞键白名单。
func (s *InstallService) beginMode(ctx context.Context, in BeginInput,
	cur domain.InstallState) (domain.InstallMode, []string, error) {
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		switch cur.Status {
		case domain.InstallReady, domain.InstallFailed:
			reason = string(domain.InstallModeRepair)
		default:
			reason = string(domain.InstallModeFirstInstall)
		}
	}
	mode := domain.InstallMode(reason)
	if !domain.ValidInstallMode(mode) {
		return "", nil, apperr.BadRequest(`reason must be "first_install" or "repair"`)
	}
	if mode == domain.InstallModeFirstInstall {
		if len(in.DeclaredKeys) > 0 {
			return "", nil, apperr.BadRequest(
				`declared_keys is only valid with reason "repair"`)
		}
		if cur.Status == domain.InstallReady {
			return "", nil, apperr.New(apperr.CodeInstallCompleted, "install already completed", nil)
		}
		return mode, nil, nil
	}
	if cur.Status != domain.InstallReady && cur.Status != domain.InstallFailed {
		return "", nil, apperr.BadRequest("repair requires install status ready or failed")
	}
	gaps, err := s.Gaps(ctx, in.Env)
	if err != nil {
		return "", nil, err
	}
	declared, err := s.normalizeDeclaredKeys(ctx, in.Env, in.DeclaredKeys)
	if err != nil {
		return "", nil, err
	}
	keys := make([]string, 0, len(gaps)+len(declared))
	seen := make(map[string]struct{}, len(gaps)+len(declared))
	for _, gap := range gaps {
		ref := gap.KeyRef()
		// DB DSN 只提示运维补 env，不进向导白名单。
		if ref == spec.NamespacePlatform+"/db.dsn" || gap.Reason == spec.GapReasonDeployEnvMissing {
			continue
		}
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref] = struct{}{}
		keys = append(keys, ref)
	}
	for _, ref := range declared {
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref] = struct{}{}
		keys = append(keys, ref)
	}
	if len(keys) == 0 {
		return "", nil, apperr.New(apperr.CodeInstallCompleted,
			"no blocking keys to repair", nil)
	}
	sort.Strings(keys)
	return mode, keys, nil
}

// maxDeclaredRepairKeys 限制运维声明白名单规模，避免状态行与审计槽无限膨胀。
const maxDeclaredRepairKeys = 64

// normalizeDeclaredKeys 校验运维声明的阻塞键。
//
// 三个拒绝条件：未在注册表声明（写不进快照）、敏感键（由安装向导生成密钥）、
// 已有值（属于正常变更，应走配置审批流，ADR-0018 决策 9）。
func (s *InstallService) normalizeDeclaredKeys(ctx context.Context, env string,
	refs []string) ([]string, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if len(refs) > maxDeclaredRepairKeys {
		return nil, apperr.BadRequest(fmt.Sprintf(
			"declared_keys accepts at most %d keys", maxDeclaredRepairKeys))
	}
	unique := make([]string, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, raw := range refs {
		ref := strings.TrimSpace(raw)
		if ref == "" {
			continue
		}
		namespace, key, ok := strings.Cut(ref, "/")
		if !ok || namespace == "" || key == "" {
			return nil, apperr.BadRequest(fmt.Sprintf(
				"invalid declared key %q: want namespace/key", raw))
		}
		keySpec, ok := s.specs.Lookup(namespace, key)
		if !ok {
			return nil, apperr.BadRequest(fmt.Sprintf(
				"declared key %q is not present in the config registry", ref))
		}
		if keySpec.Sensitive {
			return nil, apperr.BadRequest(fmt.Sprintf(
				"declared key %q is sensitive: secrets are generated by the install wizard", ref))
		}
		if _, dup := seen[ref]; dup {
			continue
		}
		seen[ref] = struct{}{}
		unique = append(unique, ref)
	}
	if len(unique) == 0 {
		return nil, nil
	}
	missing, present, err := s.bootstrap.CheckRefs(ctx, env, unique)
	if err != nil {
		return nil, err
	}
	if len(present) > 0 {
		return nil, apperr.BadRequest(fmt.Sprintf(
			"declared keys already have values in the active release: %s; change them through the config approval flow",
			strings.Join(present, ", ")))
	}
	normalized := make([]string, 0, len(missing))
	for _, gap := range missing {
		normalized = append(normalized, gap.KeyRef())
	}
	sort.Strings(normalized)
	return normalized, nil
}

// ApplyInput 是 apply 入参。
type ApplyInput struct {
	Env       string
	Owner     string
	Overrides map[string]string
	Actor     Actor
}

// ApplyResult 是 apply 汇总。
type ApplyResult struct {
	Namespaces int
	ItemCount  int
	// RemainingGaps 是 apply 之后仍未补齐的阻塞键；complete 前必须为空。
	RemainingGaps []RequiredGap
	State         domain.InstallState
}

// Apply 在持锁状态下播种（不覆盖已有值）；续约租约。
//
// first_install 接受任意已声明键；repair 只接受 begin 时冻结的白名单键。
func (s *InstallService) Apply(ctx context.Context, in ApplyInput) (ApplyResult, error) {
	if err := requireActor(in.Actor); err != nil {
		return ApplyResult{}, err
	}
	state, err := s.requireHolder(ctx, in.Env, in.Owner)
	if err != nil {
		return ApplyResult{}, err
	}
	overrides, err := s.filterOverrides(state, in.Overrides)
	if err != nil {
		return ApplyResult{}, err
	}
	actor := in.Actor
	itemCount := 0
	for _, namespace := range s.specs.Namespaces() {
		result, ensureErr := s.bootstrap.EnsureBaseline(ctx, BootstrapInput{
			Env: in.Env, Namespace: namespace, Actor: actor,
			Overrides: overrides, Repair: state.Mode == domain.InstallModeRepair,
		})
		if ensureErr != nil {
			return s.failApply(ctx, state, in, ensureErr)
		}
		itemCount += result.ItemCount
	}
	if s.secrets != nil {
		if ovErr := s.secrets.ApplyInstallPlaintexts(ctx, in.Env, overrides, s.specs, actor); ovErr != nil {
			return s.failApply(ctx, state, in, ovErr)
		}
		if secErr := s.secrets.EnsureAutoSecrets(ctx, in.Env, s.specs, actor); secErr != nil {
			return s.failApply(ctx, state, in, secErr)
		}
	}
	s.InvalidateProbeCache()
	gaps, err := s.Gaps(ctx, in.Env)
	if err != nil {
		return s.failApply(ctx, state, in, err)
	}
	declaredGaps, err := s.bootstrap.MissingRefs(ctx, in.Env, s.nonSensitiveRefs(state.RepairKeys))
	if err != nil {
		return s.failApply(ctx, state, in, err)
	}
	gaps = mergeGaps(gaps, declaredGaps)
	now := s.now().UTC()
	leaseUntil := now.Add(s.lease)
	next := state
	next.LeaseUntil = &leaseUntil
	next.UpdatedAt = now
	next.LastError = ""
	updated, err := s.install.CompareAndSwap(ctx, next, state.Version)
	if err != nil {
		return ApplyResult{}, translate(err)
	}
	_ = s.audit.emit(ctx, actor, audit.ActionConfigInstallApply, ResourceTypeInstall, in.Env,
		audit.OutcomeSuccess, "", map[string]string{
			"namespaces": fmt.Sprintf("%d", len(s.specs.Namespaces())),
			"item_count": fmt.Sprintf("%d", itemCount),
			"mode":       string(state.Mode),
			"remaining":  fmt.Sprintf("%d", len(gaps)),
		})
	return ApplyResult{
		Namespaces:    len(s.specs.Namespaces()),
		ItemCount:     itemCount,
		RemainingGaps: gaps,
		State:         updated,
	}, nil
}

// filterOverrides 在 repair 轮次把提交值收窄到冻结白名单；首装原样返回。
func (s *InstallService) filterOverrides(state domain.InstallState,
	overrides map[string]string) (map[string]string, error) {
	if state.Mode != domain.InstallModeRepair || len(overrides) == 0 {
		return overrides, nil
	}
	allowed := make(map[string]struct{}, len(state.RepairKeys))
	for _, key := range state.RepairKeys {
		allowed[key] = struct{}{}
	}
	filtered := make(map[string]string, len(overrides))
	rejected := make([]string, 0)
	for key, value := range overrides {
		namespace, ok := s.namespaceFor(key)
		if !ok {
			rejected = append(rejected, key)
			continue
		}
		if _, ok := allowed[namespace+"/"+key]; !ok {
			rejected = append(rejected, key)
			continue
		}
		filtered[key] = value
	}
	if len(rejected) > 0 {
		return nil, apperr.BadRequest(fmt.Sprintf(
			"repair only accepts frozen blocking keys; rejected: %s", strings.Join(rejected, ", ")))
	}
	return filtered, nil
}

// namespaceFor 返回声明该键的 namespace。
func (s *InstallService) namespaceFor(key string) (string, bool) {
	for _, namespace := range s.specs.Namespaces() {
		if _, ok := s.specs.Lookup(namespace, key); ok {
			return namespace, true
		}
	}
	return "", false
}

func (s *InstallService) failApply(ctx context.Context, state domain.InstallState, in ApplyInput, cause error) (ApplyResult, error) {
	now := s.now().UTC()
	next := state
	next.Status = domain.InstallFailed
	next.Owner = ""
	next.LeaseUntil = nil
	next.LastError = truncateErr(cause.Error(), 512)
	next.UpdatedAt = now
	_, _ = s.install.CompareAndSwap(ctx, next, state.Version)
	_ = s.audit.emit(ctx, in.Actor, audit.ActionConfigInstallFail, ResourceTypeInstall, in.Env,
		audit.OutcomeFailure, next.LastError, nil)
	return ApplyResult{}, cause
}

// CompleteInput 是 complete 入参。
type CompleteInput struct {
	Env   string
	Owner string
	Actor Actor
}

// Complete 校验关键 namespace 已有 pointer 后进入 ready。
func (s *InstallService) Complete(ctx context.Context, in CompleteInput) (domain.InstallState, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.InstallState{}, err
	}
	state, err := s.requireHolder(ctx, in.Env, in.Owner)
	if err != nil {
		return domain.InstallState{}, err
	}
	for _, namespace := range s.specs.Namespaces() {
		if _, getErr := s.pointers.Get(ctx, in.Env, namespace); getErr == nil {
			continue
		}
		msg := fmt.Sprintf("namespace %q missing release pointer", namespace)
		now := s.now().UTC()
		next := state
		next.Status = domain.InstallFailed
		next.Owner = ""
		next.LeaseUntil = nil
		next.LastError = msg
		next.UpdatedAt = now
		_, _ = s.install.CompareAndSwap(ctx, next, state.Version)
		_ = s.audit.emit(ctx, in.Actor, audit.ActionConfigInstallFail, ResourceTypeInstall, in.Env,
			audit.OutcomeFailure, msg, nil)
		return domain.InstallState{}, apperr.BadRequest(msg)
	}
	gaps, err := s.Gaps(ctx, in.Env)
	if err != nil {
		return domain.InstallState{}, err
	}
	declaredGaps, err := s.bootstrap.MissingRefs(ctx, in.Env, s.nonSensitiveRefs(state.RepairKeys))
	if err != nil {
		return domain.InstallState{}, err
	}
	completeProbes, err := s.completeProbeGaps(ctx, in.Env)
	if err != nil {
		return domain.InstallState{}, err
	}
	gaps = mergeGaps(gaps, declaredGaps, completeProbes)
	if len(gaps) > 0 {
		keys := make([]string, 0, len(gaps))
		for _, gap := range gaps {
			keys = append(keys, gap.KeyRef())
		}
		return domain.InstallState{}, apperr.BadRequest(
			"install incomplete; blocking keys remain: " + strings.Join(keys, ", "))
	}
	if err := s.validateActiveSnapshots(ctx, in.Env); err != nil {
		return domain.InstallState{}, apperr.BadRequest(err.Error())
	}
	now := s.now().UTC()
	completed := now
	next := state
	next.Status = domain.InstallReady
	next.Owner = ""
	next.LeaseUntil = nil
	next.LastError = ""
	next.UpdatedAt = now
	next.CompletedAt = &completed
	updated, err := s.install.CompareAndSwap(ctx, next, state.Version)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	_ = s.audit.emit(ctx, in.Actor, audit.ActionConfigInstallComplete, ResourceTypeInstall, in.Env,
		audit.OutcomeSuccess, "", map[string]string{
			"status": "ready", "mode": string(state.Mode),
		})
	return updated, nil
}

// MarkStartupReady 在启动自举补齐后将安装态推进为 ready（模块字段规划 M4）。
//
// 与 Complete 不同：不要求安装租约持有者，也不因条件缺键 / 外部密钥暂缺而阻塞。
// 仅校验各声明 namespace 已有 release pointer（EnsureBaseline 已写入）。
// 已是 ready 时原样返回。条件缺键与连通性由后续 probeAndDegrade 处理。
func (s *InstallService) MarkStartupReady(ctx context.Context, env string) (domain.InstallState, error) {
	if !domain.ValidEnv(env) {
		return domain.InstallState{}, apperr.BadRequest("invalid env")
	}
	cur, err := s.install.Get(ctx, env)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	if cur.Status == domain.InstallReady {
		return cur, nil
	}
	for _, namespace := range s.specs.Namespaces() {
		if _, getErr := s.pointers.Get(ctx, env, namespace); getErr == nil {
			continue
		}
		return domain.InstallState{}, apperr.BadRequest(
			fmt.Sprintf("startup reconcile incomplete: namespace %q missing release pointer", namespace))
	}
	now := s.now().UTC()
	completed := now
	next := cur
	next.Status = domain.InstallReady
	next.Owner = ""
	next.LeaseUntil = nil
	next.RepairKeys = nil
	next.LastError = ""
	next.UpdatedAt = now
	next.CompletedAt = &completed
	updated, err := s.install.CompareAndSwap(ctx, next, cur.Version)
	if err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			return s.install.Get(ctx, env)
		}
		return domain.InstallState{}, translate(err)
	}
	_ = s.audit.emit(ctx, Actor{
		SubjectID: "system:config-startup-reconcile", ActorType: "system", Channel: "internal",
	}, audit.ActionConfigInstallComplete, ResourceTypeInstall, env,
		audit.OutcomeSuccess, "startup reconcile ready", map[string]string{
			"status": "ready", "reason": "startup_reconcile",
		})
	return updated, nil
}

// MarkDegraded 在连通性探测失败时把 ready CAS 为 failed，供启动路径调用。
func (s *InstallService) MarkDegraded(ctx context.Context, env, detail string) (domain.InstallState, error) {
	if !domain.ValidEnv(env) {
		return domain.InstallState{}, apperr.BadRequest("invalid env")
	}
	cur, err := s.install.Get(ctx, env)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	if cur.Status != domain.InstallReady {
		return cur, nil
	}
	s.InvalidateProbeCache()
	now := s.now().UTC()
	next := cur
	next.Status = domain.InstallFailed
	next.Owner = ""
	next.LeaseUntil = nil
	next.RepairKeys = nil
	next.LastError = truncateErr(detail, 512)
	next.UpdatedAt = now
	updated, err := s.install.CompareAndSwap(ctx, next, cur.Version)
	if err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			cur, getErr := s.install.Get(ctx, env)
			if getErr != nil {
				return domain.InstallState{}, translate(getErr)
			}
			return cur, nil
		}
		return domain.InstallState{}, translate(err)
	}
	_ = s.audit.emit(ctx, Actor{
		SubjectID: "system:config-infra-probe", ActorType: "system", Channel: "internal",
	}, audit.ActionConfigInstallFail, ResourceTypeInstall, env,
		audit.OutcomeFailure, next.LastError, map[string]string{"reason": "infra_probe"})
	return updated, nil
}

// RestoreReady 把「探测恢复后」的降级态拉回 ready（failed → ready 自愈）。
//
// 降级必须是可逆的：Vault 未解封、编排并发启动这类**瞬时**故障会让启动期探测
// 失败，若只降不升，一次竞态就把整栈永久钉在「未安装」——admin-api 进 setup-only、
// 其余进程按代码默认值报缺键（ADR-0018 决策 2 的副作用）。
//
// 只在 failed 且阻塞键已清空时生效：apply/complete 真正失败留下的 failed
// 仍有 gap，不会被这里误拉回。
func (s *InstallService) RestoreReady(ctx context.Context, env string) (domain.InstallState, error) {
	if !domain.ValidEnv(env) {
		return domain.InstallState{}, apperr.BadRequest("invalid env")
	}
	cur, err := s.install.Get(ctx, env)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	if cur.Status != domain.InstallFailed {
		return cur, nil
	}
	// 探测缓存可能还留着降级那一刻的结果，先失效再判定。
	s.InvalidateProbeCache()
	gaps, err := s.Gaps(ctx, env)
	if err != nil {
		return domain.InstallState{}, err
	}
	declared, err := s.bootstrap.MissingRefs(ctx, env, s.nonSensitiveRefs(cur.RepairKeys))
	if err != nil {
		return domain.InstallState{}, err
	}
	if len(mergeGaps(gaps, declared)) > 0 {
		return cur, nil
	}
	now := s.now().UTC()
	next := cur
	next.Status = domain.InstallReady
	next.Owner = ""
	next.LeaseUntil = nil
	next.RepairKeys = nil
	next.LastError = ""
	next.UpdatedAt = now
	if next.CompletedAt == nil {
		completed := now
		next.CompletedAt = &completed
	}
	updated, err := s.install.CompareAndSwap(ctx, next, cur.Version)
	if err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			// 并发（另一次恢复 / 安装向导）已推进状态：以库里的为准。
			return s.install.Get(ctx, env)
		}
		return domain.InstallState{}, translate(err)
	}
	_ = s.audit.emit(ctx, Actor{
		SubjectID: "system:config-infra-probe", ActorType: "system", Channel: "internal",
	}, audit.ActionConfigInstallComplete, ResourceTypeInstall, env,
		audit.OutcomeSuccess, "infra probe recovered", map[string]string{
			"status": "ready", "reason": "infra_probe_recovered",
		})
	return updated, nil
}

func (s *InstallService) missingInfraSecretGaps(ctx context.Context, env string) ([]RequiredGap, error) {
	values, err := s.bootstrap.MergedActiveValues(ctx, env)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 || s.secrets == nil {
		return nil, nil
	}
	out := make([]RequiredGap, 0, 2)
	for _, ref := range spec.RequiredInfraSecrets(values) {
		ok, err := s.secrets.SecretExists(ctx, env, ref.Namespace, ref.Key)
		if err != nil {
			return nil, err
		}
		if !ok {
			out = append(out, RequiredGap{
				Namespace: ref.Namespace, Key: ref.Key, Reason: spec.GapReasonSecretMissing,
			})
		}
	}
	return out, nil
}

const probeGapsCacheTTL = 30 * time.Second

func (s *InstallService) connectivityGaps(ctx context.Context, env string) ([]RequiredGap, error) {
	now := s.now()
	if s.probeCacheEnv == env && now.Sub(s.probeCacheAt) < probeGapsCacheTTL {
		return append([]RequiredGap(nil), s.probeCache...), nil
	}
	values, err := s.bootstrap.MergedActiveValues(ctx, env)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		s.probeCacheEnv, s.probeCacheAt, s.probeCache = env, now, nil
		return nil, nil
	}
	results := RunInfraProbes(ctx, ProbeInput{
		Env: env, Values: values, Secrets: s.secrets, ReportDeployEnvGaps: false,
	})
	gaps := ProbeResultsToGaps(results)
	s.probeCacheEnv, s.probeCacheAt, s.probeCache = env, now, gaps
	return append([]RequiredGap(nil), gaps...), nil
}

// completeProbeGaps 在 Complete 时强制包含 deploy_env 类缺口（不走短缓存）。
func (s *InstallService) completeProbeGaps(ctx context.Context, env string) ([]RequiredGap, error) {
	values, err := s.bootstrap.MergedActiveValues(ctx, env)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, nil
	}
	results := RunInfraProbes(ctx, ProbeInput{
		Env: env, Values: values, Secrets: s.secrets, ReportDeployEnvGaps: true,
	})
	return ProbeResultsToGaps(results), nil
}

// InvalidateProbeCache 在 apply / MarkDegraded 后强制下次重新探测。
func (s *InstallService) InvalidateProbeCache() {
	s.probeCacheAt = time.Time{}
	s.probeCache = nil
}

func (s *InstallService) validateActiveSnapshots(ctx context.Context, env string) error {
	for _, namespace := range s.specs.Namespaces() {
		values, hasRelease, err := s.bootstrap.activeValues(ctx, env, namespace)
		if err != nil {
			return err
		}
		if !hasRelease {
			continue
		}
		if err := s.specs.ValidateValues(namespace, values); err != nil {
			return err
		}
	}
	return nil
}

// nonSensitiveRefs 过滤 repair_keys 中的敏感键：敏感值在 config_secret，
// MissingRefs 按快照判定会把它们永久判缺。
func (s *InstallService) nonSensitiveRefs(refs []string) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		namespace, key, ok := strings.Cut(ref, "/")
		if !ok {
			continue
		}
		keySpec, found := s.specs.Lookup(namespace, key)
		if found && keySpec.Sensitive {
			continue
		}
		out = append(out, ref)
	}
	return out
}

func (s *InstallService) requireHolder(ctx context.Context, env, owner string) (domain.InstallState, error) {
	if !domain.ValidEnv(env) {
		return domain.InstallState{}, apperr.BadRequest("invalid env")
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return domain.InstallState{}, apperr.BadRequest("owner is required")
	}
	cur, err := s.install.Get(ctx, env)
	if err != nil {
		return domain.InstallState{}, translate(err)
	}
	if cur.Status == domain.InstallReady {
		return domain.InstallState{}, apperr.New(apperr.CodeInstallCompleted,
			"install already completed", nil)
	}
	now := s.now().UTC()
	if cur.Status != domain.InstallInstalling || !cur.LeaseActive(now) || cur.Owner != owner {
		return domain.InstallState{}, apperr.New(apperr.CodeInstallInProgress,
			"caller does not hold install lease", nil)
	}
	return cur, nil
}

func newInstallOwner() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return "install-" + hex.EncodeToString(buf[:])
}

func secureTokenEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func truncateErr(msg string, limit int) string {
	msg = strings.TrimSpace(msg)
	if limit <= 0 || len(msg) <= limit {
		return msg
	}
	return msg[:limit]
}

// mergeGaps 合并多组阻塞键并按 namespace/key 去重排序，保证响应稳定可断言。
func mergeGaps(groups ...[]RequiredGap) []RequiredGap {
	seen := make(map[string]struct{}, 8)
	merged := make([]RequiredGap, 0, 8)
	for _, group := range groups {
		for _, gap := range group {
			ref := gap.KeyRef()
			if _, dup := seen[ref]; dup {
				continue
			}
			seen[ref] = struct{}{}
			merged = append(merged, gap)
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].KeyRef() < merged[j].KeyRef() })
	return merged
}
