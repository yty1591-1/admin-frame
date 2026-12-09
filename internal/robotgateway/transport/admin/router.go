// Package admin 提供机器人网关 A 端路由（/admin/v1/robots/*）。
//
// 读写权限点分离：查看设备用 robot:device:read，登记与启停用 robot:device:write；
// 公钥查看用 robot:keys:read，预置与吊销用 robot:keys:write。
// 公钥写操作单独成组，因为它们会直接改变该设备后续全部 WS 鉴权的成败。
package admin

import (
	"net/http"

	"github.com/admin-frame/admin-frame/internal/iam"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// Register 把机器人网关管理路由挂到 mux。
func Register(mux *http.ServeMux, h *Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) {
	if mux == nil || h == nil {
		return
	}
	if authMW == nil {
		authMW = func(next http.Handler) http.Handler { return next }
	}
	if perm == nil {
		perm = func(string) func(http.Handler) http.Handler {
			return func(next http.Handler) http.Handler { return next }
		}
	}
	deviceRead := perm(string(iam.PermRobotDeviceRead))
	deviceWrite := perm(string(iam.PermRobotDeviceWrite))
	keysRead := perm(string(iam.PermRobotKeysRead))
	keysWrite := perm(string(iam.PermRobotKeysWrite))
	controlRead := perm(string(iam.PermRobotControlRead))
	controlOperate := perm(string(iam.PermRobotControlOperate))
	controlMotion := perm(string(iam.PermRobotControlMotion))

	mux.Handle("GET /admin/v1/robots/models", authMW(deviceRead(http.HandlerFunc(h.ListModels))))
	mux.Handle("GET /admin/v1/robots/devices", authMW(deviceRead(http.HandlerFunc(h.List))))
	mux.Handle("POST /admin/v1/robots/devices", authMW(deviceWrite(http.HandlerFunc(h.Register))))
	mux.Handle("GET /admin/v1/robots/devices/{robot_id}", authMW(deviceRead(http.HandlerFunc(h.Get))))
	// 启停走 POST 动作而非 PATCH：它是有审计语义的状态迁移，不是字段编辑。
	mux.Handle("POST /admin/v1/robots/devices/{robot_id}/status", authMW(deviceWrite(http.HandlerFunc(h.SetStatus))))
	mux.Handle("POST /admin/v1/robots/devices/{robot_id}/install-links", authMW(deviceWrite(http.HandlerFunc(h.CreateInstallLink))))
	mux.Handle("GET /admin/v1/robots/devices/{robot_id}/install-status", authMW(deviceRead(http.HandlerFunc(h.GetInstallStatus))))

	// 公钥挂在设备实体之下（/devices/{robot_id}/keys），而不是 /robots/{robot_id}/keys：
	// 后者会与 /robots/devices/{robot_id} 在 /robots/devices/keys 上产生模式歧义，
	// Go 1.22 ServeMux 对此直接 panic。语义上公钥本就属于某台具体设备。
	mux.Handle("GET /admin/v1/robots/devices/{robot_id}/keys", authMW(keysRead(http.HandlerFunc(h.ListKeys))))
	mux.Handle("POST /admin/v1/robots/devices/{robot_id}/keys", authMW(keysWrite(http.HandlerFunc(h.StageKeys))))
	// 全量吊销用 DELETE：它是集合级操作，不分版本。
	mux.Handle("DELETE /admin/v1/robots/devices/{robot_id}/keys", authMW(keysWrite(http.HandlerFunc(h.RevokeKeys))))

	// 版本台账只读（GA-10）：仅装配了台账仓储时注册，避免路由指向 nil 依赖。
	// 复用 robot:device:read：版本是设备属性，单独开一条权限码会让「看设备」
	// 与「看设备版本」的授权不一致。
	if h.versions != nil {
		mux.Handle("GET /admin/v1/robots/devices/{robot_id}/version", authMW(deviceRead(http.HandlerFunc(h.GetVersion))))
		mux.Handle("GET /admin/v1/robots/versions", authMW(deviceRead(http.HandlerFunc(h.ListVersions))))
		mux.Handle("GET /admin/v1/robots/versions/summary", authMW(deviceRead(http.HandlerFunc(h.VersionSummary))))
	}
	mux.Handle("GET /admin/v1/robots/{robot_id}/control/session", authMW(controlRead(http.HandlerFunc(h.ControlSession))))
	mux.Handle("GET /admin/v1/robots/{robot_id}/control/telemetry", authMW(controlRead(http.HandlerFunc(h.ControlTelemetry))))
	mux.Handle("DELETE /admin/v1/robots/{robot_id}/control/telemetry", authMW(controlRead(http.HandlerFunc(h.ReleaseControlTelemetry))))
	mux.Handle("GET /admin/v1/robots/{robot_id}/control/actions", authMW(controlRead(http.HandlerFunc(h.ListControlActions))))
	mux.Handle("POST /admin/v1/robots/{robot_id}/control/actions", authMW(controlOperate(http.HandlerFunc(h.ControlAction))))
	mux.Handle("GET /admin/v1/robots/{robot_id}/control/stream", authMW(controlMotion(http.HandlerFunc(h.ControlStream))))
}

// NewRouter 注册路由并挂接中间件（测试用）。
func NewRouter(h *Handler, authMW func(http.Handler) http.Handler, perm auth.PermissionMiddleware) http.Handler {
	mux := http.NewServeMux()
	Register(mux, h, authMW, perm)
	return mux
}
