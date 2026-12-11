package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

const bootstrapReviewer = "system:config-bootstrap-reviewer"

// EnsureAutoSecrets 对敏感键按声明缺项策略幂等补齐（D16 / AC-CC-17 / 模块字段规划 M3）。
//
// 缺项策略取自 SecretRule.EnvMissing（空则兼容推导）：
//   - generate：生成可用本地材料
//   - placeholder：生成不可真投递的占位材料（仅显式声明时）
//   - require：缺失则 fail-fast
//   - skip：留给运维后续录入
//
// 已存在同名密钥时只补 grant。
func (s *SecretService) EnsureAutoSecrets(ctx context.Context, env string, registry *spec.Registry, actor Actor) error {
	if registry == nil {
		return apperr.Internal("secret bootstrap requires registry", nil)
	}
	if err := requireActor(actor); err != nil {
		return err
	}
	reviewer := Actor{
		SubjectID: bootstrapReviewer,
		ActorType: "system",
		Channel:   actor.Channel,
		TraceID:   actor.TraceID,
	}
	for _, namespace := range registry.Namespaces() {
		for _, keySpec := range registry.List(namespace) {
			if !keySpec.Sensitive {
				continue
			}
			if keySpec.SecretRule == nil {
				if keySpec.Required {
					_, err := s.secrets.GetByName(ctx, env, namespace, keySpec.Key)
					if errors.Is(err, domain.ErrNotFound) {
						return apperr.BadRequest(fmt.Sprintf(
							"required secret %s.%s missing and has no secret_rule", namespace, keySpec.Key))
					}
				}
				continue
			}
			policy := keySpec.SecretRule.EffectiveMissingPolicy(env)
			secret, err := s.secrets.GetByName(ctx, env, namespace, keySpec.Key)
			if err == nil {
				if err := s.ensureBootstrapGrant(ctx, secret, reviewer); err != nil {
					return err
				}
				continue
			} else if !errors.Is(err, domain.ErrNotFound) {
				return apperr.Internal("lookup secret failed", err)
			}

			switch policy {
			case domain.SecretMissingSkip:
				if keySpec.Required {
					return apperr.BadRequest(fmt.Sprintf(
						"required secret %s.%s missing and cannot auto-generate", namespace, keySpec.Key))
				}
				continue
			case domain.SecretMissingRequire:
				return apperr.BadRequest(fmt.Sprintf(
					"required secret %s.%s missing and env_missing=require", namespace, keySpec.Key))
			case domain.SecretMissingGenerate, domain.SecretMissingPlaceholder:
			default:
				return apperr.Internal(fmt.Sprintf(
					"secret %s.%s has unsupported env_missing %q", namespace, keySpec.Key, policy), nil)
			}

			var plaintext string
			if policy == domain.SecretMissingPlaceholder {
				plaintext, err = keySpec.SecretRule.GenerateForBootstrap()
			} else if keySpec.SecretRule.AutoGenerate {
				plaintext, err = keySpec.SecretRule.Generate()
			} else {
				plaintext, err = keySpec.SecretRule.GenerateMaterial()
			}
			if err != nil {
				return apperr.Internal("generate secret failed", err)
			}
			desc := keySpec.Description
			if policy == domain.SecretMissingPlaceholder {
				desc = strings.TrimSpace(desc + " " + domain.BootstrapPlaceholderMarker)
			}
			secret, err = s.CreateSecret(ctx, CreateSecretInput{
				Env: env, Namespace: namespace, Name: keySpec.Key,
				Description: desc, Owner: keySpec.Owner,
				Plaintext: plaintext, Actor: actor,
			})
			if err != nil {
				return err
			}
			if err := s.ensureBootstrapGrant(ctx, secret, reviewer); err != nil {
				return err
			}
		}
	}
	return nil
}

// ensureBootstrapGrant 为启动期服务身份补齐可解析授权（幂等）。
//
// 默认覆盖 admin/biz/c/worker 短名与 spiffe://local/*；可用
// CONFIG_BOOTSTRAP_GRANT_IDENTITY 覆盖（逗号分隔）。JWT 等密钥须被
// 各业务进程 CONFIG_SERVICE_IDENTITY 命中，否则 resolve 返回 forbidden。
func (s *SecretService) ensureBootstrapGrant(ctx context.Context, secret domain.Secret, reviewer Actor) error {
	if secret.Status != domain.SecretStatusActive {
		return nil
	}
	submitter := Actor{
		SubjectID: "system:config-bootstrap",
		ActorType: "system",
		Channel:   reviewer.Channel,
		TraceID:   reviewer.TraceID,
	}
	identities, err := bootstrapGrantIdentities(secret.Env)
	if err != nil {
		return err
	}
	for _, identity := range identities {
		if _, err := s.grants.FindActive(ctx, secret.Env, secret.Namespace, identity, secret.ID, s.now().UTC()); err == nil {
			continue
		}
		if _, err := s.CreateGrant(ctx, CreateGrantInput{
			SecretID: secret.ID, ServiceIdentity: identity,
			Reason: "config bootstrap grant", Actor: submitter,
		}); err != nil {
			return err
		}
	}
	return nil
}

// bootstrapGrantIdentities 返回启动期应获得 resolve 授权的服务身份列表。
//
// staging/prod 必须显式配置 CONFIG_BOOTSTRAP_GRANT_IDENTITY，禁止默认过宽 grant（CC-R-05）。
func bootstrapGrantIdentities(env string) ([]string, error) {
	raw := strings.TrimSpace(os.Getenv("CONFIG_BOOTSTRAP_GRANT_IDENTITY"))
	if raw != "" {
		parts := strings.Split(raw, ",")
		out := make([]string, 0, len(parts))
		seen := make(map[string]struct{}, len(parts))
		for _, part := range parts {
			id := strings.TrimSpace(part)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	switch strings.ToLower(strings.TrimSpace(env)) {
	case domain.EnvProd, domain.EnvStaging:
		return nil, apperr.BadRequest(
			"CONFIG_BOOTSTRAP_GRANT_IDENTITY is required when env=" + strings.TrimSpace(env) +
				" (refusing default wide bootstrap grants; CC-R-05)")
	}
	return []string{
		"admin-api", "biz-api", "c-api", "worker",
		"spiffe://local/admin-api", "spiffe://local/biz-api",
		"spiffe://local/c-api", "spiffe://local/worker",
	}, nil
}
