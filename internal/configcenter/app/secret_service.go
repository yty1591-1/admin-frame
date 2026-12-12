package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/pkg/envelope"
	"github.com/admin-frame/admin-frame/pkg/id"
)

const (
	// ResourceTypeSecret 是密钥审计资源类型。
	ResourceTypeSecret = "config_secret"
	// ResourceTypeGrant 是密钥授权审计资源类型。
	ResourceTypeGrant = "config_secret_grant"
)

// SecretResolveObserver 观测密钥解析结果（低基数；不含明文）。
type SecretResolveObserver interface {
	ObserveSecretResolve(result string, elapsed time.Duration)
	ObserveSecretPlaintextLeak()
}

// SecretService 是业务密钥管理与解析用例。
type SecretService struct {
	secrets  domain.SecretRepository
	grants   domain.SecretGrantRepository
	access   domain.SecretAccessRepository
	kek      envelope.KEKProvider
	specs    *spec.Registry
	audit    auditContext
	ids      id.Generator
	now      func() time.Time
	observer SecretResolveObserver
	// LeaseTTL 默认租约；上限 15m。
	LeaseTTL time.Duration
}

// NewSecretService 构造密钥用例；kek 仅用于 wrap（管理面）或 unwrap（config-api）。
func NewSecretService(
	secrets domain.SecretRepository,
	grants domain.SecretGrantRepository,
	access domain.SecretAccessRepository,
	kek envelope.KEKProvider,
	emitter audit.Emitter,
	ids id.Generator,
	opts Options,
) (*SecretService, error) {
	switch {
	case secrets == nil:
		return nil, apperr.Internal("secret service requires a repository", nil)
	case grants == nil:
		return nil, apperr.Internal("secret service requires a grant repository", nil)
	case kek == nil:
		return nil, apperr.Internal("secret service requires a kek provider", nil)
	case emitter == nil:
		return nil, apperr.Internal("secret service requires an audit emitter", nil)
	case ids == nil:
		return nil, apperr.Internal("secret service requires an id generator", nil)
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &SecretService{
		secrets:  secrets,
		grants:   grants,
		access:   access,
		kek:      kek,
		specs:    opts.Specs,
		audit:    newAuditContext(emitter, ids, opts, now),
		ids:      ids,
		now:      now,
		observer: opts.SecretObserver,
		LeaseTTL: 5 * time.Minute,
	}, nil
}

// enforceSecretRule 按 Registry 中的 SecretRule 校验明文（CC-R-14）。
//
// Specs 未注入或键未声明 Sensitive 时放行（兼容手工密钥名）；已声明则必须匹配。
func (s *SecretService) enforceSecretRule(namespace, name, plaintext string) error {
	if s.specs == nil {
		return nil
	}
	keySpec, ok := s.specs.Lookup(namespace, name)
	if !ok || !keySpec.Sensitive {
		return nil
	}
	if keySpec.SecretRule == nil {
		return apperr.BadRequest(fmt.Sprintf("sensitive key %s.%s missing secret_rule", namespace, name))
	}
	if err := keySpec.SecretRule.MatchPlaintext(plaintext); err != nil {
		return apperr.BadRequest(err.Error())
	}
	return nil
}

// requireAudit 写审计；失败则返回错误（CC-R-14 fail-closed，对齐 Item/Release）。
func (s *SecretService) requireAudit(ctx context.Context, actor Actor, action, resourceType, resourceID string,
	outcome audit.Outcome, reason string, attrs map[string]string) error {
	if err := s.audit.emit(ctx, actor, action, resourceType, resourceID, outcome, reason, attrs); err != nil {
		return apperr.Internal("emit config secret audit failed", err)
	}
	return nil
}

// CreateSecretInput 创建密钥入参。
type CreateSecretInput struct {
	Env                string
	Namespace          string
	Name               string
	Description        string
	Owner              string
	Plaintext          string
	DualVersion        bool
	RotateIntervalDays int
	ExpiresAt          *time.Time
	Actor              Actor
}

// CreateSecret 创建 draft 密钥并写入版本 1 密文；响应不含明文。
func (s *SecretService) CreateSecret(ctx context.Context, in CreateSecretInput) (domain.Secret, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.Secret{}, err
	}
	if strings.TrimSpace(in.Plaintext) == "" {
		return domain.Secret{}, apperr.BadRequest("plaintext is required")
	}
	if err := s.enforceSecretRule(in.Namespace, in.Name, in.Plaintext); err != nil {
		return domain.Secret{}, err
	}
	if in.RotateIntervalDays == 0 {
		in.RotateIntervalDays = 90
	}
	secretID, err := s.ids.Next()
	if err != nil {
		return domain.Secret{}, apperr.Internal("generate secret id failed", err)
	}
	versionID, err := s.ids.Next()
	if err != nil {
		return domain.Secret{}, apperr.Internal("generate secret version id failed", err)
	}
	now := s.now().UTC()
	aad := envelope.AAD(in.Env, in.Namespace, in.Name, 1)
	blob, err := envelope.Seal(s.kek, []byte(in.Plaintext), aad)
	if err != nil {
		return domain.Secret{}, apperr.Internal("encrypt secret failed", err)
	}
	active := int64(1)
	secret := domain.Secret{
		ID: secretID, Env: in.Env, Namespace: in.Namespace, Name: in.Name,
		Description: in.Description, Owner: in.Owner, Status: domain.SecretStatusActive,
		ActiveVersion: &active, Version: 1, RotateIntervalDays: in.RotateIntervalDays,
		DualVersion: in.DualVersion, ExpiresAt: in.ExpiresAt,
		CreatedBy: in.Actor.SubjectID, UpdatedBy: in.Actor.SubjectID,
		CreatedAt: now, UpdatedAt: now, Fingerprint: blob.ValueHash,
	}
	if err := secret.Validate(); err != nil {
		return domain.Secret{}, apperr.BadRequest(err.Error())
	}
	version := domain.SecretVersion{
		ID: versionID, SecretID: secretID, Version: 1,
		Ciphertext: blob.Ciphertext, Nonce: blob.Nonce, WrappedDEK: blob.WrappedDEK,
		KEKKeyID: blob.KEKKeyID, Algorithm: blob.Algorithm, ValueHash: blob.ValueHash,
		Status: domain.SecretVersionActive, CreatedBy: in.Actor.SubjectID, CreatedAt: now,
	}
	if err := version.Validate(); err != nil {
		return domain.Secret{}, apperr.BadRequest(err.Error())
	}
	if err := s.secrets.Create(ctx, secret, version); err != nil {
		if errors.Is(err, domain.ErrDuplicateKey) {
			return domain.Secret{}, apperr.Conflict("secret already exists")
		}
		return domain.Secret{}, apperr.Internal("create secret failed", err)
	}
	if err := s.requireAudit(ctx, in.Actor, audit.ActionConfigSecretCreate, ResourceTypeSecret,
		strconv.FormatInt(secretID, 10), audit.OutcomeSuccess, "", map[string]string{
			"env": in.Env, "namespace": in.Namespace, "name": in.Name,
			"version": "1", "fingerprint": blob.ValueHash,
		}); err != nil {
		return domain.Secret{}, err
	}
	return secret, nil
}

