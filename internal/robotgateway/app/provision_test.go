package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

func TestKeySetProvisionerOnlyProvidesCurrentPublicKeySet(t *testing.T) {
	devices := memory.NewDeviceRepository()
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", strings.Repeat("a", 64), "profile", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	keys := memory.NewKeySetRepository()
	jwks := `{"keys":[{"kid":"k1","kty":"EC","crv":"P-256","x":"x","y":"y"}]}`
	set, err := NewKeySet("robot-1", "set-v1", jwks)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.Put(set); err != nil {
		t.Fatal(err)
	}
	if err := keys.ActivateAfterProvision(context.Background(), "robot-1", "set-v1"); err != nil {
		t.Fatal(err)
	}
	sessions := NewTunnelSessionRegistry()
	sessions.Connected("robot-1")
	provisioner, err := NewKeySetProvisioner(devices, keys, sessions)
	if err != nil {
		t.Fatal(err)
	}
	session := TunnelSessionContext{RobotID: "robot-1", Fingerprint: device.CertificateFingerprint, TenantID: device.TenantID}
	version, frame, err := provisioner.FrameForAuthenticatedSession(context.Background(), session)
	if err != nil {
		t.Fatal(err)
	}
	if version != "set-v1" {
		t.Fatalf("version = %q", version)
	}
	var decoded struct {
		Op      string `json:"op"`
		Version string `json:"version"`
		JWKS    string `json:"jwks"`
	}
	if err := json.Unmarshal([]byte(frame), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Op != "auth.keys" || decoded.JWKS != jwks {
		t.Fatalf("frame = %+v", decoded)
	}
	// 设备回 auth.keys.ack 时必须回传版本，平台才能确认激活的是哪一版密钥集。
	if decoded.Version != version {
		t.Fatalf("frame version = %q, want %q", decoded.Version, version)
	}
	if _, err := sessions.Ready("robot-1"); !errors.Is(err, ErrKeysNotReady) {
		t.Fatalf("session ready before ack = %v", err)
	}
	if err := provisioner.MarkProvisioned(context.Background(), "robot-1", version); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Ready("robot-1"); err != nil {
		t.Fatalf("session not ready after ack: %v", err)
	}
	badSession := session
	badSession.TenantID = "other-tenant"
	if _, _, err := provisioner.FrameForAuthenticatedSession(context.Background(), badSession); !errors.Is(err, ErrProvisionDenied) {
		t.Fatalf("tenant mismatch = %v", err)
	}
}

func TestKeySetProvisionerAllowsEmptyTenant(t *testing.T) {
	devices := memory.NewDeviceRepository()
	device, err := domain.NewDevice(2, "robot-empty-tenant", "", strings.Repeat("b", 64), "profile", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	keys := memory.NewKeySetRepository()
	jwks := `{"keys":[{"kid":"k1","kty":"EC","crv":"P-256","x":"x","y":"y"}]}`
	set, err := NewKeySet("robot-empty-tenant", "set-v1", jwks)
	if err != nil {
		t.Fatal(err)
	}
	if err := keys.Put(set); err != nil {
		t.Fatal(err)
	}
	if err := keys.ActivateAfterProvision(context.Background(), "robot-empty-tenant", "set-v1"); err != nil {
		t.Fatal(err)
	}
	sessions := NewTunnelSessionRegistry()
	sessions.Connected("robot-empty-tenant")
	provisioner, err := NewKeySetProvisioner(devices, keys, sessions)
	if err != nil {
		t.Fatal(err)
	}
	session := TunnelSessionContext{
		RobotID: "robot-empty-tenant", Fingerprint: device.CertificateFingerprint, TenantID: "",
	}
	if _, _, err := provisioner.FrameForAuthenticatedSession(context.Background(), session); err != nil {
		t.Fatalf("empty tenant should provision: %v", err)
	}
}

func TestKeySetRejectsPrivateMaterial(t *testing.T) {
	if _, err := NewKeySet("robot-1", "v1", `{"keys":[{"kty":"EC","d":"private"}]}`); !errors.Is(err, domain.ErrInvalidJWKS) {
		t.Fatalf("private JWK error = %v", err)
	}
}
