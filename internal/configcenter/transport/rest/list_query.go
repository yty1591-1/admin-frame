package rest

import (
	"net/http"
	"strings"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

// listWindowResult 是列表查询的分页窗口。
type listWindowResult struct {
	All      bool
	Limit    int
	Offset   int
	Page     int
	PageSize int
}

// listWindow 解析列表窗口。all=true 时忽略 page / page_size，一次最多取 ListAllCap 条。
func listWindow(r *http.Request, cfg pagination.Config) (listWindowResult, error) {
	all, err := parseQueryBool(r.URL.Query().Get("all"))
	if err != nil {
		return listWindowResult{}, apperr.BadRequest("invalid all")
	}
	if all {
		return listWindowResult{All: true, Limit: app.ListAllCap, Page: 1}, nil
	}
	parsed, parseErr := pagination.ParseWith(r, cfg)
	if parseErr != nil {
		return listWindowResult{}, parseErr
	}
	return listWindowResult{
		Limit: parsed.Limit(), Offset: parsed.Offset(),
		Page: parsed.Page, PageSize: parsed.PageSize,
	}, nil
}

// applyListAll 在 all=true 时校验硬上限，并把响应分页改成实际条数。
func applyListAll(all bool, total, page, pageSize int) (responsePage, responsePageSize int, err error) {
	if !all {
		return page, pageSize, nil
	}
	if total > app.ListAllCap {
		return 0, 0, apperr.BadRequest("result exceeds 5000 items")
	}
	return 1, total, nil
}

// parseQueryBool 解析可选布尔查询参数。空值视为 false。
func parseQueryBool(raw string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "false", "0":
		return false, nil
	case "true", "1":
		return true, nil
	default:
		return false, apperr.BadRequest("invalid boolean")
	}
}