func (s *SecretService) applyRevoke(ctx context.Context, secret *domain.Secret, now time.Time, actor Actor, reason string) error {
	if secret.ActiveVersion != nil {
		_ = s.secrets.UpdateVersionStatus(ctx, secret.ID, *secret.ActiveVersion,
			domain.SecretVersionActive, domain.SecretVersionRevoked, now)
	}
	secret.Status = domain.SecretStatusRevoked
	return s.requireAudit(ctx, actor, audit.ActionConfigSecretRevoke, ResourceTypeSecret,
		strconv.FormatInt(secret.ID, 10), audit.OutcomeSuccess, reason, map[string]string{
			"env": secret.Env, "namespace": secret.Namespace, "name": secret.Name,
		})
}

// RotateSecretInput 轮换入参。
//
// Source 为空时按明文轮换，供安装向导覆盖。控制台必须显式传 source。
type RotateSecretInput struct {
	ID        int64
	Source    string
	Plaintext string
	Reason    string
	FileName  string
	Actor     Actor
}

// RotateSecret 立即轮换：新版本生效，旧版本进入 grace。
func (s *SecretService) RotateSecret(ctx context.Context, in RotateSecretInput) (domain.Secret, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.Secret{}, err
	}
	reason, err := normalizeAuditReason(in.Reason)
	if err != nil {
		return domain.Secret{}, err
	}
	secret, err := s.secrets.GetByID(ctx, in.ID)
	if err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	plaintext, err := s.materialForRotate(secret, in.Source, in.Plaintext)
	if err != nil {
		return domain.Secret{}, err
	}
	if err := s.enforceSecretRule(secret.Namespace, secret.Name, plaintext); err != nil {
		return domain.Secret{}, err
	}
	if !secret.CanRotate() {
		return domain.Secret{}, apperr.Conflict("secret cannot be rotated in current status")
	}
	oldVersion := int64(0)
	if secret.ActiveVersion != nil {
		oldVersion = *secret.ActiveVersion
	}
	newVersionNo := oldVersion + 1
	now := s.now().UTC()
	aad := envelope.AAD(secret.Env, secret.Namespace, secret.Name, newVersionNo)
	blob, err := envelope.Seal(s.kek, []byte(plaintext), aad)
	if err != nil {
		return domain.Secret{}, apperr.Internal("encrypt rotated secret failed", err)
	}
	versionID, err := s.ids.Next()
	if err != nil {
		return domain.Secret{}, apperr.Internal("generate version id failed", err)
	}
	version := domain.SecretVersion{
		ID: versionID, SecretID: secret.ID, Version: newVersionNo,
		Ciphertext: blob.Ciphertext, Nonce: blob.Nonce, WrappedDEK: blob.WrappedDEK,
		KEKKeyID: blob.KEKKeyID, Algorithm: blob.Algorithm, ValueHash: blob.ValueHash,
		Status: domain.SecretVersionActive, CreatedBy: in.Actor.SubjectID, CreatedAt: now,
	}
	if err := s.secrets.AppendVersion(ctx, version); err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	if oldVersion > 0 {
		if err := s.secrets.UpdateVersionStatus(ctx, secret.ID, oldVersion,
			domain.SecretVersionActive, domain.SecretVersionGrace, now); err != nil {
			return domain.Secret{}, mapSecretErr(err)
		}
	}
	expected := secret.Version
	secret.ActiveVersion = &newVersionNo
	secret.Fingerprint = blob.ValueHash
	secret.UpdatedBy = in.Actor.SubjectID
	secret.UpdatedAt = now
	secret.LastRotatedAt = &now
	secret.Version++
	if err := s.secrets.UpdateCAS(ctx, secret, expected); err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	attrs := map[string]string{
		"env": secret.Env, "namespace": secret.Namespace, "name": secret.Name,
		"old_version": strconv.FormatInt(oldVersion, 10),
		"new_version": strconv.FormatInt(newVersionNo, 10), "fingerprint": blob.ValueHash,
	}
	if source := strings.TrimSpace(in.Source); source != "" {
		attrs["source"] = source
	}
	if fileName := strings.TrimSpace(in.FileName); fileName != "" {
		attrs["file_name"] = fileName
	}
	if err := s.requireAudit(ctx, in.Actor, audit.ActionConfigSecretRotate, ResourceTypeSecret,
		strconv.FormatInt(secret.ID, 10), audit.OutcomeSuccess, reason, attrs); err != nil {
		return domain.Secret{}, err
	}
	return secret, nil
}

