package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
	"github.com/admin-frame/admin-frame/pkg/jwt"
)

type testIDs struct{ value string }

func (i testIDs) NextString() (string, error) { return i.value, nil }

type testSigner struct{ claims jwt.Claims }

func (s *testSigner) Sign(claims jwt.Claims) (string, error) {
	s.claims = claims
	return "signed-test-token", nil
}

type testPermissions struct {
	scopes []string
	err    error
}

func (p testPermissions) AuthorizedScopes(context.Context, string, string, string) ([]string, error) {
	return p.scopes, p.err
}

func TestTokenServiceIssuesScopedRobotAudienceToken(t *testing.T) {
	ctx := context.Background()
	devices := memory.NewDeviceRepository()
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "profile-v1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(ctx, device); err != nil {
		t.Fatal(err)
	}
	signer := &testSigner{}
	issuedRepo := memory.NewIssuedTokenRepository()
	jtiStore := memory.NewJTIStore()
	service, err := NewTokenService(devices, testPermissions{scopes: []string{"state.subscribe"}}, signer, testIDs{value: "jti-1"}, "platform-test", 10*time.Minute, issuedRepo, jtiStore)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Unix(1000, 0).UTC() }
	issued, err := service.Issue(ctx, TokenIssueRequest{
		Subject: "operator-1", TenantID: "tenant-1", RobotID: "robot-1",
		Scopes: []string{"state.subscribe", "body.stand"}, ProofJKT: strings.Repeat("A", 43), TTL: 2 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	if issued.Value != "signed-test-token" || issued.JTI != "jti-1" || len(issued.Scopes) != 1 || issued.Scopes[0] != domain.ScopeStateSubscribe {
		t.Fatalf("unexpected issued token metadata: %+v", issued)
	}
	claims := signer.claims
	if claims.Issuer != "platform-test" || claims.Subject != "operator-1" || len(claims.Audience) != 1 || claims.Audience[0] != "robot-1" || claims.ID != "jti-1" {
		t.Fatalf("unexpected standard claims: %+v", claims)
	}
	if !claims.NotBefore.Equal(time.Unix(1000, 0)) || !claims.ExpiresAt.Equal(time.Unix(1120, 0)) {
		t.Fatalf("unexpected token lifetime: nbf=%v exp=%v", claims.NotBefore, claims.ExpiresAt)
	}
	if got := claims.GetStringSlice("scope"); len(got) != 1 || got[0] != "state.subscribe" {
		t.Fatalf("scope claim = %v", got)
	}
	cnf, ok := claims.Extra["cnf"].(map[string]any)
	if !ok || cnf["jkt"] != strings.Repeat("A", 43) {
		t.Fatalf("cnf claim = %#v", claims.Extra["cnf"])
	}
	record, err := issuedRepo.Get(ctx, "jti-1")
	if err != nil || record.RobotID != "robot-1" || record.TenantID != "tenant-1" {
		t.Fatalf("issued registry = %+v err=%v", record, err)
	}
}

func TestTokenServiceRejectsTenantAndScopeEscalation(t *testing.T) {
	ctx := context.Background()
	devices := memory.NewDeviceRepository()
	device, _ := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "profile-v1", time.Now())
	if err := devices.Create(ctx, device); err != nil {
		t.Fatal(err)
	}
	signer := &testSigner{}
	service, err := NewTokenService(devices, testPermissions{scopes: []string{"state.subscribe"}}, signer, testIDs{"jti-1"}, "platform-test", time.Minute, memory.NewIssuedTokenRepository(), memory.NewJTIStore())
	if err != nil {
		t.Fatal(err)
	}
	request := TokenIssueRequest{Subject: "op", TenantID: "other-tenant", RobotID: "robot-1", Scopes: []string{"state.subscribe"}, ProofJKT: strings.Repeat("A", 43), TTL: time.Second}
	if _, err := service.Issue(ctx, request); !errors.Is(err, ErrDeviceUnavailable) {
		t.Fatalf("tenant mismatch error = %v", err)
	}
	request.TenantID = "tenant-1"
	request.Scopes = []string{"body.stand"}
	if _, err := service.Issue(ctx, request); !errors.Is(err, domain.ErrEmptyScope) {
		t.Fatalf("scope escalation error = %v", err)
	}
	if signer.claims.Subject != "" {
		t.Fatal("signer called after authorization rejection")
	}
}

