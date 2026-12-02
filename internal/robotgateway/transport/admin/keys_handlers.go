package admin

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
	"github.com/admin-frame/admin-frame/internal/shared/auth"
)

// StageKeys 处理 POST /admin/v1/robots/{robot_id}/keys。
func (h *Handler) StageKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	var body stageKeysRequest
	if err := decodeJSON(w, r, &body); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	set, err := h.keys.Stage(r.Context(), r.PathValue("robot_id"), body.Version, body.JWKS)
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	// 只记录版本与 kid 数量，不记录 JWKS 本体（虽为公钥，仍避免大字段入审计）。
	if err := h.emit(r, ActionKeysStage, set.RobotID, map[string]string{
		"version":   set.Version,
		"key_count": strconv.Itoa(len(set.JWKS)),
	}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	// 状态从库里的真实值回读，不硬编码 provisioning：首版密钥预置即激活，
	// 若响应仍写 provisioning，调用方会以为「还需激活」而重复预置或手工改库。
	status := domain.KeySetProvisioning
	if versions, vErr := h.keys.Versions(r.Context(), set.RobotID); vErr == nil {
		for _, version := range versions {
			if version.Version == set.Version {
				status = version.Status
				break
			}
		}
	}
	apiresp.JSON(w, http.StatusCreated, 0, "ok", keySetVersionResponse{
		RobotID: set.RobotID, Version: set.Version, Status: string(status), CreatedAt: set.UpdatedAt.UTC(),
	}, traceID)
}

// ListKeys 处理 GET /admin/v1/robots/{robot_id}/keys。
func (h *Handler) ListKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	versions, err := h.keys.Versions(r.Context(), r.PathValue("robot_id"))
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]keySetVersionResponse, 0, len(versions))
	for _, v := range versions {
		items = append(items, keySetVersionResponse{
			RobotID: v.RobotID, Version: v.Version, Status: string(v.Status), CreatedAt: v.CreatedAt.UTC(),
		})
	}
	apiresp.OK(w, map[string]any{"items": items, "total": len(items)}, traceID)
}

// RevokeKeys 处理 DELETE /admin/v1/robots/{robot_id}/keys。
//
// 顺序固定为「库侧吊销 → 审计 → 隧道下发」：库侧吊销是权威结果，设备下发
// 可能因设备离线失败，此时不能在库里回滚（设备下次上线仍必须拿到吊销结论）。
// 因此下发结果通过响应字段与审计属性暴露，而不是把整条请求判为失败——否则
// 调用方会以为没吊销成功而重复重试。
func (h *Handler) RevokeKeys(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	robotID := strings.TrimSpace(r.PathValue("robot_id"))
	if err := h.keys.RevokeAll(r.Context(), robotID); err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	dispatch := h.dispatchKeys(r.Context(), robotID, true)
	if err := h.emit(r, ActionKeysRevoke, robotID, map[string]string{"scope": "all", "tunnel_dispatch": dispatch}); err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	apiresp.OK(w, revokeKeysResponse{RobotID: robotID, Status: "revoked", TunnelDispatch: dispatch}, traceID)
}

type revokeKeysResponse struct {
	RobotID string `json:"robot_id"`
	Status  string `json:"status"`
	// TunnelDispatch 取值：sent / unconfigured / offline / failed。
	TunnelDispatch string `json:"tunnel_dispatch"`
}

// sessionUnavailable 由隧道客户端错误实现，管理面据此判断「设备离线」，
// 不必依赖具体客户端包的类型。
type sessionUnavailable interface {
	SessionUnavailable() bool
}

func isSessionUnavailable(err error) bool {
	var target sessionUnavailable
	return errors.As(err, &target) && target.SessionUnavailable()
}

// dispatchKeys 执行隧道下发并返回结果分类。
func (h *Handler) dispatchKeys(ctx context.Context, robotID string, revoke bool) string {
	if h.tunnel == nil {
		return "unconfigured"
	}
	var err error
	if revoke {
		err = h.tunnel.RevokeKeys(ctx, robotID)
	} else {
		err = h.tunnel.ProvisionKeys(ctx, robotID)
	}
	if err == nil {
		return "sent"
	}
	if errors.Is(err, app.ErrSessionUnavailable) || isSessionUnavailable(err) {
		// 设备离线属于正常业务状态：库侧已吊销，等设备上线重新登录时按库状态生效。
		return "offline"
	}
	slog.ErrorContext(ctx, "robotgateway keys dispatch failed", "robot_id", robotID, "revoke", revoke, "error", err)
	return "failed"
}

// emit 写一条 A 端审计事件。
func (h *Handler) emit(r *http.Request, action, robotID string, attrs map[string]string) error {
	traceID := apiresp.TraceIDFromContext(r.Context())
	principal, ok := auth.FromContext(r.Context())
	if !ok || strings.TrimSpace(principal.SubjectID) == "" {
		return apperr.Unauthorized("authentication required")
	}
	eventID, err := h.ids.NextString()
	if err != nil {
		return apperr.Internal("audit unavailable", err)
	}
	event := audit.Event{
		EventID:      eventID,
		Action:       action,
		ActorID:      principal.SubjectID,
		ActorType:    "user",
		Channel:      string(principal.Channel),
		MerchantID:   principal.MerchantID,
		ResourceType: "robot",
		ResourceID:   robotID,
		Outcome:      audit.OutcomeSuccess,
		OccurredAt:   h.now().UTC(),
		TraceID:      traceID,
		Service:      h.service,
		Attrs:        attrs,
	}
	if err := h.audit.Emit(r.Context(), event); err != nil {
		return apperr.Internal("audit unavailable", err)
	}
	return nil
}