// RevokeSecret 立即吊销当前生效版本；reason 必填并写入审计。
func (s *SecretService) RevokeSecret(ctx context.Context, secretID int64, reason string, actor Actor) (domain.Secret, error) {
	if err := requireActor(actor); err != nil {
		return domain.Secret{}, err
	}
	normalized, err := normalizeAuditReason(reason)
	if err != nil {
		return domain.Secret{}, err
	}
	secret, err := s.secrets.GetByID(ctx, secretID)
	if err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	if !secret.CanRevoke() {
		return domain.Secret{}, apperr.Conflict("secret cannot be revoked in current status")
	}
	now := s.now().UTC()
	if err := s.applyRevoke(ctx, &secret, now, actor, normalized); err != nil {
		return domain.Secret{}, err
	}
	expected := secret.Version
	secret.UpdatedBy = actor.SubjectID
	secret.UpdatedAt = now
	secret.Version++
	if err := s.secrets.UpdateCAS(ctx, secret, expected); err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	return secret, nil
}

// ActivateVersionInput 是激活历史版本入参（CC-R-14：须破玻璃）。
type ActivateVersionInput struct {
	SecretID         int64
	Version          int64
	BreakGlass       bool
	BreakGlassReason string
	Actor            Actor
}

// ActivateVersion 回滚激活指定版本；须显式 break_glass（绕过轮换审批）。
func (s *SecretService) ActivateVersion(ctx context.Context, in ActivateVersionInput) (domain.Secret, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.Secret{}, err
	}
	if !in.BreakGlass {
		return domain.Secret{}, apperr.BadRequest(
			"activate version requires break_glass=true (bypasses rotate approval; CC-R-14)")
	}
	if strings.TrimSpace(in.BreakGlassReason) == "" {
		return domain.Secret{}, apperr.BadRequest("break_glass_reason is required to activate a secret version")
	}
	secret, err := s.secrets.GetByID(ctx, in.SecretID)
	if err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	target, err := s.secrets.GetVersion(ctx, in.SecretID, in.Version)
	if err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	if target.Status == domain.SecretVersionDestroyed || target.Status == domain.SecretVersionRevoked {
		return domain.Secret{}, apperr.Conflict("version cannot be activated")
	}
	now := s.now().UTC()
	if secret.ActiveVersion != nil && *secret.ActiveVersion != in.Version {
		if err := s.secrets.UpdateVersionStatus(ctx, in.SecretID, *secret.ActiveVersion,
			domain.SecretVersionActive, domain.SecretVersionGrace, now); err != nil {
			return domain.Secret{}, mapSecretErr(err)
		}
	}
	if target.Status != domain.SecretVersionActive {
		if err := s.secrets.UpdateVersionStatus(ctx, in.SecretID, in.Version, target.Status, domain.SecretVersionActive, now); err != nil {
			return domain.Secret{}, mapSecretErr(err)
		}
	}
	expected := secret.Version
	secret.ActiveVersion = &in.Version
	secret.Fingerprint = target.ValueHash
	secret.Status = domain.SecretStatusActive
	secret.UpdatedBy = in.Actor.SubjectID
	secret.UpdatedAt = now
	secret.Version++
	if err := s.secrets.UpdateCAS(ctx, secret, expected); err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	if err := s.requireAudit(ctx, in.Actor, audit.ActionConfigSecretRotate, ResourceTypeSecret,
		strconv.FormatInt(secret.ID, 10), audit.OutcomeSuccess, "break_glass_activate", map[string]string{
			"env": secret.Env, "namespace": secret.Namespace, "name": secret.Name,
			"version":     strconv.FormatInt(in.Version, 10),
			"break_glass": "true", "break_glass_reason": strings.TrimSpace(in.BreakGlassReason),
		}); err != nil {
		return domain.Secret{}, err
	}
	return secret, nil
}

