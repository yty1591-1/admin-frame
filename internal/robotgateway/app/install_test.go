package app_test

import (
	"context"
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

func TestInstallIssueAndRedeem(t *testing.T) {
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

	svc, err := app.NewInstallService(devices, links, ids, "https://tunnel.example:8091")
	if err != nil {
		t.Fatal(err)
	}
	svcForTest := svc
	// override clock via Issue using real now; redeem uses service now — acceptable for unit.

	issued, err := svcForTest.IssueLink(context.Background(), "robot-1", 3600)
	if err != nil {
		t.Fatalf("IssueLink: %v", err)
	}
	if !strings.Contains(issued.InstallURL, "/install/v1/redeem?token=") {
		t.Fatalf("url=%s", issued.InstallURL)
	}
	u, err := url.Parse(issued.InstallURL)
	if err != nil {
		t.Fatal(err)
	}
	token := u.Query().Get("token")
	fp := strings.Repeat("ab", 32)

	result, err := svcForTest.Redeem(context.Background(), app.RedeemInput{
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
	if _, err := svcForTest.Redeem(context.Background(), app.RedeemInput{
		Token: token, RobotID: "robot-1", CertFingerprint: fp,
	}); err == nil {
		t.Fatal("second redeem should fail")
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
