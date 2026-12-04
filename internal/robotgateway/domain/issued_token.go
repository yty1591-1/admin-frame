package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	// ErrIssuedTokenNotFound 表示签发台账中不存在该 jti。
	ErrIssuedTokenNotFound = errors.New("robotgateway: issued token not found")
	// ErrInvalidIssuedToken 表示签发台账字段非法。
	ErrInvalidIssuedToken = errors.New("robotgateway: invalid issued token")
)

// IssuedToken 是平台签发机器人访问 JWT 后的台账记录。
type IssuedToken struct {
	JTI       string
	RobotID   string
	TenantID  string
	Subject   string
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

// NewIssuedToken 校验并构造未吊销的签发记录。
func NewIssuedToken(jti, robotID, tenantID, subject string, expiresAt, createdAt time.Time) (IssuedToken, error) {
	rec := IssuedToken{
		JTI:       strings.TrimSpace(jti),
		RobotID:   strings.TrimSpace(robotID),
		TenantID:  strings.TrimSpace(tenantID),
		Subject:   strings.TrimSpace(subject),
		ExpiresAt: expiresAt.UTC(),
		CreatedAt: createdAt.UTC(),
	}
	if rec.JTI == "" || rec.RobotID == "" || rec.TenantID == "" || rec.Subject == "" {
		return IssuedToken{}, ErrInvalidIssuedToken
	}
	if rec.ExpiresAt.IsZero() || rec.CreatedAt.IsZero() || !rec.ExpiresAt.After(rec.CreatedAt) {
		return IssuedToken{}, ErrInvalidIssuedToken
	}
	return rec, nil
}

// Revoked 表示记录是否已吊销。
func (t IssuedToken) Revoked() bool {
	return t.RevokedAt != nil
}

// IssuedTokenRepository 持久化签发台账，供按 jti 吊销。
type IssuedTokenRepository interface {
	Register(ctx context.Context, token IssuedToken) error
	Get(ctx context.Context, jti string) (IssuedToken, error)
	MarkRevoked(ctx context.Context, jti string, revokedAt time.Time) error
}