// CreateGrantInput 授权入参。
type CreateGrantInput struct {
	SecretID        int64
	ServiceIdentity string
	ExpiresAt       *time.Time
	Reason          string
	Actor           Actor
}

// CreateGrant 立即授予服务解析权限。
func (s *SecretService) CreateGrant(ctx context.Context, in CreateGrantInput) (domain.SecretGrant, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.SecretGrant{}, err
	}
	reason, err := normalizeAuditReason(in.Reason)
	if err != nil {
		return domain.SecretGrant{}, err
	}
	secret, err := s.secrets.GetByID(ctx, in.SecretID)
	if err != nil {
		return domain.SecretGrant{}, mapSecretErr(err)
	}
	if !secret.CanGrant() {
		return domain.SecretGrant{}, apperr.Conflict("secret cannot accept grant in current status")
	}
	grantID, err := s.ids.Next()
	if err != nil {
		return domain.SecretGrant{}, apperr.Internal("generate grant id failed", err)
	}
	now := s.now().UTC()
	grant := domain.SecretGrant{
		ID: grantID, Env: secret.Env, Namespace: secret.Namespace,
		ServiceIdentity: strings.TrimSpace(in.ServiceIdentity), SecretID: secret.ID,
		Permission: "resolve", ExpiresAt: in.ExpiresAt,
		CreatedBy: in.Actor.SubjectID, CreatedAt: now,
	}
	if err := grant.Validate(); err != nil {
		return domain.SecretGrant{}, apperr.BadRequest(err.Error())
	}
	if err := s.grants.Create(ctx, grant); err != nil {
		if errors.Is(err, domain.ErrDuplicateKey) {
			return domain.SecretGrant{}, apperr.Conflict("grant already exists")
		}
		return domain.SecretGrant{}, apperr.Internal("create grant failed", err)
	}
	if err := s.requireAudit(ctx, in.Actor, audit.ActionConfigSecretGrant, ResourceTypeGrant,
		strconv.FormatInt(grantID, 10), audit.OutcomeSuccess, reason, map[string]string{
			"env": secret.Env, "namespace": secret.Namespace, "name": secret.Name,
			"secret_id":        strconv.FormatInt(secret.ID, 10),
			"service_identity": grant.ServiceIdentity, "op": "create",
		}); err != nil {
		return domain.SecretGrant{}, err
	}
	return grant, nil
}

