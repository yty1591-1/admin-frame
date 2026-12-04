package admin

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// mapError 把领域错误映射为对外错误码，避免内部细节泄露到响应体。
func mapError(err error) error {
	switch {
	case errors.Is(err, domain.ErrDeviceNotFound):
		return apperr.NotFound("robot device not found")
	case errors.Is(err, domain.ErrModelNotFound):
		return apperr.NotFound("robot device model not found")
	case errors.Is(err, domain.ErrDeviceConflict):
		return apperr.Conflict("robot device already exists")
	case errors.Is(err, domain.ErrLedgerEntryNotFound):
		return apperr.NotFound("device version ledger entry not found")
	case errors.Is(err, domain.ErrInvalidDevice),
		errors.Is(err, domain.ErrInvalidJWKS),
		errors.Is(err, domain.ErrInvalidSN),
		errors.Is(err, domain.ErrInvalidModelCode),
		errors.Is(err, domain.ErrInvalidDeviceModel),
		errors.Is(err, app.ErrInvalidDeviceRequest),
		errors.Is(err, app.ErrInvalidKeySetRequest),
		errors.Is(err, app.ErrDeviceListLimit):
		return apperr.BadRequest(err.Error())
	case errors.Is(err, domain.ErrSNExhausted):
		return apperr.Conflict("robot sn serial exhausted for model week")
	case errors.Is(err, app.ErrDeviceMissing):
		return apperr.NotFound("robot device not found")
	default:
		return err
	}
}

func parseInt(raw string, fallback int) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return 0, err
	}
	return value, nil
}

// decodeJSON 解析必需请求体：限制大小、拒绝未知字段与多余尾随内容。
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Body == nil {
		return apperr.BadRequest("request body is required")
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return apperr.BadRequest("invalid request body")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return apperr.BadRequest("invalid request body")
	}
	return nil
}

// parsePagination 解析 page / page_size（API-05：列表强制分页，上限 100）。
//
// 超限直接拒绝而不是夹紧：调用方按自己的分页循环翻页时，被静默夹紧会
// 让它以为「这一页就是能取到的全部」，与它算出的偏移不一致，表现为漏数据
// 而没有任何报错。
func parsePagination(r *http.Request) (page, pageSize int, err error) {
	query := r.URL.Query()
	page, err = parseInt(query.Get("page"), 1)
	if err != nil || page < 1 {
		return 0, 0, apperr.BadRequest("invalid page")
	}
	pageSize, err = parseInt(query.Get("page_size"), 20)
	if err != nil {
		return 0, 0, apperr.BadRequest("invalid page_size")
	}
	if pageSize < 1 || pageSize > 100 {
		return 0, 0, apperr.BadRequest("page_size must be between 1 and 100")
	}
	return page, pageSize, nil
}

// pageOffset 把 1-based 页码换算成仓储层的 0-based 偏移。
func pageOffset(page, pageSize int) int {
	return (page - 1) * pageSize
}
