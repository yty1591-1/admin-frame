package memory

import (
	"context"
	"strings"
	"sync"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// InstallProgressRepository 是安装进度的内存实现。
type InstallProgressRepository struct {
	mu      sync.RWMutex
	byRobot map[string][]domain.InstallProgress
}

// NewInstallProgressRepository 构造内存进度仓储。
func NewInstallProgressRepository() *InstallProgressRepository {
	return &InstallProgressRepository{byRobot: make(map[string][]domain.InstallProgress)}
}

// Append 追加一条进度。
func (r *InstallProgressRepository) Append(ctx context.Context, progress domain.InstallProgress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	key := progress.RobotID
	r.byRobot[key] = append(r.byRobot[key], progress)
	return nil
}

// LatestByRobotID 返回该设备最近一条进度。
func (r *InstallProgressRepository) LatestByRobotID(ctx context.Context, robotID string) (domain.InstallProgress, error) {
	if err := ctx.Err(); err != nil {
		return domain.InstallProgress{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := r.byRobot[strings.TrimSpace(robotID)]
	if len(items) == 0 {
		return domain.InstallProgress{}, domain.ErrInstallProgressNotFound
	}
	best := items[0]
	for _, item := range items[1:] {
		if item.ReportedAt.After(best.ReportedAt) || (item.ReportedAt.Equal(best.ReportedAt) && item.ID > best.ID) {
			best = item
		}
	}
	return best, nil
}
