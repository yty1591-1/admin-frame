package signing

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/pkg/jwt"
	jwtv5 "github.com/golang-jwt/jwt/v5"
)

var ErrInvalidSigningKey = errors.New("robotgateway: invalid ES256 signing key")

type ES256Signer struct {
	key *ecdsa.PrivateKey
	kid string
}

func NewES256Signer(key *ecdsa.PrivateKey, kid string) (*ES256Signer, error) {
	kid = strings.TrimSpace(kid)
	if key == nil || key.Curve != elliptic.P256() || key.D == nil || key.X == nil || key.Y == nil || kid == "" {
		return nil, ErrInvalidSigningKey
	}
	return &ES256Signer{key: key, kid: kid}, nil
}
func (s *ES256Signer) Sign(claims jwt.Claims) (string, error) {
	if s == nil || s.key == nil || s.kid == "" || strings.TrimSpace(claims.Subject) == "" || strings.TrimSpace(claims.Issuer) == "" || len(claims.Audience) != 1 || strings.TrimSpace(claims.Audience[0]) == "" || strings.TrimSpace(claims.ID) == "" || claims.NotBefore.IsZero() || claims.ExpiresAt.IsZero() || !claims.ExpiresAt.After(claims.NotBefore) {
		return "", ErrInvalidSigningKey
	}
	payload := jwtv5.MapClaims{"iss": claims.Issuer, "aud": claims.Audience[0], "sub": claims.Subject, "nbf": claims.NotBefore.UTC().Unix(), "exp": claims.ExpiresAt.UTC().Unix(), "jti": claims.ID}
	for name, value := range claims.Extra {
		switch name {
		case "iss", "aud", "sub", "iat", "nbf", "exp", "jti":
			return "", ErrInvalidSigningKey
		default:
			payload[name] = value
		}
	}
	token := jwtv5.NewWithClaims(jwtv5.SigningMethodES256, payload)
	token.Header["kid"] = s.kid
	return token.SignedString(s.key)
}

type jwksDocument struct {
	Keys []map[string]string `json:"keys"`
}

func PublicJWKS(key *ecdsa.PublicKey, kid string) (string, error) {
	kid = strings.TrimSpace(kid)
	if key == nil || key.Curve != elliptic.P256() || key.X == nil || key.Y == nil || kid == "" {
		return "", ErrInvalidSigningKey
	}
	document := jwksDocument{Keys: []map[string]string{{"kty": "EC", "crv": "P-256", "use": "sig", "alg": "ES256", "kid": kid, "x": base64.RawURLEncoding.EncodeToString(key.X.FillBytes(make([]byte, 32))), "y": base64.RawURLEncoding.EncodeToString(key.Y.FillBytes(make([]byte, 32)))}}}
	encoded, err := json.Marshal(document)
	return string(encoded), err
}

func JWKThumbprint(key *ecdsa.PublicKey) (string, error) {
	if key == nil || key.Curve != elliptic.P256() || key.X == nil || key.Y == nil {
		return "", ErrInvalidSigningKey
	}
	canonical, err := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{"P-256", "EC", base64.RawURLEncoding.EncodeToString(key.X.FillBytes(make([]byte, 32))), base64.RawURLEncoding.EncodeToString(key.Y.FillBytes(make([]byte, 32)))})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

func PublicJWKFromPrivate(key *ecdsa.PrivateKey, kid string, now time.Time) (domain.KeySet, error) {
	jwks, err := PublicJWKS(&key.PublicKey, kid)
	if err != nil {
		return domain.KeySet{}, err
	}
	digest := sha256.Sum256([]byte(jwks))
	return domain.NewKeySet("platform", base64.RawURLEncoding.EncodeToString(digest[:]), jwks, now)
}
