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
	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

var (
	// ErrInvalidInstallRequest 表示安装签发或兑换参数非法。
	ErrInvalidInstallRequest = errors.New("robotgateway: invalid install request")
	// ErrInstallBaseURL 表示未配置对外安装基址。
	ErrInstallBaseURL = errors.New("robotgateway: install public base URL required")
	// ErrInstallArtifactUnavailable 表示发版元数据未配置或不匹配 arch/os。
	ErrInstallArtifactUnavailable = errors.New("robotgateway: install artifact unavailable")
	// ErrInstallVersionTooLow 表示机端版本未达 redeem 门禁。
	ErrInstallVersionTooLow = errors.New("robotgateway: gateway version below install baseline")
	// ErrInstallProgressUnavailable 表示进度仓储未装配。
	ErrInstallProgressUnavailable = errors.New("robotgateway: install progress unavailable")
)

const (
	defaultInstallTTL = time.Hour
	minInstallTTL     = time.Minute
	maxInstallTTL     = 24 * time.Hour
)

// 引导器应按序完成的阶段（与契约 InstallProgressStage 对齐，不含 failed）。
var bootstrapExpectedStages = []string{
	"preflight", "probe", "fetch", "write", "reach", "redeem",
}

// InstallService 签发、引导清单、发版元数据、进度与兑换一次性安装链接。
type InstallService struct {
	devices    domain.DeviceRepository
	links      domain.InstallLinkRepository
	progress   domain.InstallProgressRepository
	ids        IDGenerator
	now        func() time.Time
	baseURL    string
	mirrorBase string
	artifact   InstallArtifactConfig
	stage0     Stage0CommandConfig
}

// NewInstallService 构造安装用例。
func NewInstallService(
	devices domain.DeviceRepository,
	links domain.InstallLinkRepository,
	ids IDGenerator,
	opts InstallOptions,
) (*InstallService, error) {
	if devices == nil || links == nil || ids == nil {
		return nil, errors.New("robotgateway: install service requires devices, links and ids")
	}
	return &InstallService{
		devices:    devices,
		links:      links,
		progress:   opts.Progress,
		ids:        ids,
		now:        func() time.Time { return time.Now().UTC() },
		baseURL:    strings.TrimRight(strings.TrimSpace(opts.PublicBaseURL), "/"),
		mirrorBase: strings.TrimRight(strings.TrimSpace(opts.MirrorBase), "/"),
		artifact:   opts.Artifact,
		stage0:     opts.Stage0,
	}, nil
}

// IssuedInstallLink 是签发结果（含一次性明文 token 拼进 URL / Stage-0 命令）。
type IssuedInstallLink struct {
	RobotID         string
	InstallURL      string
	ExpiresAt       time.Time
	Stage0Command   string
	Stage0Available bool
}

// IssueLink 为已登记设备签发一次性安装 URL（首跳 bootstrap）。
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
	cmd, ok := buildStage0Command(s.stage0, s.baseURL, s.artifact.Version, installURL)
	return IssuedInstallLink{
		RobotID:         robotID,
		InstallURL:      installURL,
		ExpiresAt:       link.ExpiresAt,
		Stage0Command:   cmd,
		Stage0Available: ok,
	}, nil
}

// BootstrapView 是引导清单。
type BootstrapView struct {
	RobotID             string
	ExpectedStages      []string
	MinVersion          string
	ForceUpdate         bool
	ExpiresAt           time.Time
	TTLSecondsRemaining int
}

// Bootstrap 校验 token 并返回引导清单（不废票）。
func (s *InstallService) Bootstrap(ctx context.Context, token string) (BootstrapView, error) {
	link, device, err := s.loadRedeemableLink(ctx, token)
	if err != nil {
		return BootstrapView{}, err
	}
	_ = device
	now := s.now()
	ttl := int(link.ExpiresAt.Sub(now).Seconds())
	if ttl < 0 {
		ttl = 0
	}
	return BootstrapView{
		RobotID:             link.RobotID,
		ExpectedStages:      append([]string(nil), bootstrapExpectedStages...),
		MinVersion:          strings.TrimSpace(s.artifact.MinVersion),
		ForceUpdate:         s.artifact.ForceUpdate,
		ExpiresAt:           link.ExpiresAt,
		TTLSecondsRemaining: ttl,
	}, nil
}

// ManifestView 是发版元数据视图。
type ManifestView struct {
	Version     string
	ArtifactURL string
	SHA256      string
	Sig         string
	MinVersion  string
	ForceUpdate bool
	Arch        string
	OS          string
	Mirrored    bool
}

