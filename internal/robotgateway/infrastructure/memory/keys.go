package memory

import (
	"context"
	"errors"
	"sort"
	"sync"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

var ErrKeySetNotFound = errors.New("robotgateway: key set not found")

type KeySetRepository struct {
	mu     sync.RWMutex
	sets   map[string]map[string]domain.KeySet
	status map[string]map[string]domain.KeySetStatus
	active map[string]string
}

func NewKeySetRepository() *KeySetRepository {
	return &KeySetRepository{
		sets:   make(map[string]map[string]domain.KeySet),
		status: make(map[string]map[string]domain.KeySetStatus),
		active: make(map[string]string),
	}
}
func (r *KeySetRepository) Put(set domain.KeySet) error {
	if _, err := domain.NewKeySet(set.RobotID, set.Version, set.JWKS, set.UpdatedAt); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	versions := r.sets[set.RobotID]
	if versions == nil {
		versions = make(map[string]domain.KeySet)
		r.sets[set.RobotID] = versions
	}
	statuses := r.status[set.RobotID]
	if statuses == nil {
		statuses = make(map[string]domain.KeySetStatus)
		r.status[set.RobotID] = statuses
	}
	if old, ok := versions[set.Version]; ok && old.JWKS != set.JWKS {
		return domain.ErrInvalidJWKS
	}
	versions[set.Version] = set
	// 重复预置同一版本不改变状态：已 active 的版本不能被降级回 provisioning。
	if _, exists := statuses[set.Version]; !exists {
		statuses[set.Version] = domain.KeySetProvisioning
	}
	return nil
}
func (r *KeySetRepository) Current(robotID string) (domain.KeySet, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	version := r.active[robotID]
	set, ok := r.sets[robotID][version]
	if !ok {
		return domain.KeySet{}, ErrKeySetNotFound
	}
	return set, nil
}
func (r *KeySetRepository) ActivateAfterProvision(ctx context.Context, robotID, version string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.sets[robotID][version]; !ok {
		return ErrKeySetNotFound
	}
	statuses := r.status[robotID]
	if statuses == nil {
		statuses = make(map[string]domain.KeySetStatus)
		r.status[robotID] = statuses
	}
	// 与 MySQL 版一致：切换 active 时把其它版本标记为 retired。
	for existing, status := range statuses {
		if existing != version && status == domain.KeySetActive {
			statuses[existing] = domain.KeySetRetired
		}
	}
	statuses[version] = domain.KeySetActive
	r.active[robotID] = version
	return nil
}
func (r *KeySetRepository) RevokeAll(ctx context.Context, robotID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, robotID)
	delete(r.sets, robotID)
	delete(r.status, robotID)
	return nil
}

func (r *KeySetRepository) Versions(ctx context.Context, robotID string) ([]domain.KeySetVersion, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	sets := r.sets[robotID]
	if len(sets) == 0 {
		return []domain.KeySetVersion{}, nil
	}
	out := make([]domain.KeySetVersion, 0, len(sets))
	for version, set := range sets {
		status := r.status[robotID][version]
		if status == "" {
			status = domain.KeySetProvisioning
		}
		out = append(out, domain.KeySetVersion{
			RobotID:   set.RobotID,
			Version:   version,
			Status:    status,
			CreatedAt: set.UpdatedAt,
		})
	}
	// 按创建时间倒序，最新版本在前；同时间按版本号稳定排序。
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].Version > out[j].Version
	})
	return out, nil
}
