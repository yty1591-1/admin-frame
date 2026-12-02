package internalapi

import (
	"errors"
	"net/http"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// respondError 把隧道侧错误映射到稳定业务码（ADR-0021 决策 5）。
func (r *router) respondError(w http.ResponseWriter, err error, traceID string) {
	switch {
	case errors.Is(err, app.ErrSessionUnavailable):
		apiresp.FromError(w, apperr.Conflict("robot tunnel session unavailable"), traceID)
	case errors.Is(err, app.ErrKeysNotReady):
		apiresp.FromError(w, apperr.Conflict("robot tunnel keys not ready"), traceID)
	case errors.Is(err, app.ErrProvisionDenied):
		apiresp.FromError(w, apperr.Conflict("robot tunnel provisioning denied"), traceID)
	case errors.Is(err, app.ErrScopeDenied):
		apiresp.FromError(w, apperr.Forbidden("device does not grant the required scope"), traceID)
	case errors.Is(err, app.ErrResourceNotFound):
		apiresp.FromError(w, apperr.NotFound("resource not in device capability manifest"), traceID)
	case errors.Is(err, app.ErrDeviceTimeout):
		// 超时不等于未执行：503 提示「结果未知」，调用方不得自动重发。
		apiresp.FromError(w, apperr.Unavailable("device response timeout; result unknown"), traceID)
	case isDeviceReject(err):
		apiresp.FromError(w, deviceRejectError(err), traceID)
	default:
		r.logger.Error("robot tunnel internal api action failed", "error", err, "trace_id", traceID)
		apiresp.FromError(w, apperr.Internal("robot tunnel internal error", err), traceID)
	}
}

// isDeviceReject 判断是否为设备业务拒绝。
func isDeviceReject(err error) bool {
	var reject *app.DeviceRejectError
	return errors.As(err, &reject)
}

// deviceRejectError 把设备失败码映射到稳定业务码（ADR-0021 §5 落地口径）。
func deviceRejectError(err error) error {
	var reject *app.DeviceRejectError
	if !errors.As(err, &reject) {
		return apperr.Internal("robot tunnel internal error", err)
	}
	message := reject.Op + " rejected by device: " + reject.Code
	switch reject.Code {
	case "deny_scope":
		return apperr.Forbidden(message)
	case "not_found":
		return apperr.NotFound(message)
	case "quota":
		return apperr.TooManyRequests(message)
	case "unauthenticated":
		return apperr.Unauthorized(message)
	default:
		// mode_locked / lease_invalid / unsupported_op / internal 统一按冲突处理：
		// 调用方处置都是「不要原样重试」。
		return apperr.Conflict(message)
	}
}
