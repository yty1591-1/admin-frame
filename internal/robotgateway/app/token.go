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
	// ErrInvalidTokenRequest 表示签发请求字段不完整或格式非法。
	ErrInvalidTokenRequest = errors.New("robotgateway: invalid token request")
	// ErrTokenTTLTooLong 表示请求有效期超出策略上限。
	ErrTokenTTLTooLong = errors.New("robotgateway: token ttl exceeds policy")
	// ErrDeviceUnavailable 表示目标设备不存在或已停用。
	ErrDeviceUnavailable = errors.New("robotgateway: device unavailable")
	// ErrTokenNotFound 表示 jti 不存在、已过期或不属于当前租户。
	ErrTokenNotFound = errors.New("robotgateway: token not found")
)

// IDGenerator 生成分布式唯一字符串 ID。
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

// TokenSigner 签发机器人访问 JWT。
type TokenSigner interface {
	Sign(claims jwt.Claims) (string, error)
}

// DevicePermissionProvider 查询用户对目标机器人的已授权能力。
type DevicePermissionProvider interface {
	AuthorizedScopes(ctx context.Context, subject, tenantID, robotID string) ([]string, error)
}

// TokenIssueRequest 描述一次令牌签发请求。
type TokenIssueRequest struct {
	Subject  string
	TenantID string
	RobotID  string
	Scopes   []string
	ProofJKT string
	TTL      time.Duration
}

// IssuedToken 是签发成功的令牌视图。
type IssuedToken struct {
	Value     string
	JTI       string
	Scopes    []domain.Scope
	ExpiresAt time.Time
}

// RevokedToken 是吊销成功后的视图。
type RevokedToken struct {
	JTI    string
	Status string
}

// RobotCapabilities 是设备可申请 scope 建议集。
type RobotCapabilities struct {
	RobotID string
	Scopes  []string
}

// TokenRevokeRequest 描述一次按 jti 吊销请求。
type TokenRevokeRequest struct {
	JTI      string
	TenantID string
	Subject  string
}

// TokenService 校验设备与权限后签发机器人访问令牌。
type TokenService struct {
	devices     domain.DeviceRepository
	permissions DevicePermissionProvider
	signer      TokenSigner
	ids         IDGenerator
	issued      domain.IssuedTokenRepository
	replay      *TokenReplayGuard
	issuer      string
	maxTTL      time.Duration
	now         func() time.Time
}

// NewTokenService 构造令牌签发应用服务。
func NewTokenService(
	devices domain.DeviceRepository,
	permissions DevicePermissionProvider,
	signer TokenSigner,
	ids IDGenerator,
	issuer string,
	maxTTL time.Duration,
	issued domain.IssuedTokenRepository,
	jtiStore domain.JTIStore,
) (*TokenService, error) {
	if devices == nil || permissions == nil || signer == nil || ids == nil || issued == nil || jtiStore == nil || strings.TrimSpace(issuer) == "" || maxTTL <= 0 {
		return nil, errors.New("robotgateway: token service dependencies and positive max ttl are required")
	}
	replay, err := NewTokenReplayGuard(jtiStore)
	if err != nil {
		return nil, err
	}
	return &TokenService{
		devices: devices, permissions: permissions, signer: signer, ids: ids,
		issued: issued, replay: replay, issuer: strings.TrimSpace(issuer), maxTTL: maxTTL,
		now: func() time.Time { return time.Now().UTC() },
	}, nil
}

// Issue 校验租户与能力后签发 scoped JWT。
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
	record, err := domain.NewIssuedToken(jti, device.RobotID, req.TenantID, req.Subject, expiresAt, now)
	if err != nil {
		return IssuedToken{}, err
	}
	if err := s.issued.Register(ctx, record); err != nil {
		return IssuedToken{}, fmt.Errorf("robotgateway: register issued token: %w", err)
	}
	return IssuedToken{Value: token, JTI: jti, Scopes: scopes, ExpiresAt: expiresAt}, nil
}

// Revoke 按 jti 吊销令牌，并写入防重放表与网关侧对齐。
func (s *TokenService) Revoke(ctx context.Context, req TokenRevokeRequest) (RevokedToken, error) {
	req.JTI = strings.TrimSpace(req.JTI)
	req.TenantID = strings.TrimSpace(req.TenantID)
	req.Subject = strings.TrimSpace(req.Subject)
	if req.JTI == "" || req.TenantID == "" || req.Subject == "" {
		return RevokedToken{}, ErrInvalidTokenRequest
	}
	record, err := s.issued.Get(ctx, req.JTI)
	if err != nil {
		if errors.Is(err, domain.ErrIssuedTokenNotFound) {
			return RevokedToken{}, ErrTokenNotFound
		}
		return RevokedToken{}, err
	}
	if record.TenantID != req.TenantID {
		return RevokedToken{}, ErrTokenNotFound
	}
	now := s.now().UTC()
	if record.Revoked() {
		return RevokedToken{JTI: record.JTI, Status: "revoked"}, nil
	}
	if !record.ExpiresAt.After(now) {
		return RevokedToken{}, ErrTokenNotFound
	}
	if err := s.issued.MarkRevoked(ctx, record.JTI, now); err != nil {
		if errors.Is(err, domain.ErrIssuedTokenNotFound) {
			return RevokedToken{}, ErrTokenNotFound
		}
		return RevokedToken{}, err
	}
	if err := s.replay.Consume(ctx, record.RobotID, record.JTI, record.ExpiresAt); err != nil && !errors.Is(err, ErrTokenReplay) {
		return RevokedToken{}, fmt.Errorf("robotgateway: align jti anti-replay: %w", err)
	}
	return RevokedToken{JTI: record.JTI, Status: "revoked"}, nil
}

// Capabilities 返回主体对目标机器人可申请的 scope 建议集。
func (s *TokenService) Capabilities(ctx context.Context, subject, tenantID, robotID string) (RobotCapabilities, error) {
	subject = strings.TrimSpace(subject)
	tenantID = strings.TrimSpace(tenantID)
	robotID = strings.TrimSpace(robotID)
	if subject == "" || tenantID == "" || robotID == "" {
		return RobotCapabilities{}, ErrInvalidTokenRequest
	}
	device, err := s.devices.Get(ctx, robotID)
	if err != nil {
		return RobotCapabilities{}, err
	}
	if device.TenantID != tenantID {
		return RobotCapabilities{}, domain.ErrDeviceNotFound
	}
	authorized, err := s.permissions.AuthorizedScopes(ctx, subject, device.TenantID, device.RobotID)
	if err != nil {
		return RobotCapabilities{}, err
	}
	scopes := make([]string, 0, len(authorized))
	seen := make(map[string]struct{}, len(authorized))
	catalog := make(map[string]struct{}, len(domain.AllScopes()))
	for _, scope := range domain.AllScopes() {
		catalog[string(scope)] = struct{}{}
	}
	for _, raw := range authorized {
		scope := strings.TrimSpace(raw)
		if scope == "" {
			continue
		}
		if _, ok := catalog[scope]; !ok {
			continue
		}
		if _, dup := seen[scope]; dup {
			continue
		}
		seen[scope] = struct{}{}
		scopes = append(scopes, scope)
	}
	return RobotCapabilities{RobotID: device.RobotID, Scopes: scopes}, nil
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

// CertificateFingerprint 返回证书 DER 的 SHA-256 小写十六进制指纹。
func CertificateFingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// NewProofNonce 生成用于 DPoP 证明的随机挑战串。
func NewProofNonce() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
