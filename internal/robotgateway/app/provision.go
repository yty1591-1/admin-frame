package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var ErrProvisionDenied = errors.New("robotgateway: key provisioning denied")

type TunnelSessionContext struct {
	RobotID     string
	Fingerprint string
	TenantID    string
}
type ProvisionableKeySetProvider interface {
	domain.KeySetProvider
	Put(set domain.KeySet) error
	ActivateAfterProvision(ctx context.Context, robotID, version string) error
	RevokeAll(ctx context.Context, robotID string) error
}
type KeySetProvisioner struct {
	devices  domain.DeviceRepository
	keys     ProvisionableKeySetProvider
	sessions *TunnelSessionRegistry
}

func NewKeySetProvisioner(devices domain.DeviceRepository, keys ProvisionableKeySetProvider, sessions *TunnelSessionRegistry) (*KeySetProvisioner, error) {
	if devices == nil || keys == nil || sessions == nil {
		return nil, errors.New("robotgateway: provisioning dependencies required")
	}
	return &KeySetProvisioner{devices: devices, keys: keys, sessions: sessions}, nil
}
func (p *KeySetProvisioner) FrameForAuthenticatedSession(ctx context.Context, session TunnelSessionContext) (string, string, error) {
	if session.RobotID == "" || session.Fingerprint == "" || session.TenantID == "" {
		return "", "", ErrProvisionDenied
	}
	device, err := p.devices.Get(ctx, session.RobotID)
	if err != nil {
		return "", "", fmt.Errorf("%w: device lookup", ErrProvisionDenied)
	}
	if device.Status != domain.DeviceActive || device.CertificateFingerprint != strings.ToLower(session.Fingerprint) || device.TenantID != session.TenantID {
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
func (p *KeySetProvisioner) RevokeKeys(ctx context.Context, robotID string) error {
	if err := p.keys.RevokeAll(ctx, robotID); err != nil {
		return err
	}
	p.sessions.Disconnected(robotID)
	return nil
}

func (p *KeySetProvisioner) MarkProvisioned(ctx context.Context, robotID, version string) error {
	if err := p.sessions.KeysProvisioned(robotID, version); err != nil {
		return err
	}
	return p.keys.ActivateAfterProvision(ctx, robotID, version)
}
