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

	jwtv5 "github.com/golang-jwt/jwt/v5"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/pkg/jwt"
)

// ErrInvalidSigningKey 表示 ES256 私钥、kid 或待签 claims 不合法。
var ErrInvalidSigningKey = errors.New("robotgateway: invalid ES256 signing key")

// ES256Signer 使用 P-256 ECDSA 私钥签发机器人访问 JWT。
type ES256Signer struct {
	key *ecdsa.PrivateKey
	kid string
}

// NewES256Signer 校验 P-256 私钥与 kid 并构造 ES256 签名器。
func NewES256Signer(key *ecdsa.PrivateKey, kid string) (*ES256Signer, error) {
	kid = strings.TrimSpace(kid)
	if key == nil || key.Curve != elliptic.P256() || kid == "" {
		return nil, ErrInvalidSigningKey
	}
	if _, err := key.Bytes(); err != nil {
		return nil, ErrInvalidSigningKey
	}
	if _, _, err := p256Coords(&key.PublicKey); err != nil {
		return nil, ErrInvalidSigningKey
	}
	return &ES256Signer{key: key, kid: kid}, nil
}

// Sign 将 claims 编码为带 kid 的 ES256 JWT 字符串。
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

// PublicJWKS 将 ES256 公钥序列化为单键 JWKS JSON。
func PublicJWKS(key *ecdsa.PublicKey, kid string) (string, error) {
	kid = strings.TrimSpace(kid)
	x, y, err := p256Coords(key)
	if err != nil || kid == "" {
		return "", ErrInvalidSigningKey
	}
	document := jwksDocument{Keys: []map[string]string{{
		"kty": "EC", "crv": "P-256", "use": "sig", "alg": "ES256", "kid": kid,
		"x": base64.RawURLEncoding.EncodeToString(x),
		"y": base64.RawURLEncoding.EncodeToString(y),
	}}}
	encoded, err := json.Marshal(document)
	return string(encoded), err
}

// JWKThumbprint 计算公钥 JWK 的 SHA-256 thumbprint（base64url）。
func JWKThumbprint(key *ecdsa.PublicKey) (string, error) {
	x, y, err := p256Coords(key)
	if err != nil {
		return "", ErrInvalidSigningKey
	}
	canonical, err := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{"P-256", "EC", base64.RawURLEncoding.EncodeToString(x), base64.RawURLEncoding.EncodeToString(y)})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(canonical)
	return base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

// PublicJWKFromPrivate 从平台私钥生成 platform 侧 KeySet（版本为 JWKS 摘要）。
func PublicJWKFromPrivate(key *ecdsa.PrivateKey, kid string, now time.Time) (domain.KeySet, error) {
	jwks, err := PublicJWKS(&key.PublicKey, kid)
	if err != nil {
		return domain.KeySet{}, err
	}
	digest := sha256.Sum256([]byte(jwks))
	return domain.NewKeySet("platform", base64.RawURLEncoding.EncodeToString(digest[:]), jwks, now)
}

// p256Coords 用 PublicKey.Bytes 取未压缩坐标，避免直接读已弃用的 X/Y 字段。
func p256Coords(key *ecdsa.PublicKey) (x, y []byte, err error) {
	if key == nil || key.Curve != elliptic.P256() {
		return nil, nil, ErrInvalidSigningKey
	}
	raw, err := key.Bytes()
	if err != nil {
		return nil, nil, err
	}
	// 未压缩点：0x04 || X(32) || Y(32)
	if len(raw) != 65 || raw[0] != 0x04 {
		return nil, nil, ErrInvalidSigningKey
	}
	return raw[1:33], raw[33:65], nil
}
