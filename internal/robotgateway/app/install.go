package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var (
	// ErrInvalidInstallRequest 表示安装签发或兑换参数非法。
	ErrInvalidInstallRequest = errors.New("robotgateway: invalid install request")
	// ErrInstallBaseURL 表示未配置对外安装基址。
	ErrInstallBaseURL = errors.New("robotgateway: install public base URL required")
)

const (
	defaultInstallTTL = time.Hour
	minInstallTTL     = time.Minute
	maxInstallTTL     = 24 * time.Hour
)

// InstallService 签发与兑换一次性安装链接。
type InstallService struct {
	devices domain.DeviceRepository
	links   domain.InstallLinkRepository
	ids     IDGenerator
	now     func() time.Time
	baseURL string
}

// NewInstallService 构造安装用例。
func NewInstallService(devices domain.DeviceRepository, links domain.InstallLinkRepository, ids IDGenerator, publicBaseURL string) (*InstallService, error) {
	if devices == nil || links == nil || ids == nil {
		return nil, errors.New("robotgateway: install service requires devices, links and ids")
	}
	return &InstallService{
		devices: devices,
		links:   links,
		ids:     ids,
		now:     func() time.Time { return time.Now().UTC() },
		baseURL: strings.TrimRight(strings.TrimSpace(publicBaseURL), "/"),
	}, nil
}

// IssuedInstallLink 是签发结果（含一次性明文 token 拼进 URL）。
type IssuedInstallLink struct {
	RobotID    string
	InstallURL string
	ExpiresAt  time.Time
}

// IssueLink 为已登记设备签发一次性安装 URL。
func (s *InstallService) IssueLink(ctx context.Context, robotID string, ttlSeconds int) (IssuedInstallLink, error) {
	if s.baseURL == "" {
		return IssuedInstallLink{}, ErrInstallBaseURL
	}
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return IssuedInstallLink{}, ErrInvalidInstallRequest
	}
	if _, err := s.devices.Get(ctx, robotID); err != nil {
		return IssuedInstallLink{}, err
	}
	ttl := defaultInstallTTL
	if ttlSeconds > 0 {
		ttl = time.Duration(ttlSeconds) * time.Second
	}
	if ttl < minInstallTTL || ttl > maxInstallTTL {
		return IssuedInstallLink{}, ErrInvalidInstallRequest
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return IssuedInstallLink{}, fmt.Errorf("robotgateway: generate install token: %w", err)
	}
	token := hex.EncodeToString(raw[:])
	now := s.now()
	id, err := nextInt64ID(s.ids)
	if err != nil {
		return IssuedInstallLink{}, err
	}
	link, err := domain.NewInstallLink(id, robotID, domain.HashInstallToken(token), now.Add(ttl), now)
	if err != nil {
		return IssuedInstallLink{}, ErrInvalidInstallRequest
	}
	if err := s.links.Create(ctx, link); err != nil {
		return IssuedInstallLink{}, err
	}
	installURL, err := buildInstallURL(s.baseURL, token)
	if err != nil {
		return IssuedInstallLink{}, err
	}
	return IssuedInstallLink{RobotID: robotID, InstallURL: installURL, ExpiresAt: link.ExpiresAt}, nil
}

// RedeemInput 是机端兑换请求。
type RedeemInput struct {
	Token            string
	RobotID          string
	CertFingerprint  string
}

// RedeemResult 是兑换成功视图。
type RedeemResult struct {
	RobotID     string
	Bound       bool
	RedeemedAt  time.Time
}

// Redeem 校验一次性 token 并绑定证书指纹。
func (s *InstallService) Redeem(ctx context.Context, in RedeemInput) (RedeemResult, error) {
	token := strings.TrimSpace(in.Token)
	robotID := strings.TrimSpace(in.RobotID)
	if token == "" || robotID == "" {
		return RedeemResult{}, ErrInvalidInstallRequest
	}
	fp, err := domain.NormalizeCertificateFingerprint(in.CertFingerprint)
	if err != nil || fp == "" {
		return RedeemResult{}, ErrInvalidInstallRequest
	}
	link, err := s.links.GetByTokenHash(ctx, domain.HashInstallToken(token))
	if err != nil {
		return RedeemResult{}, err
	}
	now := s.now()
	if err := link.Redeemable(now); err != nil {
		return RedeemResult{}, err
	}
	if link.RobotID != robotID {
		return RedeemResult{}, ErrInvalidInstallRequest
	}
	device, err := s.devices.Get(ctx, robotID)
	if err != nil {
		return RedeemResult{}, err
	}
	if device.Status != domain.DeviceActive {
		return RedeemResult{}, domain.ErrDeviceDisabled
	}
	if _, err := s.devices.BindCertificateFingerprint(ctx, robotID, fp, now); err != nil {
		return RedeemResult{}, err
	}
	if err := s.links.MarkRedeemed(ctx, link.ID, now); err != nil {
		return RedeemResult{}, err
	}
	return RedeemResult{RobotID: robotID, Bound: true, RedeemedAt: now}, nil
}

func buildInstallURL(base, token string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", ErrInstallBaseURL
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/install/v1/redeem"
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
