package signing

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/admin-frame/admin-frame/pkg/jwt"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

var ErrInvalidEdDSAKey = errors.New("robotgateway: invalid EdDSA signing key")

type EdDSASigner struct {
	key ed25519.PrivateKey
	kid string
}

func NewEdDSASigner(key ed25519.PrivateKey, kid string) (*EdDSASigner, error) {
	kid = strings.TrimSpace(kid)
	if len(key) != ed25519.PrivateKeySize || kid == "" {
		return nil, ErrInvalidEdDSAKey
	}
	return &EdDSASigner{key: append(ed25519.PrivateKey(nil), key...), kid: kid}, nil
}
func (s *EdDSASigner) Sign(claims jwt.Claims) (string, error) {
	if s == nil || len(s.key) != ed25519.PrivateKeySize || s.kid == "" || claims.Subject == "" || claims.Issuer == "" || len(claims.Audience) != 1 || claims.Audience[0] == "" || claims.ID == "" || claims.NotBefore.IsZero() || !claims.ExpiresAt.After(claims.NotBefore) {
		return "", ErrInvalidEdDSAKey
	}
	payload := jwtv5.MapClaims{"iss": claims.Issuer, "aud": claims.Audience[0], "sub": claims.Subject, "nbf": claims.NotBefore.UTC().Unix(), "exp": claims.ExpiresAt.UTC().Unix(), "jti": claims.ID}
	for name, value := range claims.Extra {
		switch name {
		case "iss", "aud", "sub", "iat", "nbf", "exp", "jti":
			return "", ErrInvalidEdDSAKey
		default:
			payload[name] = value
		}
	}
	token := jwtv5.NewWithClaims(jwtv5.SigningMethodEdDSA, payload)
	token.Header["kid"] = s.kid
	return token.SignedString(s.key)
}
func PublicEdDSAJWKS(key ed25519.PublicKey, kid string) (string, error) {
	kid = strings.TrimSpace(kid)
	if len(key) != ed25519.PublicKeySize || kid == "" {
		return "", ErrInvalidEdDSAKey
	}
	doc := struct {
		Keys []map[string]string `json:"keys"`
	}{Keys: []map[string]string{{"kty": "OKP", "crv": "Ed25519", "use": "sig", "alg": "EdDSA", "kid": kid, "x": base64.RawURLEncoding.EncodeToString(key)}}}
	encoded, err := json.Marshal(doc)
	return string(encoded), err
}
func EdDSAKeyID(key ed25519.PublicKey) string {
	sum := sha256.Sum256(key)
	return base64.RawURLEncoding.EncodeToString(sum[:12])
}
