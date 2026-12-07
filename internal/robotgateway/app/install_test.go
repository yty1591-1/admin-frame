package app_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

type seqIDs struct{ n int64 }

func (s *seqIDs) NextString() (string, error) {
	s.n++
	return strconv.FormatInt(s.n, 10), nil
}

func newInstallFixture(t *testing.T, opts app.InstallOptions) (*app.InstallService, *memory.DeviceRepository, string) {
	t.Helper()
	devices := memory.NewDeviceRepository()
	links := memory.NewInstallLinkRepository()
	ids := &seqIDs{}
	now := time.Unix(1_700_000_000, 0).UTC()
	device, err := domain.NewDevice(1, "robot-1", "t-1", "", "rk3588", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	if opts.PublicBaseURL == "" {
		opts.PublicBaseURL = "https://tunnel.example:8091"
	}
	svc, err := app.NewInstallService(devices, links, ids, opts)
	if err != nil {
		t.Fatal(err)
	}
	issued, err := svc.IssueLink(context.Background(), "robot-1", 3600)
	if err != nil {
		t.Fatalf("IssueLink: %v", err)
	}
	u, err := url.Parse(issued.InstallURL)
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get("token")
	if token == "" {
		t.Fatalf("url=%s", issued.InstallURL)
	}
	return svc, devices, token
}

func TestInstallIssuePointsToBootstrap(t *testing.T) {
	svc, _, token := newInstallFixture(t, app.InstallOptions{})
	issued, err := svc.IssueLink(context.Background(), "robot-1", 3600)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(issued.InstallURL, "/install/v1/bootstrap?token=") {
		t.Fatalf("url=%s", issued.InstallURL)
	}
	if issued.Stage0Available || issued.Stage0Command != "" {
		t.Fatalf("stage0 should be empty without config: %+v", issued)
	}
	view, err := svc.Bootstrap(context.Background(), token)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if view.RobotID != "robot-1" || len(view.ExpectedStages) == 0 {
		t.Fatalf("view=%+v", view)
	}
}

func TestInstallIssueStage0Command(t *testing.T) {
	devices := memory.NewDeviceRepository()
	links := memory.NewInstallLinkRepository()
	now := time.Unix(1_700_000_000, 0).UTC()
	device, err := domain.NewDevice(1, "robot-1", "t-1", "", "rk3588", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	svc, err := app.NewInstallService(devices, links, &seqIDs{}, app.InstallOptions{
		PublicBaseURL: "https://tunnel.example:8091",
		Artifact:      app.InstallArtifactConfig{Version: "0.1.0"},
		Stage0: app.Stage0CommandConfig{
			ScriptURL:      "https://cdn.example/robot/install.sh",
			ArtifactBase:   "https://cdn.example/dist/0.1.0",
			TunnelEndpoint: "tunnel.example:9443",
			GatewayVersion: "0.1.0",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := svc.IssueLink(context.Background(), "robot-1", 3600)
	if err != nil {
		t.Fatal(err)
	}
	if !issued.Stage0Available {
		t.Fatal("expected stage0_available")
	}
	if !strings.Contains(issued.Stage0Command, "curl -fsSL") {
		t.Fatalf("cmd=%s", issued.Stage0Command)
	}
	if !strings.Contains(issued.Stage0Command, issued.InstallURL) {
		t.Fatalf("command missing bootstrap url: %s", issued.Stage0Command)
	}
	if !strings.Contains(issued.Stage0Command, "--artifact-base 'https://cdn.example/dist/0.1.0'") {
		t.Fatalf("cmd=%s", issued.Stage0Command)
	}
	if !strings.Contains(issued.Stage0Command, "--factory-ca-base 'https://cdn.example/dist/factory-ca'") {
		t.Fatalf("expected derived factory-ca-base: %s", issued.Stage0Command)
	}
	if strings.Contains(issued.Stage0Command, "--device-ca-cert") {
		t.Fatalf("stage0 must use factory-ca-base, not local ca paths: %s", issued.Stage0Command)
	}
	if !strings.Contains(issued.Stage0Command, "--gateway-version '0.1.0'") {
		t.Fatalf("cmd=%s", issued.Stage0Command)
	}
	if strings.Contains(issued.Stage0Command, "--skip-fetch") || strings.Contains(issued.Stage0Command, "--insecure-skip-sig") {
		t.Fatalf("insecure flags must not be default: %s", issued.Stage0Command)
	}
}

func TestInstallIssueStage0DerivesTunnelEndpoint(t *testing.T) {
	devices := memory.NewDeviceRepository()
	links := memory.NewInstallLinkRepository()
	now := time.Unix(1_700_000_000, 0).UTC()
	device, err := domain.NewDevice(1, "robot-1", "t-1", "", "rk3588", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	svc, err := app.NewInstallService(devices, links, &seqIDs{}, app.InstallOptions{
		PublicBaseURL: "http://192.168.1.10:8091",
		Artifact:      app.InstallArtifactConfig{Version: "0.2.0"},
		Stage0: app.Stage0CommandConfig{
			ScriptURL:    "https://cdn.example/robot/install.sh",
			ArtifactBase: "https://cdn.example/dist/0.2.0",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	issued, err := svc.IssueLink(context.Background(), "robot-1", 3600)
	if err != nil {
		t.Fatal(err)
	}
	if !issued.Stage0Available {
		t.Fatal("expected stage0")
	}
	if !strings.Contains(issued.Stage0Command, "--tunnel-endpoint '192.168.1.10:9443'") {
		t.Fatalf("cmd=%s", issued.Stage0Command)
	}
}

func TestInstallIssueAndRedeem(t *testing.T) {
	svc, devices, token := newInstallFixture(t, app.InstallOptions{})
	fp := strings.Repeat("ab", 32)

	result, err := svc.Redeem(context.Background(), app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp,
	})
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if !result.Bound || result.RobotID != "robot-1" {
		t.Fatalf("result=%+v", result)
	}
	got, err := devices.Get(context.Background(), "robot-1")
	if err != nil || got.CertificateFingerprint != fp {
		t.Fatalf("bound device=%+v err=%v", got, err)
	}
	if _, err := svc.Redeem(context.Background(), app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp,
	}); err == nil {
		t.Fatal("second redeem should fail")
	}
}

func TestInstallManifestExternalAndMirror(t *testing.T) {
	sha := strings.Repeat("cd", 32)
	artifact := app.InstallArtifactConfig{
		Version:     "1.2.3",
		ArtifactURL: "https://releases.example.com/robot/ros_gateway-1.2.3-linux-arm64.tar.gz",
		SHA256:      sha,
		Sig:         "sig-ed25519-demo",
		MinVersion:  "1.2.0",
		Arch:        "arm64",
		OS:          "linux",
	}
	svc, _, token := newInstallFixture(t, app.InstallOptions{Artifact: artifact})

	view, err := svc.Manifest(context.Background(), token, "arm64", "linux")
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	if view.Mirrored || view.ArtifactURL != artifact.ArtifactURL {
		t.Fatalf("external view=%+v", view)
	}
	if view.SHA256 != sha || view.Sig == "" || view.MinVersion != "1.2.0" {
		t.Fatalf("fields=%+v", view)
	}

	mirroredSvc, _, mirroredToken := newInstallFixture(t, app.InstallOptions{
		Artifact:   artifact,
		MirrorBase: "https://filestore.example/mirror/robot",
	})
	mirrored, err := mirroredSvc.Manifest(context.Background(), mirroredToken, "arm64", "linux")
	if err != nil {
		t.Fatalf("mirrored Manifest: %v", err)
	}
	if !mirrored.Mirrored {
		t.Fatalf("expected mirrored: %+v", mirrored)
	}
	if mirrored.ArtifactURL != "https://filestore.example/mirror/robot/ros_gateway-1.2.3-linux-arm64.tar.gz" {
		t.Fatalf("url=%s", mirrored.ArtifactURL)
	}
}

func TestInstallManifestRejectsArchMismatch(t *testing.T) {
	svc, _, token := newInstallFixture(t, app.InstallOptions{
		Artifact: app.InstallArtifactConfig{
			Version:     "1.0.0",
			ArtifactURL: "https://releases.example.com/a.tar.gz",
			SHA256:      strings.Repeat("11", 32),
			Sig:         "sig",
			Arch:        "arm64",
			OS:          "linux",
		},
	})
	if _, err := svc.Manifest(context.Background(), token, "amd64", "linux"); err == nil {
		t.Fatal("expected arch mismatch")
	}
}

func TestInstallProgressAndStatus(t *testing.T) {
	progress := memory.NewInstallProgressRepository()
	svc, _, token := newInstallFixture(t, app.InstallOptions{Progress: progress})
	if err := svc.ReportProgress(context.Background(), app.ProgressInput{
		Token: token, RobotID: "robot-1", Stage: "preflight", Status: "succeeded", Detail: "ok",
	}); err != nil {
		t.Fatalf("ReportProgress: %v", err)
	}
	if err := svc.ReportProgress(context.Background(), app.ProgressInput{
		Token: token, RobotID: "robot-1", Stage: "fetch", Status: "started",
	}); err != nil {
		t.Fatalf("ReportProgress fetch: %v", err)
	}
	status, err := svc.InstallStatus(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("InstallStatus: %v", err)
	}
	if !status.HasLink || status.LinkRedeemed || !status.HasProgress {
		t.Fatalf("status=%+v", status)
	}
	if status.Stage != "fetch" || status.Status != "started" {
		t.Fatalf("progress fields=%+v", status)
	}
	if status.CertificateBound {
		t.Fatal("expected unbound")
	}
}

func TestInstallRedeemVersionGate(t *testing.T) {
	svc, _, token := newInstallFixture(t, app.InstallOptions{
		Artifact: app.InstallArtifactConfig{
			Version:     "1.2.3",
			ArtifactURL: "https://releases.example.com/a.tar.gz",
			SHA256:      strings.Repeat("22", 32),
			Sig:         "sig",
			MinVersion:  "1.2.0",
			ForceUpdate: true,
		},
	})
	fp := strings.Repeat("ef", 32)
	if _, err := svc.Redeem(context.Background(), app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp, GatewayVersion: "1.1.9",
	}); err == nil {
		t.Fatal("expected version too low")
	}
	if _, err := svc.Redeem(context.Background(), app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp, GatewayVersion: "1.2.1",
	}); err == nil {
		t.Fatal("force_update should require catalog version")
	}
	if _, err := svc.Redeem(context.Background(), app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp, GatewayVersion: "1.2.3",
	}); err != nil {
		t.Fatalf("redeem at catalog version: %v", err)
	}
}

func TestInstallRejectsUnboundLoginPath(t *testing.T) {
	devices := memory.NewDeviceRepository()
	now := time.Unix(1, 0).UTC()
	device, err := domain.NewDevice(1, "robot-1", "t-1", "", "rk3588", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := devices.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	auth, err := app.NewTunnelAuthenticator(devices)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.AuthenticateCertificate(context.Background(), nil, "robot-1"); err == nil {
		t.Fatal("expected reject")
	}
}

// TestInstallBootstrapDrillPath 覆盖 IB-07 离线联调主路径：
// 签发 → bootstrap → manifest → 阶段上报 → 版本门禁 → redeem 绑证 → install-status → tunnel 鉴权。
func TestInstallBootstrapDrillPath(t *testing.T) {
	progress := memory.NewInstallProgressRepository()
	artifact := app.InstallArtifactConfig{
		Version:     "1.2.3",
		ArtifactURL: "https://releases.example.com/robot/ros_gateway-1.2.3-linux-arm64.tar.gz",
		SHA256:      strings.Repeat("ab", 32),
		Sig:         "sig-ed25519-demo",
		MinVersion:  "1.2.0",
		ForceUpdate: true,
		Arch:        "arm64",
		OS:          "linux",
	}
	svc, devices, token := newInstallFixture(t, app.InstallOptions{
		Artifact:   artifact,
		Progress:   progress,
		MirrorBase: "https://filestore.example/mirror/robot",
	})
	ctx := context.Background()

	boot, err := svc.Bootstrap(ctx, token)
	if err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if boot.RobotID != "robot-1" || boot.MinVersion != "1.2.0" {
		t.Fatalf("bootstrap=%+v", boot)
	}
	for _, stage := range []string{"preflight", "probe", "fetch", "write", "reach", "redeem"} {
		found := false
		for _, s := range boot.ExpectedStages {
			if s == stage {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing stage %s in %+v", stage, boot.ExpectedStages)
		}
	}

	manifest, err := svc.Manifest(ctx, token, "arm64", "linux")
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	if !manifest.Mirrored || manifest.Version != "1.2.3" || manifest.Sig == "" {
		t.Fatalf("manifest=%+v", manifest)
	}
	if !strings.HasPrefix(manifest.ArtifactURL, "https://filestore.example/mirror/robot/") {
		t.Fatalf("expected mirrored url, got %s", manifest.ArtifactURL)
	}

	for _, step := range []struct {
		stage, status string
	}{
		{"preflight", "succeeded"},
		{"probe", "succeeded"},
		{"fetch", "succeeded"},
		{"write", "succeeded"},
		{"reach", "succeeded"},
	} {
		if err := svc.ReportProgress(ctx, app.ProgressInput{
			Token: token, RobotID: "robot-1", Stage: step.stage, Status: step.status,
		}); err != nil {
			t.Fatalf("ReportProgress %s: %v", step.stage, err)
		}
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_100, 0).UTC()
	der, err := x509.CreateCertificate(rand.Reader,
		&x509.Certificate{SerialNumber: big.NewInt(42), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature},
		&x509.Certificate{SerialNumber: big.NewInt(42), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature},
		&key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	fp := app.CertificateFingerprint(der)

	if _, err := svc.Redeem(ctx, app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp, GatewayVersion: "1.1.0",
	}); err == nil {
		t.Fatal("expected version gate reject")
	}

	if err := svc.ReportProgress(ctx, app.ProgressInput{
		Token: token, RobotID: "robot-1", Stage: "redeem", Status: "started",
	}); err != nil {
		t.Fatalf("ReportProgress redeem: %v", err)
	}
	redeemed, err := svc.Redeem(ctx, app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp, GatewayVersion: "1.2.3",
	})
	if err != nil {
		t.Fatalf("Redeem: %v", err)
	}
	if !redeemed.Bound {
		t.Fatalf("redeemed=%+v", redeemed)
	}
	if err := svc.ReportProgress(ctx, app.ProgressInput{
		Token: token, RobotID: "robot-1", Stage: "redeem", Status: "succeeded",
	}); err != nil {
		t.Fatalf("progress after redeem should still succeed: %v", err)
	}

	status, err := svc.InstallStatus(ctx, "robot-1")
	if err != nil {
		t.Fatalf("InstallStatus: %v", err)
	}
	if !status.CertificateBound || !status.HasLink || !status.LinkRedeemed {
		t.Fatalf("status after redeem=%+v", status)
	}
	if strings.Contains(strings.ToLower(status.Detail), "token=") {
		t.Fatalf("status must not leak token: %+v", status)
	}

	auth, err := app.NewTunnelAuthenticator(devices)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := auth.AuthenticateCertificate(ctx, nil, "robot-1"); err == nil {
		t.Fatal("nil cert must still be rejected")
	}
	session, err := auth.AuthenticateCertificate(ctx, cert, "robot-1")
	if err != nil {
		t.Fatalf("AuthenticateCertificate after bind: %v", err)
	}
	if session.RobotID != "robot-1" || !strings.EqualFold(session.Fingerprint, fp) {
		t.Fatalf("session=%+v", session)
	}
}
