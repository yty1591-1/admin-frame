// Package admin 提供 A 端文件中心路由（/admin/v1/files*）。
//
// 路由与权限点集中注册；读 / 写 / 删 / 配额四权分离。
// transport 只依赖 shared 契约，不 import internal/platform（LAYER-01）。
package admin

import (
	"net/http"

	"github.com/admin-frame/admin-frame/internal/filestore/transport/rest"
	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// Register 把 A 端文件中心路由挂到 mux。
func Register(mux *http.ServeMux, h *rest.Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) {
	read := perm(string(iam.PermStorageObjectRead))
	write := perm(string(iam.PermStorageObjectWrite))
	del := perm(string(iam.PermStorageObjectDelete))
	quota := perm(string(iam.PermStorageQuotaRead))

	mux.Handle("GET /admin/v1/files", authMW(read(http.HandlerFunc(h.List))))
	mux.Handle("POST /admin/v1/files/tickets", authMW(write(http.HandlerFunc(h.CreateTicket))))
	mux.Handle("POST /admin/v1/files/tickets/{id}/complete", authMW(write(http.HandlerFunc(h.Complete))))
	mux.Handle("DELETE /admin/v1/files/tickets/{id}", authMW(write(http.HandlerFunc(h.Abort))))
	mux.Handle("GET /admin/v1/files/storage/usage", authMW(quota(http.HandlerFunc(h.ListUsage))))
	mux.Handle("GET /admin/v1/files/{id}", authMW(read(http.HandlerFunc(h.Get))))
	mux.Handle("DELETE /admin/v1/files/{id}", authMW(del(http.HandlerFunc(h.Delete))))
	mux.Handle("GET /admin/v1/files/{id}/url", authMW(read(http.HandlerFunc(h.OpenURL))))
	mux.Handle("POST /admin/v1/files/{id}/restore", authMW(del(http.HandlerFunc(h.Restore))))
}

// NewRouter 注册 A 端文件路由并挂接鉴权与权限中间件（测试用）。
func NewRouter(h *rest.Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) http.Handler {
	mux := http.NewServeMux()
	Register(mux, h, authMW, perm)
	return mux
}