// RevokeGrantInput 吊销授权入参。
type RevokeGrantInput struct {
	SecretID int64
	GrantID  int64
	Reason   string
	Actor    Actor
}

// RevokeGrant 收回授权。
func (s *SecretService) RevokeGrant(ctx context.Context, in RevokeGrantInput) (domain.SecretGrant, error) {
	if err := requireActor(in.Actor); err != nil {
		return domain.SecretGrant{}, err
	}
	reason, err := normalizeAuditReason(in.Reason)
	if err != nil {
		return domain.SecretGrant{}, err
	}
	secretID, grantID, actor := in.SecretID, in.GrantID, in.Actor
	grant, err := s.grants.GetByID(ctx, grantID)
	if err != nil {
		return domain.SecretGrant{}, mapSecretErr(err)
	}
	if grant.SecretID != secretID {
		return domain.SecretGrant{}, apperr.NotFound("grant not found")
	}
	secret, err := s.secrets.GetByID(ctx, secretID)
	if err != nil {
		return domain.SecretGrant{}, mapSecretErr(err)
	}
	now := s.now().UTC()
	if err := s.grants.Revoke(ctx, grantID, now); err != nil {
		return domain.SecretGrant{}, mapSecretErr(err)
	}
	grant.RevokedAt = &now
	if err := s.requireAudit(ctx, actor, audit.ActionConfigSecretGrantRevoke, ResourceTypeGrant,
		strconv.FormatInt(grantID, 10), audit.OutcomeSuccess, reason, map[string]string{
			"env": secret.Env, "namespace": secret.Namespace, "name": secret.Name,
			"secret_id": strconv.FormatInt(secretID, 10), "op": "revoke",
		}); err != nil {
		return domain.SecretGrant{}, err
	}
	return grant, nil
}

// ResolveInput 内部解析入参。
type ResolveInput struct {
	Env             string
	Namespace       string
	Names           []string
	ServiceIdentity string
	TraceID         string
}

