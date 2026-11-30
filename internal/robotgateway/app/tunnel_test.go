package app

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
)

func TestTunnelAuthenticatorBindsCertificateAndRobotID(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	der, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}, &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	repo := memory.NewDeviceRepository()
	device, err := domain.NewDevice(1, "robot-1", "tenant-1", CertificateFingerprint(der), "profile-v1", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(context.Background(), device); err != nil {
		t.Fatal(err)
	}
	authenticator, err := NewTunnelAuthenticator(repo)
	if err != nil {
		t.Fatal(err)
	}
	session, err := authenticator.AuthenticateCertificate(context.Background(), cert, "robot-1")
	if err != nil || session.RobotID != "robot-1" {
		t.Fatalf("AuthenticateCertificate() = %+v, %v", session, err)
	}
	if _, err := authenticator.AuthenticateCertificate(context.Background(), cert, "robot-other"); !errors.Is(err, ErrTunnelIdentity) {
		t.Fatalf("mismatched robot error = %v", err)
	}
	if _, err := authenticator.AuthenticateCertificate(context.Background(), cert, " "); !errors.Is(err, ErrTunnelIdentity) {
		t.Fatalf("empty robot error = %v", err)
	}
	if _, err := authenticator.AuthenticateCertificate(context.Background(), nil, "robot-1"); !errors.Is(err, ErrTunnelIdentity) {
		t.Fatalf("nil certificate error = %v", err)
	}
	if len(session.Fingerprint) != 64 || !strings.EqualFold(session.Device.CertificateFingerprint, session.Fingerprint) {
		t.Fatal("certificate fingerprint binding mismatch")
	}
}
