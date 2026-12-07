package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ErrProvisionDenied 表示会话或设备状态不允许下发密钥。
var ErrProvisionDenied = errors.New("robotgateway: key provisioning denied")

// TunnelSessionContext 携带隧道认证后的设备标识，用于密钥下发。
type TunnelSessionContext struct {
	RobotID     string
	Fingerprint string
	TenantID    string
}

// ProvisionableKeySetProvider 扩展只读公钥查询，支持预置与吊销。
type ProvisionableKeySetProvider interface {
	domain.KeySetProvider
	Put(set domain.KeySet) error
	ActivateAfterProvision(ctx context.Context, robotID, version string) error
	RevokeAll(ctx context.Context, robotID string) error
}

// KeySetProvisioner 向已认证隧道会话下发 auth.keys 并协调激活。
type KeySetProvisioner struct {
	devices  domain.DeviceRepository
	keys     ProvisionableKeySetProvider
	sessions *TunnelSessionRegistry
}

// NewKeySetProvisioner 构造密钥预置编排器。
func NewKeySetProvisioner(devices domain.DeviceRepository, keys ProvisionableKeySetProvider, sessions *TunnelSessionRegistry) (*KeySetProvisioner, error) {
	if devices == nil || keys == nil || sessions == nil {
		return nil, errors.New("robotgateway: provisioning dependencies required")
	}
	return &KeySetProvisioner{devices: devices, keys: keys, sessions: sessions}, nil
}

// FrameForAuthenticatedSession 校验设备后生成 auth.keys 帧与版本号。
//
//nolint:gocritic // unnamedResult: 调用点按 (frame, version) 位置解构
func (p *KeySetProvisioner) FrameForAuthenticatedSession(ctx context.Context, session TunnelSessionContext) (string, string, error) {
	// robot_id + 指纹是硬约束；tenant 允许为空（SN 发号可无商户），但仍须与设备台账一致。
	if session.RobotID == "" || session.Fingerprint == "" {
		return "", "", ErrProvisionDenied
	}
	device, err := p.devices.Get(ctx, session.RobotID)
	if err != nil {
		return "", "", fmt.Errorf("%w: device lookup", ErrProvisionDenied)
	}
	if device.Status != domain.DeviceActive || !strings.EqualFold(device.CertificateFingerprint, session.Fingerprint) || device.TenantID != session.TenantID {
		return "", "", ErrProvisionDenied
	}
	set, err := p.keys.Current(session.RobotID)
	if err != nil {
		return "", "", err
	}
	validated, err := domain.NewKeySet(set.RobotID, set.Version, set.JWKS, set.UpdatedAt)
	if err != nil || validated.RobotID != device.RobotID {
		return "", "", domain.ErrInvalidJWKS
	}
	// version 是平台侧附加字段：协议未定义版本协商，但设备回 ack 时
	// 必须回传本次下发的版本，否则平台无法确认激活的是哪一版密钥集。
	frame, err := json.Marshal(struct {
		Op      string `json:"op"`
		Version string `json:"version"`
		JWKS    string `json:"jwks"`
	}{Op: "auth.keys", Version: set.Version, JWKS: set.JWKS})
	if err != nil {
		return "", "", err
	}
	return set.Version, string(frame), nil
}

// RevokeTrust 清空设备的信任密钥，但保留隧道会话登记。
//
// 与「设备下线」不同：吊销后连接仍然在线，只是业务入口应全部拒绝，
// 直到重新下发 auth.keys 并收到回执。契约 §6.7 规定该动作只能由平台发起。
func (p *KeySetProvisioner) RevokeTrust(ctx context.Context, robotID string) error {
	return p.keys.RevokeAll(ctx, robotID)
}

// MarkProvisioned 标记隧道密钥就绪并激活对应公钥版本。
func (p *KeySetProvisioner) MarkProvisioned(ctx context.Context, robotID, version string) error {
	if err := p.sessions.KeysProvisioned(robotID, version); err != nil {
		return err
	}
	return p.keys.ActivateAfterProvision(ctx, robotID, version)
}
