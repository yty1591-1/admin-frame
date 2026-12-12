package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/pkg/envelope"
)

func newSecretService(t *testing.T) (*app.SecretService, *memory.SecretRepositories) {
	t.Helper()
	repos := memory.NewSecrets()
	kek, err := envelope.NewLocalKEK(bytes32(0x42), "local/test")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := app.NewSecretService(repos.Secrets, repos.Grants, repos.Access, kek,
		&fakeEmitter{}, newIDs(), app.Options{Service: "test", Now: func() time.Time {
			return time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
		}})
	if err != nil {
		t.Fatal(err)
	}
	return svc, repos
}

func bytes32(b byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = b
	}
	return out
}

func TestCreateSecretIsActive(t *testing.T) {
	svc, _ := newSecretService(t)
	ctx := context.Background()
	secret, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "super-secret-value",
		Actor: app.Actor{SubjectID: "u-create", Channel: "admin"},
	})
	if err != nil {
		t.Fatalf("CreateSecret: %v", err)
	}
	if secret.Status != domain.SecretStatusActive {
		t.Fatalf("status = %s, want active", secret.Status)
	}
}

func TestSecretLifecycleAndResolve(t *testing.T) {
	svc, _ := newSecretService(t)
	ctx := context.Background()
	creator := app.Actor{SubjectID: "u-create", Channel: "admin"}

	secret, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "super-secret-value", Actor: creator,
	})
	if err != nil {
		t.Fatalf("CreateSecret: %v", err)
	}
	if secret.Fingerprint == "" || strings.Contains(secret.Fingerprint, "super-secret") {
		t.Fatalf("fingerprint leaked plaintext: %q", secret.Fingerprint)
	}
	if secret.Status != domain.SecretStatusActive {
		t.Fatalf("status = %s", secret.Status)
	}

	grant, err := svc.CreateGrant(ctx, app.CreateGrantInput{
		SecretID: secret.ID, ServiceIdentity: "spiffe://local/biz-api",
		Reason: "grant biz-api", Actor: creator,
	})
	if err != nil {
		t.Fatalf("CreateGrant: %v", err)
	}
	if grant.Permission != "resolve" {
		t.Fatalf("grant permission = %s, want resolve", grant.Permission)
	}

	if _, err := svc.Resolve(ctx, app.ResolveInput{
		Env: "dev", Namespace: "platform", Names: []string{"platform.demo.hmac_key"},
		ServiceIdentity: "spiffe://local/other",
	}); err == nil {
		t.Fatal("resolve without grant must fail")
	}
	items, err := svc.Resolve(ctx, app.ResolveInput{
		Env: "dev", Namespace: "platform", Names: []string{"platform.demo.hmac_key"},
		ServiceIdentity: "spiffe://local/biz-api", TraceID: "t1",
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if len(items) != 1 || items[0].Value != "super-secret-value" {
		t.Fatalf("resolve items = %+v", items)
	}

	secret, err = svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: secret.ID, Plaintext: "rotated-secret-value", Reason: "rotate drill", Actor: creator,
	})
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}
	if secret.ActiveVersion == nil || *secret.ActiveVersion != 2 {
		t.Fatalf("active version = %v", secret.ActiveVersion)
	}
	items, err = svc.Resolve(ctx, app.ResolveInput{
		Env: "dev", Namespace: "platform", Names: []string{"platform.demo.hmac_key"},
		ServiceIdentity: "spiffe://local/biz-api",
	})
	if err != nil || items[0].Value != "rotated-secret-value" {
		t.Fatalf("resolve after rotate: %v %+v", err, items)
	}

	if _, err := svc.RevokeSecret(ctx, secret.ID, "drill", creator); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	secret, err = svc.Get(ctx, secret.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if secret.Status != domain.SecretStatusRevoked {
		t.Fatalf("status after revoke = %s", secret.Status)
	}
}

func TestSecretRuleGenerate(t *testing.T) {
	rule := domain.SecretRule{MinLen: 16, Encoding: "hex", AutoGenerate: true}
	value, err := rule.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if len(value) < 16 {
		t.Fatalf("generated too short: %q", value)
	}
}

