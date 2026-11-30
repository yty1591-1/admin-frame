package admin_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/admin-frame/admin-frame/internal/filestore/transport/admin"
	"github.com/admin-frame/admin-frame/internal/iam"
)

func TestRegisterWiresPermissions(t *testing.T) {
	var seen []string
	authMW := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r)
		})
	}
	perm := func(code string) func(http.Handler) http.Handler {
		return func(_ http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				seen = append(seen, code)
				w.WriteHeader(http.StatusNoContent)
			})
		}
	}

	mux := http.NewServeMux()
	admin.Register(mux, nil, authMW, perm)

	cases := []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/admin/v1/files", string(iam.PermStorageObjectRead)},
		{http.MethodPost, "/admin/v1/files/tickets", string(iam.PermStorageObjectWrite)},
		{http.MethodGet, "/admin/v1/files/storage/usage", string(iam.PermStorageQuotaRead)},
		{http.MethodDelete, "/admin/v1/files/x", string(iam.PermStorageObjectDelete)},
		{http.MethodPost, "/admin/v1/files/x/restore", string(iam.PermStorageObjectDelete)},
	}
	for _, tc := range cases {
		seen = nil
		req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s %s status = %d", tc.method, tc.path, rec.Code)
		}
		if len(seen) != 1 || seen[0] != tc.want {
			t.Fatalf("%s %s perm = %v, want [%s]", tc.method, tc.path, seen, tc.want)
		}
	}
}
