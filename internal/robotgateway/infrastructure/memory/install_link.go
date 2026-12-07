package memory

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// InstallLinkRepository 是安装链接的内存实现。
type InstallLinkRepository struct {
	mu     sync.RWMutex
	byHash map[string]domain.InstallLink
	byID   map[int64]string
}

// NewInstallLinkRepository 构造内存安装链接仓储。
func NewInstallLinkRepository() *InstallLinkRepository {
	return &InstallLinkRepository{
		byHash: make(map[string]domain.InstallLink),
		byID:   make(map[int64]string),
	}
}

// Create 登记安装链接。
func (r *InstallLinkRepository) Create(ctx context.Context, link domain.InstallLink) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byHash[link.TokenHash]; exists {
		return domain.ErrDeviceConflict
	}
	r.byHash[link.TokenHash] = link
	r.byID[link.ID] = link.TokenHash
	return nil
}

// GetByTokenHash 按哈希查询。
func (r *InstallLinkRepository) GetByTokenHash(ctx context.Context, tokenHash string) (domain.InstallLink, error) {
	if err := ctx.Err(); err != nil {
		return domain.InstallLink{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	link, ok := r.byHash[strings.ToLower(strings.TrimSpace(tokenHash))]
	if !ok {
		return domain.InstallLink{}, domain.ErrInstallLinkNotFound
	}
	return link, nil
}

// MarkRedeemed 标记已兑换。
func (r *InstallLinkRepository) MarkRedeemed(ctx context.Context, id int64, redeemedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	hash, ok := r.byID[id]
	if !ok {
		return domain.ErrInstallLinkNotFound
	}
	link := r.byHash[hash]
	if link.RedeemedAt != nil {
		return domain.ErrInstallLinkRedeemed
	}
	t := redeemedAt.UTC()
	link.RedeemedAt = &t
	r.byHash[hash] = link
	return nil
}

// LatestByRobotID 返回该设备最近一条安装链接。
func (r *InstallLinkRepository) LatestByRobotID(ctx context.Context, robotID string) (domain.InstallLink, error) {
	if err := ctx.Err(); err != nil {
		return domain.InstallLink{}, err
	}
	robotID = strings.TrimSpace(robotID)
	r.mu.RLock()
	defer r.mu.RUnlock()
	var best domain.InstallLink
	found := false
	for _, link := range r.byHash {
		if link.RobotID != robotID {
			continue
		}
		if !found || link.CreatedAt.After(best.CreatedAt) {
			best = link
			found = true
		}
	}
	if !found {
		return domain.InstallLink{}, domain.ErrInstallLinkNotFound
	}
	return best, nil
}