func TestActivateVersionRequiresBreakGlass(t *testing.T) {
	svc, _ := newSecretService(t)
	ctx := context.Background()
	creator := app.Actor{SubjectID: "u-create", Channel: "admin"}

	secret, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "super-secret-value", Actor: creator,
	})
	if err != nil {
		t.Fatalf("CreateSecret: %v", err)
	}
	secret, err = svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: secret.ID, Plaintext: "rotated-secret-value", Reason: "rotate drill", Actor: creator,
	})
	if err != nil {
		t.Fatalf("Rotate: %v", err)
	}

	if _, err := svc.ActivateVersion(ctx, app.ActivateVersionInput{
		SecretID: secret.ID, Version: 1, Actor: creator,
	}); err == nil {
		t.Fatal("activate without break_glass must fail")
	}
	if _, err := svc.ActivateVersion(ctx, app.ActivateVersionInput{
		SecretID: secret.ID, Version: 1, BreakGlass: true, Actor: creator,
	}); err == nil {
		t.Fatal("activate without break_glass_reason must fail")
	}
	secret, err = svc.ActivateVersion(ctx, app.ActivateVersionInput{
		SecretID: secret.ID, Version: 1,
		BreakGlass: true, BreakGlassReason: "incident rollback drill", Actor: creator,
	})
	if err != nil {
		t.Fatalf("ActivateVersion: %v", err)
	}
	if secret.ActiveVersion == nil || *secret.ActiveVersion != 1 {
		t.Fatalf("active version after activate = %v", secret.ActiveVersion)
	}
}

func TestRotateSourceAndGrantList(t *testing.T) {
	t.Parallel()
	registry := spec.NewRegistry()
	registry.MustRegister(
		domain.KeySpec{
			Namespace: "platform", Key: "platform.demo.hmac_key", ValueType: domain.ValueTypeString,
			Description: "演示密钥", Owner: "team-platform", Sensitive: true,
			SecretRule: &domain.SecretRule{MinLen: 32, MaxLen: 64, Encoding: "base64url", AutoGenerate: true},
		},
		domain.KeySpec{
			Namespace: "platform", Key: "storage.s3.secret_key", ValueType: domain.ValueTypeString,
			Description: "对象存储密钥", Owner: "team-platform", Sensitive: true,
			SecretRule: &domain.SecretRule{MinLen: 1, Encoding: "raw", AutoGenerate: false},
		},
		domain.KeySpec{
			Namespace: "notification", Key: "notification.fcm.credentials", ValueType: domain.ValueTypeString,
			Description: "FCM 凭据", Owner: "team-platform", Sensitive: true,
			SecretRule: &domain.SecretRule{
				MinLen: 32, Encoding: "raw", AutoGenerate: false, Algorithm: domain.SecretAlgorithmFCMSAJSON,
			},
		},
	)
	repos := memory.NewSecrets()
	kek, err := envelope.NewLocalKEK(bytes32(0x24), "local/test")
	if err != nil {
		t.Fatal(err)
	}
	svc, err := app.NewSecretService(repos.Secrets, repos.Grants, repos.Access, kek,
		&fakeEmitter{}, newIDs(), app.Options{Service: "test", Specs: registry, Now: func() time.Time {
			return time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
		}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	actor := app.Actor{SubjectID: "u-rotate", Channel: "admin"}
	hmacPlain, err := domain.SecretRule{MinLen: 32, MaxLen: 64, Encoding: "base64url", AutoGenerate: true}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	hmac, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: hmacPlain, Actor: actor,
	})
	if err != nil {
		t.Fatalf("create hmac: %v", err)
	}
	loaded, err := svc.Get(ctx, hmac.ID)
	if err != nil || loaded.LastRotatedAt != nil {
		t.Fatalf("initial rotation time = %v err=%v", loaded.LastRotatedAt, err)
	}
	if _, err := svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: hmac.ID, Source: "plaintext", Plaintext: hmacPlain, Reason: "hand input", Actor: actor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("auto key plaintext source = %v", err)
	}
	rotated, err := svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: hmac.ID, Source: "generate", Reason: "scheduled", Actor: actor,
	})
	if err != nil || rotated.LastRotatedAt == nil {
		t.Fatalf("generate rotate: %v rotated=%v", err, rotated.LastRotatedAt)
	}
	loaded, err = svc.Get(ctx, hmac.ID)
	if err != nil || loaded.LastRotatedAt == nil {
		t.Fatalf("stored rotation time: %v %v", err, loaded.LastRotatedAt)
	}

	manual, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "storage.s3.secret_key",
		Owner: "team-platform", Plaintext: "manual-secret", Actor: actor,
	})
	if err != nil {
		t.Fatalf("create manual: %v", err)
	}
	if _, err := svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: manual.ID, Source: "generate", Reason: "no", Actor: actor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("manual generate = %v", err)
	}
	if _, err := svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: manual.ID, Source: "plaintext", Plaintext: "next-secret", Reason: "paste", Actor: actor,
	}); err != nil {
		t.Fatalf("manual plaintext: %v", err)
	}

	account := `{"type":"service_account","project_id":"demo-project"}`
	fcm, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "notification", Name: "notification.fcm.credentials",
		Owner: "team-platform", Plaintext: account, Actor: actor,
	})
	if err != nil {
		t.Fatalf("create fcm: %v", err)
	}
	if _, err := svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: fcm.ID, Source: "file", Plaintext: `{"type":"user"}`, Reason: "bad file", Actor: actor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("bad service account = %v", err)
	}
	if _, err := svc.RotateSecret(ctx, app.RotateSecretInput{
		ID: fcm.ID, Source: "file", Plaintext: account, Reason: "upload", FileName: "cred.json", Actor: actor,
	}); err != nil {
		t.Fatalf("file rotate: %v", err)
	}

	kept, err := svc.CreateGrant(ctx, app.CreateGrantInput{
		SecretID: manual.ID, ServiceIdentity: "spiffe://local/keep", Reason: "keep", Actor: actor,
	})
	if err != nil {
		t.Fatalf("grant keep: %v", err)
	}
	revoked, err := svc.CreateGrant(ctx, app.CreateGrantInput{
		SecretID: manual.ID, ServiceIdentity: "spiffe://local/drop", Reason: "drop", Actor: actor,
	})
	if err != nil {
		t.Fatalf("grant drop: %v", err)
	}
	if _, err := svc.RevokeGrant(ctx, app.RevokeGrantInput{
		SecretID: manual.ID, GrantID: revoked.ID, Reason: "gone", Actor: actor,
	}); err != nil {
		t.Fatalf("revoke grant: %v", err)
	}
	grants, err := svc.ListGrants(ctx, manual.ID)
	if err != nil || len(grants) != 1 || grants[0].ID != kept.ID {
		t.Fatalf("active grants = %+v err=%v", grants, err)
	}
}

