// Package biz 注册机器人网关 B 端 HTTP 路由。
package biz

import (
	"net/http"

	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/rest"
	pkghttpx "github.com/admin-frame/admin-frame/pkg/httpx"
)

// Register 挂载令牌签发、吊销与能力查询路由并套用鉴权与 no-store 中间件。
func Register(mux *http.ServeMux, handler *rest.Handler, authMW func(http.Handler) http.Handler) {
	if mux == nil || handler == nil {
		return
	}
	if authMW == nil {
		authMW = func(next http.Handler) http.Handler { return next }
	}
	secure := func(next http.Handler) http.Handler { return pkghttpx.NoStoreMiddleware(authMW(next)) }
	mux.Handle("POST /biz/v1/robots/token", secure(http.HandlerFunc(handler.Issue)))
	mux.Handle("POST /biz/v1/robots/tokens/{jti}/revoke", secure(http.HandlerFunc(handler.Revoke)))
	mux.Handle("GET /biz/v1/robots/{robot_id}/capabilities", secure(http.HandlerFunc(handler.Capabilities)))
}
