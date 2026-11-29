package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// ObjectRepository 是文件对象的内存仓储。
//
// 唯一约束按 (bucket, object_key) 与 file_id 两路维护：两者都是 MySQL 的
// UNIQUE KEY，内存实现若不模拟，重复键只会在生产暴露。
type ObjectRepository struct {
	mu     sync.RWMutex
	byID   map[int64]domain.FileObject
	byFile map[string]int64
	byKey  map[string]int64
	nextID int64
}

// NewObjectRepository 构造空仓储。
func NewObjectRepository() *ObjectRepository {
	return &ObjectRepository{
		byID:   make(map[int64]domain.FileObject),
		byFile: make(map[string]int64),
		byKey:  make(map[string]int64),
	}
}

// Create 实现 domain.ObjectRepository。
func (r *ObjectRepository) Create(ctx context.Context, object domain.FileObject) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := object.Validate(); err != nil {
		return err
	}
	key := bucketKey(object.Bucket, object.ObjectKey)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byFile[object.FileID]; exists {
		return domain.ErrConflict
	}
	if _, exists := r.byKey[key]; exists {
		return domain.ErrConflict
	}
	id := object.ID
	if id <= 0 {
		r.nextID++
		id = r.nextID
		object.ID = id
	}
	r.byID[id] = object
	r.byFile[object.FileID] = id
	r.byKey[key] = id
	return nil
}

// Update 实现 domain.ObjectRepository：按 file_id + tenant_id 定位。
func (r *ObjectRepository) Update(ctx context.Context, object domain.FileObject) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := object.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id, exists := r.byFile[object.FileID]
	if !exists {
		return domain.ErrNotFound
	}
	current := r.byID[id]
	if current.TenantID != object.TenantID {
		// 跨租户更新必须与「不存在」同响应，避免探测他人 file_id。
		return domain.ErrNotFound
	}
	r.byID[id] = object
	r.byKey[bucketKey(object.Bucket, object.ObjectKey)] = id
	return nil
}

// GetByFileID 实现 domain.ObjectRepository：租户不符返回 ErrNotFound。
func (r *ObjectRepository) GetByFileID(ctx context.Context, tenantID, fileID string) (domain.FileObject, error) {
	if err := ctx.Err(); err != nil {
		return domain.FileObject{}, err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.FileObject{}, domain.ErrNotFound
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, exists := r.byFile[fileID]
	if !exists {
		return domain.FileObject{}, domain.ErrNotFound
	}
	object := r.byID[id]
	if object.TenantID != tenant {
		return domain.FileObject{}, domain.ErrNotFound
	}
	return object, nil
}

// List 实现 domain.ObjectRepository。
func (r *ObjectRepository) List(ctx context.Context, filter domain.ObjectFilter) (domain.ObjectPage, error) {
	if err := ctx.Err(); err != nil {
		return domain.ObjectPage{}, err
	}
	tenant := strings.TrimSpace(filter.TenantID)
	if tenant == "" {
		// fail closed：空租户不得退化为「查全部」。
		return domain.ObjectPage{}, domain.ErrInvalidArgument
	}
	keyword := strings.ToLower(strings.TrimSpace(filter.Keyword))

	r.mu.RLock()
	defer r.mu.RUnlock()
	matched := make([]domain.FileObject, 0, len(r.byID))
	for _, object := range r.byID {
		if object.TenantID != tenant {
			continue
		}
		if filter.OwnerID != "" && object.OwnerID != filter.OwnerID {
			continue
		}
		if filter.Category != "" && object.Category != filter.Category {
			continue
		}
		if filter.Status != "" {
			if object.Status != filter.Status {
				continue
			}
		} else if object.Status != domain.StatusActive {
			// 默认只列 active：回收站要显式带 status=deleted。
			continue
		}
		if keyword != "" && !strings.Contains(strings.ToLower(object.Filename), keyword) {
			continue
		}
		matched = append(matched, object)
	}
	// 固定排序：created_at 降序、file_id 升序，保证分页稳定可复现。
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].FileID < matched[j].FileID
	})

	total := len(matched)
	start := filter.Offset
	if start < 0 {
		start = 0
	}
	if start > total {
		start = total
	}
	end := total
	if filter.Limit > 0 && start+filter.Limit < end {
		end = start + filter.Limit
	}
	return domain.ObjectPage{Items: matched[start:end], Total: total}, nil
}

// ListByTenant 实现 domain.ObjectRepository（租户级联处置用）。
func (r *ObjectRepository) ListByTenant(ctx context.Context, tenantID string, afterID int64, limit int) ([]domain.FileObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return nil, domain.ErrInvalidArgument
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.FileObject, 0, limit)
	ids := make([]int64, 0, len(r.byID))
	for id, object := range r.byID {
		if object.TenantID != tenant || id <= afterID {
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, r.byID[id])
	}
	return out, nil
}

// ListTrashExpired 实现 domain.ObjectRepository（sweep 用）。
func (r *ObjectRepository) ListTrashExpired(ctx context.Context, before time.Time, limit int) ([]domain.FileObject, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.FileObject, 0, limit)
	for _, object := range r.byID {
		if object.Status != domain.StatusDeleted || object.ExpiresAt.IsZero() {
			continue
		}
		if !object.ExpiresAt.Before(before.UTC()) {
			continue
		}
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, object)
	}
	return out, nil
}

// CountByStatus 实现 domain.ObjectRepository。
func (r *ObjectRepository) CountByStatus(ctx context.Context, tenantID string, status domain.Status) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return 0, domain.ErrInvalidArgument
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var count int64
	for _, object := range r.byID {
		if object.TenantID == tenant && object.Status == status {
			count++
		}
	}
	return count, nil
}

// bucketKey 生成 (bucket, key) 的唯一标识。
func bucketKey(bucket, key string) string { return bucket + "\x00" + key }
