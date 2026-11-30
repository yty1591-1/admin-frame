package app

import (
	"context"
	"strings"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// 用量列表游标分页边界（与 OpenAPI limit 上限对齐）。
const (
	DefaultUsageLimit = 20
	MaxUsageLimit     = 100
)

// UsageDependencies 是用量报表用例的依赖。
type UsageDependencies struct {
	Usage domain.UsageRepository
}

// UsageService 处理 A 端容量报表（直接读用量表，不列举桶）。
type UsageService struct {
	usage domain.UsageRepository
}

// NewUsageService 构造用量报表用例。
func NewUsageService(deps UsageDependencies) (*UsageService, error) {
	if deps.Usage == nil {
		return nil, apperr.Internal("filestore usage service requires a usage repository", nil)
	}
	return &UsageService{usage: deps.Usage}, nil
}

// UsageListQuery 是用量列表查询参数。
type UsageListQuery struct {
	// AfterTenantID 游标：返回 tenant_id 大于该值的租户（升序）。
	AfterTenantID string
	// Limit 单页条数。
	Limit int
}

// List 按租户游标分页返回用量。
//
// 不做实时桶列举：管理页反复刷新会打爆对象存储（docs/design/filestore/filestore.md §6.3）。
// 数据范围：调用方（transport）已用权限点挡住；逐行再过 ENT-12 会让
// merchant_set 运营看不到集合外租户——在 app 层统一过滤。
func (s *UsageService) List(ctx context.Context, p Principal, query UsageListQuery) ([]domain.Usage, error) {
	principal := p
	principal.OwnerID = strings.TrimSpace(p.OwnerID)
	principal.Channel = strings.TrimSpace(p.Channel)
	if principal.OwnerID == "" {
		return nil, apperr.Unauthorized("authentication required")
	}
	if !principal.Admin() {
		return nil, apperr.Forbidden("storage usage is admin-only")
	}

	limit := query.Limit
	if limit <= 0 {
		limit = DefaultUsageLimit
	}
	if limit > MaxUsageLimit {
		limit = MaxUsageLimit
	}

	items, err := s.usage.List(ctx, strings.TrimSpace(query.AfterTenantID), limit)
	if err != nil {
		return nil, translate(err)
	}

	// ENT-12：快照存在时只保留数据范围内的租户；快照缺失放行。
	out := make([]domain.Usage, 0, len(items))
	for _, item := range items {
		if err := enforceScope(ctx, "file", item.TenantID); err != nil {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}