// Manifest 校验 token 后返回匹配 arch/os 的发版元数据（可镜像改写）。
func (s *InstallService) Manifest(ctx context.Context, token, arch, osName string) (ManifestView, error) {
	if _, _, err := s.loadRedeemableLink(ctx, token); err != nil {
		return ManifestView{}, err
	}
	if !s.artifact.Complete() {
		return ManifestView{}, ErrInstallArtifactUnavailable
	}
	wantArch := s.artifact.normalizedArch()
	wantOS := s.artifact.normalizedOS()
	arch = strings.ToLower(strings.TrimSpace(arch))
	osName = strings.ToLower(strings.TrimSpace(osName))
	if arch != "" && arch != wantArch {
		return ManifestView{}, ErrInstallArtifactUnavailable
	}
	if osName != "" && osName != wantOS {
		return ManifestView{}, ErrInstallArtifactUnavailable
	}
	artifactURL, mirrored, err := rewriteArtifactURL(s.artifact.ArtifactURL, s.mirrorBase)
	if err != nil {
		return ManifestView{}, err
	}
	minVersion := strings.TrimSpace(s.artifact.MinVersion)
	if minVersion == "" {
		minVersion = s.artifact.Version
	}
	return ManifestView{
		Version:     s.artifact.Version,
		ArtifactURL: artifactURL,
		SHA256:      strings.ToLower(strings.TrimSpace(s.artifact.SHA256)),
		Sig:         strings.TrimSpace(s.artifact.Sig),
		MinVersion:  minVersion,
		ForceUpdate: s.artifact.ForceUpdate,
		Arch:        wantArch,
		OS:          wantOS,
		Mirrored:    mirrored,
	}, nil
}

// ProgressInput 是机端阶段上报。
type ProgressInput struct {
	Token      string
	RobotID    string
	Stage      string
	Status     string
	Detail     string
	ReportedAt time.Time
}

// ReportProgress 记录引导阶段（不废票、不延长 TTL）。
// 允许已兑换 token 继续上报末环进度（redeem 成功后引导器仍可能报 succeeded）。
func (s *InstallService) ReportProgress(ctx context.Context, in ProgressInput) error {
	if s.progress == nil {
		return ErrInstallProgressUnavailable
	}
	link, device, err := s.loadProgressLink(ctx, in.Token)
	if err != nil {
		return err
	}
	robotID := strings.TrimSpace(in.RobotID)
	if robotID == "" {
		robotID = link.RobotID
	}
	if robotID != link.RobotID || robotID != device.RobotID {
		return ErrInvalidInstallRequest
	}
	reportedAt := in.ReportedAt
	if reportedAt.IsZero() {
		reportedAt = s.now()
	}
	id, err := nextInt64ID(s.ids)
	if err != nil {
		return err
	}
	row, err := domain.NewInstallProgress(id, link.ID, robotID, in.Stage, in.Status, in.Detail, reportedAt, s.now())
	if err != nil {
		return ErrInvalidInstallRequest
	}
	return s.progress.Append(ctx, row)
}

// InstallStatusView 是 A 端安装态聚合（不含 token）。
type InstallStatusView struct {
	RobotID          string
	CertificateBound bool
	HasLink          bool
	LinkExpiresAt    *time.Time
	LinkRedeemed     bool
	HasProgress      bool
	Stage            string
	Status           string
	Detail           string
	ReportedAt       *time.Time
}

// InstallStatus 聚合设备绑证、最近链接与最近进度。
func (s *InstallService) InstallStatus(ctx context.Context, robotID string) (InstallStatusView, error) {
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return InstallStatusView{}, ErrInvalidInstallRequest
	}
	device, err := s.devices.Get(ctx, robotID)
	if err != nil {
		return InstallStatusView{}, err
	}
	view := InstallStatusView{
		RobotID:          device.RobotID,
		CertificateBound: device.CertificateBound(),
	}
	if link, err := s.links.LatestByRobotID(ctx, robotID); err == nil {
		view.HasLink = true
		exp := link.ExpiresAt.UTC()
		view.LinkExpiresAt = &exp
		view.LinkRedeemed = link.RedeemedAt != nil
	} else if !errors.Is(err, domain.ErrInstallLinkNotFound) {
		return InstallStatusView{}, err
	}
	if s.progress != nil {
		if p, err := s.progress.LatestByRobotID(ctx, robotID); err == nil {
			view.HasProgress = true
			view.Stage = p.Stage
			view.Status = string(p.Status)
			view.Detail = p.Detail
			ts := p.ReportedAt.UTC()
			view.ReportedAt = &ts
		} else if !errors.Is(err, domain.ErrInstallProgressNotFound) {
			return InstallStatusView{}, err
		}
	}
	return view, nil
}

