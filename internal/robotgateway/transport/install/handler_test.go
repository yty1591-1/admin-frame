package install

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
)

type stubService struct {
	bootstrap app.BootstrapView
	manifest  app.ManifestView
	redeemIn  app.RedeemInput
	err       error
}

func (s *stubService) Bootstrap(_ context.Context, _ string) (app.BootstrapView, error) {
	if s.err != nil {
		return app.BootstrapView{}, s.err
	}
	return s.bootstrap, nil
}

func (s *stubService) Manifest(_ context.Context, _, _, _ string) (app.ManifestView, error) {
	if s.err != nil {
		return app.ManifestView{}, s.err
	}
	return s.manifest, nil
}

func (s *stubService) ReportProgress(_ context.Context, _ app.ProgressInput) error {
	return s.err
}

func (s *stubService) Redeem(_ context.Context, in app.RedeemInput) (app.RedeemResult, error) {
	s.redeemIn = in
	if s.err != nil {
		return app.RedeemResult{}, s.err
	}
	return app.RedeemResult{RobotID: in.RobotID, Bound: true, RedeemedAt: time.Unix(10, 0).UTC()}, nil
}

func TestBootstrapAcceptsQueryToken(t *testing.T) {
	svc := &stubService{bootstrap: app.BootstrapView{
		RobotID: "robot-1", ExpectedStages: []string{"preflight", "redeem"},
		ExpiresAt: time.Unix(20, 0).UTC(), TTLSecondsRemaining: 10, MinVersion: "1.0.0",
	}}
	handler, err := NewHandler(svc)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, handler)

	req := httptest.NewRequest(http.MethodGet, "/install/v1/bootstrap?token=tok-1", http.NoBody)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		RobotID string   `json:"robot_id"`
		Stages  []string `json:"expected_stages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.RobotID != "robot-1" {
		t.Fatalf("body=%s err=%v", rec.Body.String(), err)
	}
	if strings.Contains(rec.Body.String(), `"code"`) {
		t.Fatalf("success must be flat schema, not envelope: %s", rec.Body.String())
	}
}

func TestManifestOK(t *testing.T) {
	svc := &stubService{manifest: app.ManifestView{
		Version: "1.2.3", ArtifactURL: "https://cdn.example/a.tgz", SHA256: strings.Repeat("ab", 32),
		Sig: "sig", MinVersion: "1.2.0", Arch: "arm64", OS: "linux", Mirrored: true,
	}}
	handler, _ := NewHandler(svc)
	mux := http.NewServeMux()
	Register(mux, handler)
	req := httptest.NewRequest(http.MethodGet, "/install/v1/manifest?token=tok&arch=arm64&os=linux", http.NoBody)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRedeemAcceptsBearerToken(t *testing.T) {
	svc := &stubService{}
	handler, err := NewHandler(svc)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, handler)

	req := httptest.NewRequest(http.MethodPost, "/install/v1/redeem",
		strings.NewReader(`{"robot_id":"robot-1","cert_fingerprint":"`+strings.Repeat("ab", 32)+`","gateway_version":"1.2.3"}`))
	req.Header.Set("Authorization", "Bearer install-token-1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if svc.redeemIn.Token != "install-token-1" || svc.redeemIn.GatewayVersion != "1.2.3" {
		t.Fatalf("input=%+v", svc.redeemIn)
	}
}

func TestRedeemRequiresToken(t *testing.T) {
	handler, _ := NewHandler(&stubService{})
	mux := http.NewServeMux()
	Register(mux, handler)
	req := httptest.NewRequest(http.MethodPost, "/install/v1/redeem",
		strings.NewReader(`{"robot_id":"robot-1","cert_fingerprint":"`+strings.Repeat("ab", 32)+`"}`))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status=%d", rec.Code)
	}
}