func TestCountActiveSecretsByEnv(t *testing.T) {
	svc, _ := newSecretService(t)
	ctx := context.Background()
	actor := app.Actor{SubjectID: "u-count", Channel: "admin", TraceID: "trace-count"}
	active, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "super-secret-value-active", Actor: actor,
	})
	if err != nil {
		t.Fatalf("create active: %v", err)
	}
	revoked, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.revoked",
		Owner: "team-platform", Plaintext: "super-secret-value-revoked", Actor: actor,
	})
	if err != nil {
		t.Fatalf("create revoked: %v", err)
	}
	if _, err := svc.RevokeSecret(ctx, revoked.ID, "retire", actor); err != nil {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "prod", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "super-secret-value-prod", Actor: actor,
	}); err != nil {
		t.Fatalf("create prod: %v", err)
	}
	total, err := svc.CountByEnv(ctx, "dev", domain.SecretStatusActive)
	if err != nil || total != 1 {
		t.Fatalf("active count = %d, %v (kept %d)", total, err, active.ID)
	}
}

func TestRevokeSecretRequiresReason(t *testing.T) {
	svc, _ := newSecretService(t)
	ctx := context.Background()
	actor := app.Actor{SubjectID: "u-revoke-reason", Channel: "admin", TraceID: "tr-revoke"}
	secret, err := svc.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "super-secret-value-reason", Actor: actor,
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := svc.RevokeSecret(ctx, secret.ID, "  ", actor); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("blank reason err = %v, want bad request", err)
	}
	if _, err := svc.RevokeSecret(ctx, secret.ID, "retire key", actor); err != nil {
		t.Fatalf("revoke with reason: %v", err)
	}
}
