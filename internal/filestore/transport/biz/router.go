// Package biz 提供 B 端文件中心路由（/biz/v1/files*）。
//
// 隔离约束：租户恒取令牌的 current_tenant，请求参数不得覆盖；
// 同商户内不同用户之间仍按 owner 隔离（由用例层兜底）。
package biz

import (
	"net/http"

	"github.com/admin-frame/admin-frame/internal/filestore/transport/rest"
	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// Register 把 B 端文件中心路由挂到 mux。
func Register(mux *http.ServeMux, h *rest.Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) {
	read := perm(string(iam.PermStorageObjectRead))
	write := perm(string(iam.PermStorageObjectWrite))
	del := perm(string(iam.PermStorageObjectDelete))

	mux.Handle("GET /biz/v1/files", authMW(read(http.HandlerFunc(h.List))))
	mux.Handle("POST /biz/v1/files/tickets", authMW(write(http.HandlerFunc(h.CreateTicket))))
	mux.Handle("POST /biz/v1/files/tickets/{id}/complete", authMW(write(http.HandlerFunc(h.Complete))))
	mux.Handle("DELETE /biz/v1/files/tickets/{id}", authMW(write(http.HandlerFunc(h.Abort))))
	mux.Handle("GET /biz/v1/files/{id}", authMW(read(http.HandlerFunc(h.Get))))
	mux.Handle("DELETE /biz/v1/files/{id}", authMW(del(http.HandlerFunc(h.Delete))))
	mux.Handle("GET /biz/v1/files/{id}/url", authMW(read(http.HandlerFunc(h.OpenURL))))
	mux.Handle("POST /biz/v1/files/{id}/restore", authMW(del(http.HandlerFunc(h.Restore))))
}

// NewRouter 注册 B 端文件路由并挂接鉴权与权限中间件（测试用）。
func NewRouter(h *rest.Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) http.Handler {
	mux := http.NewServeMux()
	Register(mux, h, authMW, perm)
	return mux
}
