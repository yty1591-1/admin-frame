package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// UsageRepository 是租户用量的内存仓储。
//
// Reserve 用互斥锁把「累加 → 回读判定 → 超限回滚」做成原子操作，
// 与 MySQL 实现的单事务语义一致（docs/design/filestore/filestore.md §6.2）。把判定放在
// 锁外或用「读-改-写」两次加锁，都会让并发签票据集体穿透限额。
type UsageRepository struct {
	mu    sync.Mutex
	usage map[string]domain.Usage
}

// NewUsageRepository 构造空仓储。
func NewUsageRepository() *UsageRepository {
	return &UsageRepository{usage: make(map[string]domain.Usage)}
}

// Get 实现 domain.UsageRepository：行不存在返回零值用量而非错误。
func (r *UsageRepository) Get(ctx context.Context, tenantID string) (domain.Usage, error) {
	if err := ctx.Err(); err != nil {
		return domain.Usage{}, err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.Usage{}, domain.ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if usage, ok := r.usage[tenant]; ok {
		return usage, nil
	}
	return domain.Usage{TenantID: tenant}, nil
}

// Reserve 实现 domain.UsageRepository：累加后判定，超限回滚并返回 ErrQuotaExceeded。
func (r *UsageRepository) Reserve(ctx context.Context, tenantID string, declared, limit int64, now time.Time) (domain.Usage, error) {
	if err := ctx.Err(); err != nil {
		return domain.Usage{}, err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.Usage{}, domain.ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	current := r.usage[tenant]
	if current.TenantID == "" {
		current.TenantID = tenant
	}
	// 判定用「预占后」的投影值，与 MySQL 的「累加后回读」等价。
	if err := domain.QuotaCheck(current.UsedBytes, limit, declared); err != nil {
		return current, err
	}
	current.UsedBytes += declared
	current.UpdatedAt = now.UTC()
	r.usage[tenant] = current
	return current, nil
}

// Adjust 实现 domain.UsageRepository：原子应用字节与计数差额。
func (r *UsageRepository) Adjust(ctx context.Context, tenantID string, byteDelta, countDelta int64, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.ErrInvalidArgument
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current := r.usage[tenant]
	current.TenantID = tenant
	current.ApplyDelta(byteDelta, now)
	// 计数同样不得为负：complete 只 +1，重复调用由票据状态机挡住。
	current.FileCount += countDelta
	if current.FileCount < 0 {
		current.FileCount = 0
	}
	if current.UpdatedAt.IsZero() {
		current.UpdatedAt = now.UTC()
	}
	r.usage[tenant] = current
	return nil
}

// Release 实现 domain.UsageRepository。
func (r *UsageRepository) Release(ctx context.Context, tenantID string, sizeBytes int64, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.ErrInvalidArgument
	}
	if sizeBytes <= 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	current, ok := r.usage[tenant]
	if !ok {
		// 无用量行意味着从未预占：释放是幂等空操作，不制造负值行。
		return nil
	}
	current.Release(sizeBytes, now)
	r.usage[tenant] = current
	return nil
}

// List 实现 domain.UsageRepository：按 tenant_id 升序游标分页。
func (r *UsageRepository) List(ctx context.Context, afterTenantID string, limit int) ([]domain.Usage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	after := strings.TrimSpace(afterTenantID)
	r.mu.Lock()
	defer r.mu.Unlock()
	tenants := make([]string, 0, len(r.usage))
	for tenant := range r.usage {
		if after != "" && tenant <= after {
			continue
		}
		tenants = append(tenants, tenant)
	}
	sort.Strings(tenants)
	out := make([]domain.Usage, 0, len(tenants))
	for _, tenant := range tenants {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, r.usage[tenant])
	}
	return out, nil
}