// ResolveResult 单条解析结果。
type ResolveResult struct {
	Name           string
	Version        int64
	Value          string
	GraceVersion   *int64
	GraceValue     string
	LeaseExpiresAt time.Time
}

// Resolve 校验 grant 后解密；单次 ≤ 20 key。
func (s *SecretService) Resolve(ctx context.Context, in ResolveInput) ([]ResolveResult, error) {
	start := s.now()
	observe := func(result string) {
		if s.observer != nil {
			s.observer.ObserveSecretResolve(result, s.now().Sub(start))
		}
	}
	if strings.TrimSpace(in.ServiceIdentity) == "" {
		observe("denied")
		return nil, apperr.Forbidden("service identity required")
	}
	if len(in.Names) == 0 || len(in.Names) > 20 {
		observe("error")
		return nil, apperr.BadRequest("names must contain 1..20 items")
	}
	now := s.now().UTC()
	leaseTTL := s.LeaseTTL
	if leaseTTL <= 0 || leaseTTL > 15*time.Minute {
		leaseTTL = 5 * time.Minute
	}
	leaseExpires := now.Add(leaseTTL)
	out := make([]ResolveResult, 0, len(in.Names))
	for _, name := range in.Names {
		secret, err := s.secrets.GetByName(ctx, in.Env, in.Namespace, name)
		if err != nil {
			s.recordAccess(ctx, in, name, 0, "not_found")
			observe("error")
			return nil, apperr.NotFound(fmt.Sprintf("secret %q not found", name))
		}
		if secret.Status != domain.SecretStatusActive || secret.ActiveVersion == nil {
			s.recordAccess(ctx, in, name, 0, "not_found")
			observe("error")
			return nil, apperr.NotFound(fmt.Sprintf("secret %q is not active", name))
		}
		if _, err := s.grants.FindActive(ctx, in.Env, in.Namespace, in.ServiceIdentity, secret.ID, now); err != nil {
			s.recordAccess(ctx, in, name, *secret.ActiveVersion, "denied")
			if auditErr := s.requireAudit(ctx, Actor{SubjectID: in.ServiceIdentity, ActorType: "service", TraceID: in.TraceID},
				audit.ActionConfigSecretResolve, ResourceTypeSecret, strconv.FormatInt(secret.ID, 10),
				audit.OutcomeDenied, "missing grant", map[string]string{
					"env": in.Env, "namespace": in.Namespace, "name": name,
					"service_identity": in.ServiceIdentity,
				}); auditErr != nil {
				observe("error")
				return nil, auditErr
			}
			observe("denied")
			return nil, apperr.Forbidden("secret resolve denied")
		}
		version, err := s.secrets.GetVersion(ctx, secret.ID, *secret.ActiveVersion)
		if err != nil {
			observe("error")
			return nil, apperr.Internal("load secret version failed", err)
		}
		plain, err := envelope.Open(s.kek, envelope.Blob{
			Ciphertext: version.Ciphertext, Nonce: version.Nonce, WrappedDEK: version.WrappedDEK,
			KEKKeyID: version.KEKKeyID, Algorithm: version.Algorithm, ValueHash: version.ValueHash,
		}, envelope.AAD(secret.Env, secret.Namespace, secret.Name, version.Version))
		if err != nil {
			s.recordAccess(ctx, in, name, version.Version, "kms_unavailable")
			observe("unavailable")
			return nil, apperr.Unavailable("secret decryption unavailable")
		}
		item := ResolveResult{
			Name: name, Version: version.Version, Value: string(plain), LeaseExpiresAt: leaseExpires,
		}
		if secret.DualVersion {
			if grace, gerr := s.findGrace(ctx, secret.ID, version.Version); gerr == nil {
				gplain, gerr := envelope.Open(s.kek, envelope.Blob{
					Ciphertext: grace.Ciphertext, Nonce: grace.Nonce, WrappedDEK: grace.WrappedDEK,
					KEKKeyID: grace.KEKKeyID, Algorithm: grace.Algorithm, ValueHash: grace.ValueHash,
				}, envelope.AAD(secret.Env, secret.Namespace, secret.Name, grace.Version))
				if gerr == nil {
					gv := grace.Version
					item.GraceVersion = &gv
					item.GraceValue = string(gplain)
				}
			}
		}
		out = append(out, item)
		s.recordAccess(ctx, in, name, version.Version, "ok")
		if auditErr := s.requireAudit(ctx, Actor{SubjectID: in.ServiceIdentity, ActorType: "service", TraceID: in.TraceID},
			audit.ActionConfigSecretResolve, ResourceTypeSecret, strconv.FormatInt(secret.ID, 10),
			audit.OutcomeSuccess, "", map[string]string{
				"env": in.Env, "namespace": in.Namespace, "name": name,
				"version":          strconv.FormatInt(version.Version, 10),
				"service_identity": in.ServiceIdentity,
			}); auditErr != nil {
			observe("error")
			return nil, auditErr
		}
	}
	observe("ok")
	return out, nil
}

