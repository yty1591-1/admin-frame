package domain

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

var (
	// ErrInvalidInstallLink 表示安装链接字段不合法。
	ErrInvalidInstallLink = errors.New("robotgateway: invalid install link")
	// ErrInstallLinkNotFound 表示 token 对应链接不存在。
	ErrInstallLinkNotFound = errors.New("robotgateway: install link not found")
	// ErrInstallLinkExpired 表示链接已过期。
	ErrInstallLinkExpired = errors.New("robotgateway: install link expired")
	// ErrInstallLinkRedeemed 表示链接已兑换。
	ErrInstallLinkRedeemed = errors.New("robotgateway: install link already redeemed")
	// ErrCertificateConflict 表示指纹与既有绑定冲突。
	ErrCertificateConflict = errors.New("robotgateway: certificate fingerprint conflict")
	// ErrCertificateUnbound 表示设备尚未绑证，拒绝生产登录。
	ErrCertificateUnbound = errors.New("robotgateway: certificate not bound")
)

// InstallLink 是一次性安装兑换凭证的持久化视图（只含 token 哈希）。
type InstallLink struct {
	ID         int64
	RobotID    string
	TokenHash  string
	ExpiresAt  time.Time
	RedeemedAt *time.Time
	CreatedAt  time.Time
}

// HashInstallToken 返回安装 token 明文的 SHA-256 小写十六进制。
func HashInstallToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// NewInstallLink 校验并构造未兑换的安装链接。
func NewInstallLink(id int64, robotID, tokenHash string, expiresAt, createdAt time.Time) (InstallLink, error) {
	link := InstallLink{
		ID:        id,
		RobotID:   strings.TrimSpace(robotID),
		TokenHash: strings.ToLower(strings.TrimSpace(tokenHash)),
		ExpiresAt: expiresAt.UTC(),
		CreatedAt: createdAt.UTC(),
	}
	if link.ID <= 0 || link.RobotID == "" || len(link.TokenHash) != 64 || link.ExpiresAt.IsZero() || link.CreatedAt.IsZero() {
		return InstallLink{}, ErrInvalidInstallLink
	}
	for _, ch := range link.TokenHash {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return InstallLink{}, ErrInvalidInstallLink
		}
	}
	if !link.ExpiresAt.After(link.CreatedAt) {
		return InstallLink{}, ErrInvalidInstallLink
	}
	return link, nil
}

// Redeemable 判断链接在 now 是否仍可兑换。
func (l InstallLink) Redeemable(now time.Time) error {
	if l.RedeemedAt != nil {
		return ErrInstallLinkRedeemed
	}
	if !now.UTC().Before(l.ExpiresAt) {
		return ErrInstallLinkExpired
	}
	return nil
}

// InstallLinkRepository 持久化安装链接。
type InstallLinkRepository interface {
	Create(ctx context.Context, link InstallLink) error
	GetByTokenHash(ctx context.Context, tokenHash string) (InstallLink, error)
	MarkRedeemed(ctx context.Context, id int64, redeemedAt time.Time) error
	// LatestByRobotID 返回该设备最近一条安装链接（按 created_at 降序）。
	LatestByRobotID(ctx context.Context, robotID string) (InstallLink, error)
}

// NormalizeCertificateFingerprint 规范化 64 位十六进制指纹；空串表示未绑定。
func NormalizeCertificateFingerprint(raw string) (string, error) {
	fp := strings.ToLower(strings.TrimSpace(raw))
	if fp == "" {
		return "", nil
	}
	if len(fp) != 64 {
		return "", ErrInvalidDevice
	}
	for _, ch := range fp {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return "", ErrInvalidDevice
		}
	}
	return fp, nil
}

// CertificateBound 表示设备是否已完成证书绑定。
func (d Device) CertificateBound() bool {
	return strings.TrimSpace(d.CertificateFingerprint) != ""
}
