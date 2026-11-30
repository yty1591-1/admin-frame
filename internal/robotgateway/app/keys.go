package app

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ErrKeySetNotFound 表示指定机器人无当前可用公钥集合。
var ErrKeySetNotFound = errors.New("robotgateway: key set not found")

// NewKeySet 校验 JWKS 并以当前时间为更新时间构造 KeySet。
func NewKeySet(robotID, version, jwks string) (domain.KeySet, error) {
	return domain.NewKeySet(robotID, version, jwks, time.Now().UTC())
}

// KeySetService 负责预置设备验签公钥并触发隧道侧激活。
type KeySetService struct {
	keys ProvisionableKeySetProvider
	ids  IDGenerator
}

// NewKeySetService 构造公钥预置应用服务。
func NewKeySetService(keys ProvisionableKeySetProvider, ids IDGenerator) (*KeySetService, error) {
	if keys == nil || ids == nil {
		return nil, errors.New("robotgateway: keyset dependencies required")
	}
	return &KeySetService{keys: keys, ids: ids}, nil
}

// Stage 写入 provisioning 状态的公钥版本并分配存储 ID。
func (s *KeySetService) Stage(robotID, version, jwks string) error {
	set, err := NewKeySet(robotID, version, jwks)
	if err != nil {
		return err
	}
	id, err := s.ids.NextString()
	if err != nil {
		return err
	}
	set.ID, err = strconv.ParseInt(id, 10, 64)
	if err != nil || set.ID <= 0 {
		return errors.New("robotgateway: invalid generated keyset ID")
	}
	return s.keys.Put(set)
}

// ActivateAfterProvision 在设备回执后将指定版本设为 active。
func (s *KeySetService) ActivateAfterProvision(ctx context.Context, robotID, version string) error {
	return s.keys.ActivateAfterProvision(ctx, robotID, version)
}