func (s *SecretService) findGrace(ctx context.Context, secretID, activeVersion int64) (domain.SecretVersion, error) {
	versions, _, err := s.secrets.ListVersions(ctx, secretID, 50, 0)
	if err != nil {
		return domain.SecretVersion{}, err
	}
	for _, meta := range versions {
		if meta.Status == domain.SecretVersionGrace && meta.Version != activeVersion {
			return s.secrets.GetVersion(ctx, secretID, meta.Version)
		}
	}
	return domain.SecretVersion{}, domain.ErrNotFound
}

func (s *SecretService) recordAccess(ctx context.Context, in ResolveInput, name string, version int64, result string) {
	if s.access == nil {
		return
	}
	_ = s.access.Append(ctx, domain.SecretAccess{
		OccurredAt: s.now().UTC(), ServiceIdentity: in.ServiceIdentity,
		SecretName: name, SecretVersion: version, Result: result, TraceID: in.TraceID,
	})
}

// Get 按主键读取密钥元数据。
func (s *SecretService) Get(ctx context.Context, secretID int64) (domain.Secret, error) {
	secret, err := s.secrets.GetByID(ctx, secretID)
	if err != nil {
		return domain.Secret{}, mapSecretErr(err)
	}
	loaded := []domain.Secret{secret}
	if err := s.attachLastRotated(ctx, loaded); err != nil {
		return domain.Secret{}, err
	}
	return loaded[0], nil
}

