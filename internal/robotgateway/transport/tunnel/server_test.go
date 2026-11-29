package tunnel

import (
	"crypto/tls"
	"crypto/x509"
	"testing"
)

func TestNewServerRequiresVerifiedMutualTLS(t *testing.T) {
	if _, err := NewServer(Options{}); err == nil {
		t.Fatal("expected TLS dependency rejection")
	}
	cfg := &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: x509.NewCertPool()}
	if _, err := NewServer(Options{TLSConfig: cfg}); err == nil {
		t.Fatal("expected dependencies rejection")
	}
}
