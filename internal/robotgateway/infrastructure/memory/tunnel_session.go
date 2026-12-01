package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// TunnelSessionRepository 在内存中维护会话位置注册表（单测与本地开发）。
type TunnelSessionRepository struct {
	mu      sync.RWMutex
	records map[string]domain.TunnelSessionRecord
}

// NewTunnelSessionRepository 构造内存版注册表仓储。
func NewTunnelSessionRepository() *TunnelSessionRepository {
	return &TunnelSessionRepository{records: make(map[string]domain.TunnelSessionRecord)}
}

// Upsert 覆盖写入设备的当前会话位置。
func (r *TunnelSessionRepository) Upsert(ctx context.Context, record domain.TunnelSessionRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := record.Validate(); err != nil {
		return err
	}
	record.RobotID = strings.TrimSpace(record.RobotID)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.records[record.RobotID] = record
	return nil
}

// Renew 仅更新令牌匹配的现有记录，旧连接不能覆盖新登记。
func (r *TunnelSessionRepository) Renew(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := record.Validate(); err != nil {
		return false, err
	}
	record.RobotID = strings.TrimSpace(record.RobotID)
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.records[record.RobotID]
	if !ok || current.Generation != record.Generation {
		return false, nil
	}
	r.records[record.RobotID] = record
	return true, nil
}

// InsertIfAbsent 只补回缺失的登记，绝不覆盖现有所有者。
func (r *TunnelSessionRepository) InsertIfAbsent(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := record.Validate(); err != nil {
		return false, err
	}
	record.RobotID = strings.TrimSpace(record.RobotID)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.records[record.RobotID]; ok {
		return false, nil
	}
	r.records[record.RobotID] = record
	return true, nil
}

// Delete 仅在 generation 匹配时删除，返回是否真的删掉了一行。
func (r *TunnelSessionRepository) Delete(ctx context.Context, robotID string, generation int64) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	robotID = strings.TrimSpace(robotID)
	r.mu.Lock()
	defer r.mu.Unlock()
	record, ok := r.records[robotID]
	if !ok || record.Generation != generation {
		return false, nil
	}
	delete(r.records, robotID)
	return true, nil
}

// Lookup 查询设备当前位置；未命中与过期分别返回 NotFound / Stale。
func (r *TunnelSessionRepository) Lookup(ctx context.Context, robotID string, now time.Time) (domain.TunnelSessionRecord, error) {
	if err := ctx.Err(); err != nil {
		return domain.TunnelSessionRecord{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	record, ok := r.records[strings.TrimSpace(robotID)]
	if !ok {
		return domain.TunnelSessionRecord{}, domain.ErrSessionRecordNotFound
	}
	if record.Expired(now) {
		return record, domain.ErrSessionRecordStale
	}
	return record, nil
}

// SweepExpired 按过期时间、设备 ID 升序清理不晚于 before 过期的记录。
func (r *TunnelSessionRepository) SweepExpired(ctx context.Context, before time.Time, limit int) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if limit <= 0 {
		return 0, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// 先按过期时刻升序挑出候选，再按 limit 截断：一次只清一批，避免长事务。
	expired := make([]string, 0, len(r.records))
	for robotID, record := range r.records {
		if record.Expired(before) {
			expired = append(expired, robotID)
		}
	}
	sort.Slice(expired, func(i, j int) bool {
		left, right := r.records[expired[i]], r.records[expired[j]]
		if left.ExpiresAt.Equal(right.ExpiresAt) {
			return expired[i] < expired[j]
		}
		return left.ExpiresAt.Before(right.ExpiresAt)
	})
	if len(expired) > limit {
		expired = expired[:limit]
	}
	for _, robotID := range expired {
		delete(r.records, robotID)
	}
	return len(expired), nil
}
