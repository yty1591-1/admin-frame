// Package c 提供 C 端文件中心路由（/c/v1/files*）。
//
// 字段最小化与类别收紧在 rest.Handler 内按 channel=c 落实；
// 写操作强制 Idempotency-Key（API-11），与全局幂等中间件配合。
package c

import (
	"net/http"
	"strings"

	"github.com/admin-frame/admin-frame/internal/filestore/transport/rest"
	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// Register 把 C 端文件中心路由挂到 mux。
func Register(mux *http.ServeMux, h *rest.Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) {
	read := perm(string(iam.PermStorageObjectRead))
	write := perm(string(iam.PermStorageObjectWrite))
	del := perm(string(iam.PermStorageObjectDelete))

	mux.Handle("GET /c/v1/files", authMW(read(http.HandlerFunc(h.List))))
	mux.Handle("POST /c/v1/files/tickets", authMW(write(idempotent(http.HandlerFunc(h.CreateTicket)))))
	mux.Handle("POST /c/v1/files/tickets/{id}/complete", authMW(write(http.HandlerFunc(h.Complete))))
	mux.Handle("DELETE /c/v1/files/tickets/{id}", authMW(write(http.HandlerFunc(h.Abort))))
	mux.Handle("GET /c/v1/files/{id}", authMW(read(http.HandlerFunc(h.Get))))
	mux.Handle("DELETE /c/v1/files/{id}", authMW(del(http.HandlerFunc(h.Delete))))
	mux.Handle("GET /c/v1/files/{id}/url", authMW(read(http.HandlerFunc(h.OpenURL))))
	mux.Handle("POST /c/v1/files/{id}/restore", authMW(del(http.HandlerFunc(h.Restore))))
}

// NewRouter 注册 C 端文件路由并挂接鉴权与权限中间件（测试用）。
func NewRouter(h *rest.Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) http.Handler {
	mux := http.NewServeMux()
	Register(mux, h, authMW, perm)
	return mux
}

// idempotent 强制写操作携带 Idempotency-Key。
//
// 全局 pipeline 在配置启用时负责真正的去重与响应回放；本中间件只负责
// 拒绝缺少幂等键的写入，避免「配置未强制」导致移动端重试产生多份预占。
func idempotent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.TrimSpace(r.Header.Get("Idempotency-Key")) == "" {
			apiresp.FromError(w, apperr.BadRequest("Idempotency-Key header is required"),
				apiresp.TraceIDFromContext(r.Context()))
			return
		}
		next.ServeHTTP(w, r)
	})
}
