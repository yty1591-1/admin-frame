package app

import (
	"context"
	"errors"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var (
	// ErrInvalidKeySetRequest 表示公钥集合版本号非法。
	ErrInvalidKeySetRequest = errors.New("robotgateway: invalid key set request")
	// ErrDeviceMissing 表示公钥操作的目标设备未注册。
	ErrDeviceMissing = errors.New("robotgateway: device not registered")
)

// KeySetAdminService 是公钥集合的平台侧治理用例。
//
// 与 KeySetProvisioner 的分工：provisioner 在隧道会话内完成「下发 + 激活」，
// 本服务只在隧道之外预置与吊销。预置不激活——激活必须等网关 auth.keys.ack，
// 否则平台会认为密钥已生效而设备实际未收到。
type KeySetAdminService struct {
	devices domain.DeviceRepository
	keys    ProvisionableKeySetProvider
	ids     IDGenerator
}

// NewKeySetAdminService 构造公钥治理用例。
func NewKeySetAdminService(devices domain.DeviceRepository, keys ProvisionableKeySetProvider, ids IDGenerator) (*KeySetAdminService, error) {
	if devices == nil || keys == nil || ids == nil {
		return nil, errors.New("robotgateway: key set admin service requires devices, keys and id generator")
	}
	return &KeySetAdminService{devices: devices, keys: keys, ids: ids}, nil
}

// Stage 预置一个待下发版本。
//
// 只接受已注册设备：未注册设备的公钥没有下发对象，落库只会积累孤儿记录。
func (s *KeySetAdminService) Stage(ctx context.Context, robotID, version, jwks string) (domain.KeySet, error) {
	robotID = strings.TrimSpace(robotID)
	version = strings.TrimSpace(version)
	if robotID == "" || version == "" {
		return domain.KeySet{}, ErrInvalidKeySetRequest
	}
	if _, err := s.devices.Get(ctx, robotID); err != nil {
		if errors.Is(err, domain.ErrDeviceNotFound) {
			return domain.KeySet{}, ErrDeviceMissing
		}
		return domain.KeySet{}, err
	}
	set, err := NewKeySet(robotID, version, jwks)
	if err != nil {
		return domain.KeySet{}, err
	}
	id, err := nextInt64ID(s.ids)
	if err != nil {
		return domain.KeySet{}, err
	}
	set.ID = id
	if err := s.keys.Put(set); err != nil {
		return domain.KeySet{}, err
	}
	return set, nil
}

// Versions 返回该设备的全部公钥集合版本（不含 JWKS 本体）。
func (s *KeySetAdminService) Versions(ctx context.Context, robotID string) ([]domain.KeySetVersion, error) {
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return nil, ErrInvalidKeySetRequest
	}
	repository, ok := s.keys.(domain.KeySetVersionRepository)
	if !ok {
		return nil, errors.New("robotgateway: key set provider does not support version listing")
	}
	return repository.Versions(ctx, robotID)
}

// RevokeAll 全量吊销该设备当前信任的公钥。
//
// 该动作会让该设备后续所有 WS 鉴权失败（fail-closed），仅用于密钥泄露等
// 紧急场景；恢复必须重新 Stage 并等网关下发回执。审计在 transport 层记录，
// 因为需要 actor 与 channel 上下文。
func (s *KeySetAdminService) RevokeAll(ctx context.Context, robotID string) error {
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return ErrInvalidKeySetRequest
	}
	if _, err := s.devices.Get(ctx, robotID); err != nil {
		if errors.Is(err, domain.ErrDeviceNotFound) {
			return ErrDeviceMissing
		}
		return err
	}
	return s.keys.RevokeAll(ctx, robotID)
}
