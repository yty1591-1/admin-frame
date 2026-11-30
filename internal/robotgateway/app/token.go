package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/pkg/jwt"
)

var (
	ErrInvalidTokenRequest = errors.New("robotgateway: invalid token request")
	ErrTokenTTLTooLong     = errors.New("robotgateway: token ttl exceeds policy")
	ErrDeviceUnavailable   = errors.New("robotgateway: device unavailable")
)

type IDGenerator interface {
	NextString() (string, error)
}

// nextInt64ID 把 IDGenerator 的十进制字符串 ID 解析为 int64。
//
// 仓储主键是 BIGINT，而进程级生成器只暴露字符串形态（pkg/id.Generator）；
// 解析失败按装配错误处理，不做兜底 ID——主键不可猜测性依赖生成器本身。
func nextInt64ID(ids IDGenerator) (int64, error) {
	raw, err := ids.NextString()
	if err != nil {
		return 0, err
	}
	value, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || value <= 0 {
		return 0, errors.New("robotgateway: invalid generated id")
	}
	return value, nil
}

type TokenSigner interface {
	Sign(claims jwt.Claims) (string, error)
}

type DevicePermissionProvider interface {
	AuthorizedScopes(ctx context.Context, subject, tenantID, robotID string) ([]string, error)
}

type TokenIssueRequest struct {
	Subject  string
	TenantID string
	RobotID  string
	Scopes   []string
	ProofJKT string
	TTL      time.Duration
}

type IssuedToken struct {
	Value     string
	JTI       string
	Scopes    []domain.Scope
	ExpiresAt time.Time
}

type TokenService struct {
	devices     domain.DeviceRepository
	permissions DevicePermissionProvider
	signer      TokenSigner
	ids         IDGenerator
	issuer      string
	maxTTL      time.Duration
	now         func() time.Time
}

func NewTokenService(devices domain.DeviceRepository, permissions DevicePermissionProvider, signer TokenSigner, ids IDGenerator, issuer string, maxTTL time.Duration) (*TokenService, error) {
	if devices == nil || permissions == nil || signer == nil || ids == nil || strings.TrimSpace(issuer) == "" || maxTTL <= 0 {
		return nil, errors.New("robotgateway: token service dependencies and positive max ttl are required")
	}
	return &TokenService{devices: devices, permissions: permissions, signer: signer, ids: ids, issuer: strings.TrimSpace(issuer), maxTTL: maxTTL, now: func() time.Time { return time.Now().UTC() }}, nil
}

func (s *TokenService) Issue(ctx context.Context, req TokenIssueRequest) (IssuedToken, error) {
	req.Subject = strings.TrimSpace(req.Subject)
	req.TenantID = strings.TrimSpace(req.TenantID)
	req.RobotID = strings.TrimSpace(req.RobotID)
	req.ProofJKT = strings.TrimSpace(req.ProofJKT)
	if req.Subject == "" || req.TenantID == "" || req.RobotID == "" || !validJKT(req.ProofJKT) || req.TTL <= 0 {
		return IssuedToken{}, ErrInvalidTokenRequest
	}
	if req.TTL > s.maxTTL || req.TTL < time.Second {
		return IssuedToken{}, ErrTokenTTLTooLong
	}
	device, err := s.devices.Get(ctx, req.RobotID)
	if err != nil {
		return IssuedToken{}, err
	}
	if device.Status != domain.DeviceActive || device.TenantID != req.TenantID {
		return IssuedToken{}, ErrDeviceUnavailable
	}
	authorized, err := s.permissions.AuthorizedScopes(ctx, req.Subject, device.TenantID, device.RobotID)
	if err != nil {
		return IssuedToken{}, err
	}
	scopes, err := domain.IntersectScopes(req.Scopes, authorized)
	if err != nil {
		return IssuedToken{}, err
	}
	jti, err := s.ids.NextString()
	if err != nil {
		return IssuedToken{}, fmt.Errorf("robotgateway: generate jti: %w", err)
	}
	jti = strings.TrimSpace(jti)
	if jti == "" {
		return IssuedToken{}, ErrInvalidTokenRequest
	}
	now := s.now().UTC()
	expiresAt := now.Add(req.TTL)
	token, err := s.signer.Sign(jwt.Claims{
		Issuer: s.issuer, Audience: []string{device.RobotID}, Subject: req.Subject,
		NotBefore: now, ExpiresAt: expiresAt, ID: jti,
		Extra: map[string]any{"scope": scopesAsStrings(scopes), "cnf": map[string]any{"jkt": req.ProofJKT}},
	})
	if err != nil {
		return IssuedToken{}, fmt.Errorf("robotgateway: sign scoped token: %w", err)
	}
	return IssuedToken{Value: token, JTI: jti, Scopes: scopes, ExpiresAt: expiresAt}, nil
}

func scopesAsStrings(scopes []domain.Scope) []string {
	out := make([]string, len(scopes))
	for i, scope := range scopes {
		out[i] = string(scope)
	}
	return out
}

func validJKT(value string) bool {
	if len(value) != 43 || strings.ContainsAny(value, "=+/\r\n") {
		return false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && base64.RawURLEncoding.EncodeToString(decoded) == value
}

// CertificateFingerprint returns the lowercase SHA-256 hex fingerprint of DER.
func CertificateFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// NewProofNonce creates a cryptographically random challenge nonce.
func NewProofNonce() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