func TestTokenServiceRejectsInvalidRequestAndTTL(t *testing.T) {
	devices := memory.NewDeviceRepository()
	service, err := NewTokenService(devices, testPermissions{scopes: []string{"state.subscribe"}}, &testSigner{}, testIDs{"jti-1"}, "issuer", time.Minute, memory.NewIssuedTokenRepository(), memory.NewJTIStore())
	if err != nil {
		t.Fatal(err)
	}
	request := TokenIssueRequest{Subject: "op", TenantID: "tenant", RobotID: "robot", Scopes: []string{"state.subscribe"}, ProofJKT: "bad", TTL: time.Second}
	if _, err := service.Issue(context.Background(), request); !errors.Is(err, ErrInvalidTokenRequest) {
		t.Fatalf("invalid request error = %v", err)
	}
	request.ProofJKT = strings.Repeat("A", 43)
	request.TTL = time.Minute + time.Second
	if _, err := service.Issue(context.Background(), request); !errors.Is(err, ErrTokenTTLTooLong) {
		t.Fatalf("ttl error = %v", err)
	}
}

func TestTokenServiceRevokesAndListsCapabilities(t *testing.T) {
	ctx := context.Background()
	devices := memory.NewDeviceRepository()
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "profile-v1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(ctx, device); err != nil {
		t.Fatal(err)
	}
	issuedRepo := memory.NewIssuedTokenRepository()
	jtiStore := memory.NewJTIStore()
	service, err := NewTokenService(devices, testPermissions{scopes: []string{"state.read", "motion.command"}}, &testSigner{}, testIDs{value: "jti-rev"}, "platform-test", time.Hour, issuedRepo, jtiStore)
	if err != nil {
		t.Fatal(err)
	}
	service.now = func() time.Time { return time.Unix(2000, 0).UTC() }
	issued, err := service.Issue(ctx, TokenIssueRequest{
		Subject: "op-1", TenantID: "tenant-1", RobotID: "robot-1",
		Scopes: []string{"state.read"}, ProofJKT: strings.Repeat("A", 43), TTL: 10 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	caps, err := service.Capabilities(ctx, "op-1", "tenant-1", "robot-1")
	if err != nil {
		t.Fatal(err)
	}
	if caps.RobotID != "robot-1" || len(caps.Scopes) != 2 {
		t.Fatalf("capabilities=%+v", caps)
	}
	if _, err := service.Capabilities(ctx, "op-1", "other", "robot-1"); !errors.Is(err, domain.ErrDeviceNotFound) {
		t.Fatalf("cross-tenant capabilities err=%v", err)
	}
	revoked, err := service.Revoke(ctx, TokenRevokeRequest{JTI: issued.JTI, TenantID: "tenant-1", Subject: "op-1"})
	if err != nil || revoked.Status != "revoked" {
		t.Fatalf("revoke=%+v err=%v", revoked, err)
	}
	again, err := service.Revoke(ctx, TokenRevokeRequest{JTI: issued.JTI, TenantID: "tenant-1", Subject: "op-1"})
	if err != nil || again.Status != "revoked" {
		t.Fatalf("idempotent revoke=%+v err=%v", again, err)
	}
	if consumed, err := jtiStore.Consume(ctx, "robot-1", issued.JTI, time.Unix(2600, 0).UTC()); err != nil || consumed {
		t.Fatalf("anti-replay after revoke: consumed=%v err=%v", consumed, err)
	}
	if _, err := service.Revoke(ctx, TokenRevokeRequest{JTI: issued.JTI, TenantID: "other", Subject: "op-1"}); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("cross-tenant revoke err=%v", err)
	}
	if _, err := service.Revoke(ctx, TokenRevokeRequest{JTI: "missing", TenantID: "tenant-1", Subject: "op-1"}); !errors.Is(err, ErrTokenNotFound) {
		t.Fatalf("missing revoke err=%v", err)
	}
}

func TestCertificateFingerprintAndNonce(t *testing.T) {
	if got := CertificateFingerprint([]byte("certificate")); len(got) != 64 {
		t.Fatalf("fingerprint length = %d", len(got))
	}
	first, err := NewProofNonce()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewProofNonce()
	if err != nil {
		t.Fatal(err)
	}
	if first == second || len(first) != 43 {
		t.Fatalf("unexpected nonces: %q / %q", first, second)
	}
}
