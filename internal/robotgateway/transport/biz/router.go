package biz

import (
	"net/http"

	"github.com/admin-frame/admin-frame/internal/robotgateway/transport/rest"
	pkghttpx "github.com/admin-frame/admin-frame/pkg/httpx"
)

func Register(mux *http.ServeMux, handler *rest.Handler, authMW func(http.Handler) http.Handler) {
	if mux == nil || handler == nil {
		return
	}
	if authMW == nil {
		authMW = func(next http.Handler) http.Handler { return next }
	}
	secure := func(next http.Handler) http.Handler { return pkghttpx.NoStoreMiddleware(authMW(next)) }
	mux.Handle("POST /biz/v1/robots/token", secure(http.HandlerFunc(handler.Issue)))
}
