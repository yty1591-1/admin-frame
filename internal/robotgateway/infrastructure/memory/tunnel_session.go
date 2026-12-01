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

// SweepExpired 批量删除 before 之前过期的记录，返回删除行数。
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
	sort.Strings(expired)
	if len(expired) > limit {
		expired = expired[:limit]
	}
	for _, robotID := range expired {
		delete(r.records, robotID)
	}
	return len(expired), nil
}
