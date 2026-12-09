package robotgatewayruntime

import (
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/signing"
)

// resolveSigner 优先使用注入的 Signer（KMS/HSM），否则从 PEM 解析 ES256 私钥。
func resolveSigner(opts Options) (app.TokenSigner, error) {
	if opts.Signer != nil {
		return opts.Signer, nil
	}
	if strings.TrimSpace(opts.PrivateKeyPEM) == "" {
		return nil, errors.New("robotgateway runtime requires an explicit KMS/HSM-backed signer or resolved private key")
	}
	block, _ := pem.Decode([]byte(opts.PrivateKeyPEM))
	if block == nil {
		return nil, errors.New("robotgateway runtime: signing key is not PEM encoded")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		parsed, err = x509.ParseECPrivateKey(block.Bytes)
	}
	if err != nil {
		return nil, fmt.Errorf("robotgateway runtime: parse signing key: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("robotgateway runtime: configured signing key must be ES256 P-256")
	}
	kid := strings.TrimSpace(opts.KID)
	if kid == "" {
		kid = "v1"
	}
	return signing.NewES256Signer(key, kid)
}
