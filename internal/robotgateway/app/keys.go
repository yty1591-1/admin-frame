package app

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var ErrKeySetNotFound = errors.New("robotgateway: key set not found")

func NewKeySet(robotID, version, jwks string) (domain.KeySet, error) {
	return domain.NewKeySet(robotID, version, jwks, time.Now().UTC())
}

type KeySetService struct {
	keys ProvisionableKeySetProvider
	ids  IDGenerator
}

func NewKeySetService(keys ProvisionableKeySetProvider, ids IDGenerator) (*KeySetService, error) {
	if keys == nil || ids == nil {
		return nil, errors.New("robotgateway: keyset dependencies required")
	}
	return &KeySetService{keys: keys, ids: ids}, nil
}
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
func (s *KeySetService) ActivateAfterProvision(ctx context.Context, robotID, version string) error {
	return s.keys.ActivateAfterProvision(ctx, robotID, version)
}
