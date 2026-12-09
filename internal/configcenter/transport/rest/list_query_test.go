package rest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

func TestListWindowAllIgnoresPageSize(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/config/v1/secrets?all=true&page_size=101", http.NoBody)
	window, err := listWindow(request, pagination.Config{
		DefaultPageSize: 20, MaxPageSize: 100,
	})
	if err != nil {
		t.Fatalf("listWindow: %v", err)
	}
	if !window.All || window.Limit != app.ListAllCap || window.Offset != 0 || window.Page != 1 || window.PageSize != 0 {
		t.Fatalf("window = %+v", window)
	}
}

func TestApplyListAllRejectsOverCap(t *testing.T) {
	if _, _, err := applyListAll(true, app.ListAllCap, 1, 20); err != nil {
		t.Fatalf("cap boundary must pass, got %v", err)
	}
	_, _, err := applyListAll(true, app.ListAllCap+1, 1, 20)
	if !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("over cap = %v, want bad request", err)
	}
}
