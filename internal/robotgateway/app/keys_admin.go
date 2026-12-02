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
	// 首版密钥要在预置后立即激活，否则真机首次接入会死锁：
	// 下发链路（FrameForAuthenticatedSession）只取 active 版本，而把
	// provisioning 转成 active 的唯一入口是收到设备 auth.keys 回执后的
	// MarkProvisioned；设备要先收到密钥才能回执，于是永远等不到。
	// 这与「预置不激活」并不矛盾——后半句的前提是已有可用信任根，
	// 轮换时才需要等设备确认；首版没有「旧密钥仍可用」这一保护对象。
	// 回执的价值也不受影响：密钥集 active 只表示平台愿意下发，设备是否
	// 已收到仍由会话的 KeysReady 判定，未回执时业务入口全拒。
	firstVersion := s.isFirstKeySet(ctx, robotID)
	if err := s.keys.Put(set); err != nil {
		return domain.KeySet{}, err
	}
	if firstVersion {
		if err := s.keys.ActivateAfterProvision(ctx, robotID, version); err != nil {
			return domain.KeySet{}, err
		}
	}
	return set, nil
}

// isFirstKeySet 判断该设备是否尚无 active 公钥版本。
//
// 只做只读探测，失败时按「不是首版」处理：宁可多一次不激活（保持原语义），
// 也不要在读不清状态下把轮换版本提前转正。
func (s *KeySetAdminService) isFirstKeySet(ctx context.Context, robotID string) bool {
	lister, ok := s.keys.(domain.KeySetVersionRepository)
	if !ok {
		return false
	}
	versions, err := lister.Versions(ctx, robotID)
	if err != nil {
		return false
	}
	for _, version := range versions {
		if version.Status == domain.KeySetActive {
			return false
		}
	}
	return true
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
