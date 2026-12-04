package app

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ErrTunnelIdentity 表示客户端证书或 robot_id 与登记设备不匹配。
var ErrTunnelIdentity = errors.New("robotgateway: tunnel identity rejected")

// TunnelSession 表示 mTLS 隧道认证通过后的设备上下文。
type TunnelSession struct {
	RobotID     string
	Fingerprint string
	TenantID    string
	Device      domain.Device
}

// TunnelAuthenticator 校验设备证书并绑定库存设备记录。
type TunnelAuthenticator struct{ devices domain.DeviceRepository }

// NewTunnelAuthenticator 构造隧道身份认证器。
func NewTunnelAuthenticator(devices domain.DeviceRepository) (*TunnelAuthenticator, error) {
	if devices == nil {
		return nil, errors.New("robotgateway: device repository required")
	}
	return &TunnelAuthenticator{devices: devices}, nil
}

// AuthenticateCertificate 校验对端证书并将指纹与 hello 中的 robot_id 绑定设备。
func (a *TunnelAuthenticator) AuthenticateCertificate(ctx context.Context, certificate *x509.Certificate, robotID string) (TunnelSession, error) {
	if certificate == nil || len(certificate.Raw) == 0 || strings.TrimSpace(robotID) == "" {
		return TunnelSession{}, ErrTunnelIdentity
	}
	fingerprint := CertificateFingerprint(certificate.Raw)
	device, err := a.devices.GetByCertificateFingerprint(ctx, fingerprint)
	if err != nil {
		return TunnelSession{}, fmt.Errorf("%w: device lookup", ErrTunnelIdentity)
	}
	if !device.CertificateBound() {
		return TunnelSession{}, fmt.Errorf("%w: %w", ErrTunnelIdentity, domain.ErrCertificateUnbound)
	}
	if device.Status != domain.DeviceActive || device.RobotID != strings.TrimSpace(robotID) {
		return TunnelSession{}, ErrTunnelIdentity
	}
	return TunnelSession{RobotID: device.RobotID, Fingerprint: fingerprint, TenantID: device.TenantID, Device: device}, nil
}