// List 分页列出密钥元数据。
func (s *SecretService) List(ctx context.Context, env, namespace string, status domain.SecretStatus, limit, offset int) ([]domain.Secret, int, error) {
	items, total, err := s.secrets.List(ctx, env, namespace, status, limit, offset)
	if err != nil {
		return nil, 0, mapSecretErr(err)
	}
	if err := s.attachLastRotated(ctx, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// CountByEnv 统计某环境下指定状态的密钥数量，跨命名空间。
func (s *SecretService) CountByEnv(ctx context.Context, env string, status domain.SecretStatus) (int, error) {
	if !domain.ValidEnv(env) {
		return 0, apperr.BadRequest("invalid env")
	}
	if status != "" && !status.Valid() {
		return 0, apperr.BadRequest(fmt.Sprintf("invalid secret status %q", status))
	}
	total, err := s.secrets.CountByEnv(ctx, env, status)
	if err != nil {
		return 0, mapSecretErr(err)
	}
	return total, nil
}

// ListVersions 分页列出密文版本元数据。
func (s *SecretService) ListVersions(ctx context.Context, secretID int64, limit, offset int) ([]domain.SecretVersion, int, error) {
	if _, err := s.secrets.GetByID(ctx, secretID); err != nil {
		return nil, 0, mapSecretErr(err)
	}
	return s.secrets.ListVersions(ctx, secretID, limit, offset)
}

// ListGrants 列出密钥授权。
func (s *SecretService) ListGrants(ctx context.Context, secretID int64) ([]domain.SecretGrant, error) {
	if _, err := s.secrets.GetByID(ctx, secretID); err != nil {
		return nil, mapSecretErr(err)
	}
	grants, err := s.grants.ListBySecret(ctx, secretID)
	if err != nil {
		return nil, mapSecretErr(err)
	}
	active := grants[:0]
	for _, grant := range grants {
		if grant.RevokedAt == nil {
			active = append(active, grant)
		}
	}
	return active, nil
}

func (s *SecretService) lookupRule(namespace, name string) *domain.SecretRule {
	if s.specs == nil {
		return nil
	}
	keySpec, ok := s.specs.Lookup(namespace, name)
	if !ok {
		return nil
	}
	return keySpec.SecretRule
}

func (s *SecretService) materialForRotate(secret domain.Secret, source, plaintext string) (string, error) {
	source = strings.ToLower(strings.TrimSpace(source))
	rule := s.lookupRule(secret.Namespace, secret.Name)
	switch source {
	case "":
		// 安装向导覆盖：空 source 仍接受明文，不受 AllowedSources 约束。
		if strings.TrimSpace(plaintext) == "" {
			return "", apperr.BadRequest("plaintext is required")
		}
		return plaintext, nil
	case domain.SecretSourceGenerate, domain.SecretSourcePlaintext, domain.SecretSourceFile, domain.SecretSourceRef:
		if rule == nil || !rule.AllowsSource(source) {
			return "", apperr.BadRequest("source=" + source + " is not allowed for this secret")
		}
	default:
		return "", apperr.BadRequest("invalid source")
	}

	switch source {
	case domain.SecretSourceGenerate:
		value, err := rule.GenerateMaterial()
		if err != nil {
			return "", apperr.BadRequest(err.Error())
		}
		return value, nil
	case domain.SecretSourcePlaintext, domain.SecretSourceRef:
		if strings.TrimSpace(plaintext) == "" {
			return "", apperr.BadRequest("plaintext is required")
		}
		return plaintext, nil
	case domain.SecretSourceFile:
		if domain.DisplayAlgorithm(rule) == domain.SecretAlgorithmFCMSAJSON {
			if err := domain.ValidateServiceAccountJSON(plaintext); err != nil {
				return "", apperr.BadRequest(err.Error())
			}
		}
		if strings.TrimSpace(plaintext) == "" {
			return "", apperr.BadRequest("plaintext is required")
		}
		return plaintext, nil
	default:
		return "", apperr.BadRequest("invalid source")
	}
}

func (s *SecretService) attachLastRotated(ctx context.Context, secrets []domain.Secret) error {
	if len(secrets) == 0 {
		return nil
	}
	ids := make([]int64, len(secrets))
	for i, secret := range secrets {
		ids[i] = secret.ID
	}
	rotated, err := s.secrets.LastRotatedAt(ctx, ids)
	if err != nil {
		return mapSecretErr(err)
	}
	for i := range secrets {
		at, ok := rotated[secrets[i].ID]
		if !ok {
			continue
		}
		stamp := at
		secrets[i].LastRotatedAt = &stamp
	}
	return nil
}

// ListAccesses 分页列出密钥访问审计。
func (s *SecretService) ListAccesses(ctx context.Context, secretID int64, limit, offset int) ([]domain.SecretAccess, int, error) {
	secret, err := s.secrets.GetByID(ctx, secretID)
	if err != nil {
		return nil, 0, mapSecretErr(err)
	}
	if s.access == nil {
		return nil, 0, nil
	}
	return s.access.ListBySecretName(ctx, secret.Env, secret.Namespace, secret.Name, limit, offset)
}

func mapSecretErr(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return apperr.NotFound("secret not found")
	case errors.Is(err, domain.ErrDuplicateKey):
		return apperr.Conflict("secret conflict")
	case errors.Is(err, domain.ErrVersionConflict), errors.Is(err, domain.ErrStateConflict):
		return apperr.Conflict("secret version or state conflict")
	default:
		return apperr.Internal("secret operation failed", err)
	}
}