// RedeemInput 是机端兑换请求。
type RedeemInput struct {
	Token           string
	RobotID         string
	CertFingerprint string
	// GatewayVersion 是引导完成后的 ros_gateway 版本；配置了 MinVersion 时必填。
	GatewayVersion string
}

// RedeemResult 是兑换成功视图。
type RedeemResult struct {
	RobotID    string
	Bound      bool
	RedeemedAt time.Time
}

// Redeem 校验一次性 token、版本门禁并绑定证书指纹。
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
	if err := s.enforceVersionGate(in.GatewayVersion); err != nil {
		return RedeemResult{}, err
	}
	if _, err := s.devices.BindCertificateFingerprint(ctx, robotID, fp, now); err != nil {
		return RedeemResult{}, err
	}
	if err := s.links.MarkRedeemed(ctx, link.ID, now); err != nil {
		return RedeemResult{}, err
	}
	return RedeemResult{RobotID: robotID, Bound: true, RedeemedAt: now}, nil
}

func (s *InstallService) loadRedeemableLink(ctx context.Context, token string) (domain.InstallLink, domain.Device, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return domain.InstallLink{}, domain.Device{}, ErrInvalidInstallRequest
	}
	link, err := s.links.GetByTokenHash(ctx, domain.HashInstallToken(token))
	if err != nil {
		return domain.InstallLink{}, domain.Device{}, err
	}
	now := s.now()
	if err := link.Redeemable(now); err != nil {
		return domain.InstallLink{}, domain.Device{}, err
	}
	device, err := s.devices.Get(ctx, link.RobotID)
	if err != nil {
		return domain.InstallLink{}, domain.Device{}, err
	}
	if device.Status != domain.DeviceActive {
		return domain.InstallLink{}, domain.Device{}, domain.ErrDeviceDisabled
	}
	return link, device, nil
}

// loadProgressLink 允许已兑换 token 上报进度；过期/停用仍拒绝。
func (s *InstallService) loadProgressLink(ctx context.Context, token string) (domain.InstallLink, domain.Device, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return domain.InstallLink{}, domain.Device{}, ErrInvalidInstallRequest
	}
	link, err := s.links.GetByTokenHash(ctx, domain.HashInstallToken(token))
	if err != nil {
		return domain.InstallLink{}, domain.Device{}, err
	}
	now := s.now()
	if link.RedeemedAt == nil {
		if err := link.Redeemable(now); err != nil {
			return domain.InstallLink{}, domain.Device{}, err
		}
	} else if now.After(link.ExpiresAt) {
		// 已兑换且过期：仍接受末环 progress，避免引导器成功路径被 TTL 卡死。
	}
	device, err := s.devices.Get(ctx, link.RobotID)
	if err != nil {
		return domain.InstallLink{}, domain.Device{}, err
	}
	if device.Status != domain.DeviceActive {
		return domain.InstallLink{}, domain.Device{}, domain.ErrDeviceDisabled
	}
	return link, device, nil
}

func (s *InstallService) enforceVersionGate(gatewayVersion string) error {
	minVersion := strings.TrimSpace(s.artifact.MinVersion)
	catalogVersion := strings.TrimSpace(s.artifact.Version)
	if minVersion == "" && !s.artifact.ForceUpdate {
		return nil
	}
	gatewayVersion = strings.TrimSpace(gatewayVersion)
	if gatewayVersion == "" {
		return ErrInvalidInstallRequest
	}
	if minVersion != "" && !versionAtLeast(gatewayVersion, minVersion) {
		return ErrInstallVersionTooLow
	}
	if s.artifact.ForceUpdate && catalogVersion != "" && !versionAtLeast(gatewayVersion, catalogVersion) {
		return ErrInstallVersionTooLow
	}
	return nil
}

// versionAtLeast 判断 current 是否 >= minimum（三段 semver；解析失败视为不满足）。
func versionAtLeast(current, minimum string) bool {
	cur, ok := protocol.ParseSemver(current)
	if !ok {
		return false
	}
	minV, ok := protocol.ParseSemver(minimum)
	if !ok {
		return false
	}
	if cur.Major != minV.Major {
		return cur.Major > minV.Major
	}
	if cur.Minor != minV.Minor {
		return cur.Minor > minV.Minor
	}
	return cur.Patch >= minV.Patch
}

func buildInstallURL(base, token string) (string, error) {
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", ErrInstallBaseURL
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/install/v1/bootstrap"
	q := u.Query()
	q.Set("token", token)
	u.RawQuery = q.Encode()
	return u.String(), nil
}
