package app

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var ErrTunnelIdentity = errors.New("robotgateway: tunnel identity rejected")

type TunnelSession struct {
	RobotID     string
	Fingerprint string
	TenantID    string
	Device      domain.Device
}

type TunnelAuthenticator struct{ devices domain.DeviceRepository }

func NewTunnelAuthenticator(devices domain.DeviceRepository) (*TunnelAuthenticator, error) {
	if devices == nil {
		return nil, errors.New("robotgateway: device repository required")
	}
	return &TunnelAuthenticator{devices: devices}, nil
}

// AuthenticateCertificate requires a peer certificate verified by the TLS
// listener, then binds its fingerprint and hello robot_id to device inventory.
func (a *TunnelAuthenticator) AuthenticateCertificate(ctx context.Context, certificate *x509.Certificate, robotID string) (TunnelSession, error) {
	if certificate == nil || len(certificate.Raw) == 0 || strings.TrimSpace(robotID) == "" {
		return TunnelSession{}, ErrTunnelIdentity
	}
	fingerprint := CertificateFingerprint(certificate.Raw)
	device, err := a.devices.GetByCertificateFingerprint(ctx, fingerprint)
	if err != nil {
		return TunnelSession{}, fmt.Errorf("%w: device lookup", ErrTunnelIdentity)
	}
	if device.Status != domain.DeviceActive || device.RobotID != strings.TrimSpace(robotID) {
		return TunnelSession{}, ErrTunnelIdentity
	}
	return TunnelSession{RobotID: device.RobotID, Fingerprint: fingerprint, TenantID: device.TenantID, Device: device}, nil
}
