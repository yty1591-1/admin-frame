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

type stubRedeemer struct {
	in  app.RedeemInput
	err error
}

func (s *stubRedeemer) Redeem(_ context.Context, in app.RedeemInput) (app.RedeemResult, error) {
	s.in = in
	if s.err != nil {
		return app.RedeemResult{}, s.err
	}
	return app.RedeemResult{RobotID: in.RobotID, Bound: true, RedeemedAt: time.Unix(10, 0).UTC()}, nil
}

func TestRedeemAcceptsBearerToken(t *testing.T) {
	redeemer := &stubRedeemer{}
	handler, err := NewHandler(redeemer)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, handler)

	req := httptest.NewRequest(http.MethodPost, "/install/v1/redeem",
		strings.NewReader(`{"robot_id":"robot-1","cert_fingerprint":"`+strings.Repeat("ab", 32)+`"}`))
	req.Header.Set("Authorization", "Bearer install-token-1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if redeemer.in.Token != "install-token-1" || redeemer.in.RobotID != "robot-1" {
		t.Fatalf("input=%+v", redeemer.in)
	}
	var env struct {
		Data struct {
			Bound bool `json:"bound"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil || !env.Data.Bound {
		t.Fatalf("body=%s err=%v", rec.Body.String(), err)
	}
}

func TestRedeemRequiresToken(t *testing.T) {
	handler, _ := NewHandler(&stubRedeemer{})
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
