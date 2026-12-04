package internalapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// handleDisconnect 处理 POST /internal/v1/robots/{robot_id}/session:disconnect。
func (r *router) handleDisconnect(w http.ResponseWriter, req *http.Request) {
	robotID, ok := robotIDFrom(req, w, apiresp.TraceIDFromContext(req.Context()))
	if !ok {
		return
	}
	var result string
	r.runIdempotent(w, req, func() error {
		var err error
		result, err = r.tunnel.DisconnectSession(req.Context(), robotID)
		return err
	}, func(traceID string) {
		// 幂等回放时 result 为空：首次已成功，按 sent 回放即可。
		out := result
		if out == "" {
			out = "sent"
		}
		apiresp.OK(w, map[string]string{"robot_id": robotID, "result": out}, traceID)
	})
}

// handleRevoke 处理 POST /internal/v1/robots/{robot_id}/keys:revoke。
func (r *router) handleRevoke(w http.ResponseWriter, req *http.Request) {
	r.handleKeyAction(w, req, "revoked", r.tunnel.RevokeKeys)
}

// handleProvision 处理 POST /internal/v1/robots/{robot_id}/keys:provision。
func (r *router) handleProvision(w http.ResponseWriter, req *http.Request) {
	r.handleKeyAction(w, req, "provisioning", r.tunnel.ProvisionKeys)
}

func (r *router) handleKeyAction(w http.ResponseWriter, req *http.Request, state string, action func(context.Context, string) error) {
	robotID, ok := robotIDFrom(req, w, apiresp.TraceIDFromContext(req.Context()))
	if !ok {
		return
	}
	r.runIdempotent(w, req, func() error { return action(req.Context(), robotID) }, func(traceID string) {
		r.respondAction(w, robotID, state, traceID)
	})
}

// runIdempotent 包裹写操作：同键窗口内回放、处理中拒重、失败释放键。
func (r *router) runIdempotent(w http.ResponseWriter, req *http.Request, action func() error, reply func(traceID string)) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	key := strings.TrimSpace(req.Header.Get("Idempotency-Key"))
	if key != "" {
		switch r.idem.tryStart(key) {
		case idemReplay:
			reply(traceID)
			return
		case idemBusy:
			// 40900 在此同时表达「会话不可用」与「同键请求处理中」，
			// 调用方处置一致：不要重试，稍后按 GET /session 核对。
			apiresp.FromError(w, apperr.Conflict("duplicate request in progress"), traceID)
			return
		}
	}
	if err := action(); err != nil {
		if key != "" {
			r.idem.abandon(key)
		}
		r.respondError(w, err, traceID)
		return
	}
	if key != "" {
		r.idem.commit(key)
	}
	reply(traceID)
}

const maxInternalBodyBytes = 64 << 10

type subscribeRequest struct {
	Topic      string `json:"topic"`
	ThrottleMs int    `json:"throttle_ms"`
}

type subscriptionLeaseRequest struct {
	OwnerID    string `json:"owner_id"`
	Topic      string `json:"topic"`
	ThrottleMs int    `json:"throttle_ms"`
	TTLSeconds int    `json:"ttl_seconds"`
}

type publishRequest struct {
	Topic string          `json:"topic"`
	Msg   json.RawMessage `json:"msg"`
}

type callServiceRequest struct {
	Service string          `json:"service"`
	Args    json.RawMessage `json:"args"`
}

// handleSubscribe 处理 POST /internal/v1/robots/{robot_id}/subscriptions。
func (r *router) handleSubscribe(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body subscribeRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid subscribe body"), traceID)
		return
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" {
		apiresp.FromError(w, apperr.BadRequest("topic required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.subscriptionLeases.acquire(req.Context(), robotID, topic,
			serviceSubscriptionOwner(req.Header.Get(IdentityHeader)), body.ThrottleMs, 0)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "subscribed": true}, traceID)
	})
}

// handleUnsubscribe 处理 DELETE /internal/v1/robots/{robot_id}/subscriptions?topic=。
func (r *router) handleUnsubscribe(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	topic := strings.TrimSpace(req.URL.Query().Get("topic"))
	if topic == "" {
		apiresp.FromError(w, apperr.BadRequest("topic query required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.subscriptionLeases.release(req.Context(), robotID, topic,
			serviceSubscriptionOwner(req.Header.Get(IdentityHeader)))
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "subscribed": false}, traceID)
	})
}

// handleAcquireSubscription 以短租约订阅只读话题；同设备同话题多 owner 共用一条设备订阅。
func (r *router) handleAcquireSubscription(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body subscriptionLeaseRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid subscription lease body"), traceID)
		return
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" || !validLeaseOwner(body.OwnerID) || body.TTLSeconds < int(minSubscriptionLeaseTTL.Seconds()) || body.TTLSeconds > int(maxSubscriptionLeaseTTL.Seconds()) {
		apiresp.FromError(w, apperr.BadRequest("invalid subscription lease parameters"), traceID)
		return
	}
	throttleMs := body.ThrottleMs
	if throttleMs <= 0 {
		throttleMs = 500
	}
	r.runIdempotent(w, req, func() error {
		return r.subscriptionLeases.acquire(req.Context(), robotID, topic, body.OwnerID, throttleMs, time.Duration(body.TTLSeconds)*time.Second)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "active": true}, traceID)
	})
}

// handleReleaseSubscription 释放当前 owner 的话题租约；最后一个 owner 退出时才向设备退订。
func (r *router) handleReleaseSubscription(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body subscriptionLeaseRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid subscription lease body"), traceID)
		return
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" || !validLeaseOwner(body.OwnerID) {
		apiresp.FromError(w, apperr.BadRequest("invalid subscription lease parameters"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.subscriptionLeases.release(req.Context(), robotID, topic, body.OwnerID)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "active": false}, traceID)
	})
}

// handlePublish 处理 POST /internal/v1/robots/{robot_id}/publish。
func (r *router) handlePublish(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body publishRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid publish body"), traceID)
		return
	}
	topic := strings.TrimSpace(body.Topic)
	if topic == "" || len(body.Msg) == 0 {
		apiresp.FromError(w, apperr.BadRequest("topic and msg required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.tunnel.Publish(req.Context(), robotID, topic, body.Msg)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "topic": topic, "published": true}, traceID)
	})
}

// handleCallService 处理 POST /internal/v1/robots/{robot_id}/services:call。
func (r *router) handleCallService(w http.ResponseWriter, req *http.Request) {
	traceID := apiresp.TraceIDFromContext(req.Context())
	robotID, ok := robotIDFrom(req, w, traceID)
	if !ok {
		return
	}
	var body callServiceRequest
	if err := decodeBody(w, req, &body); err != nil {
		apiresp.FromError(w, apperr.BadRequest("invalid service call body"), traceID)
		return
	}
	service := strings.TrimSpace(body.Service)
	if service == "" {
		apiresp.FromError(w, apperr.BadRequest("service required"), traceID)
		return
	}
	r.runIdempotent(w, req, func() error {
		return r.tunnel.CallService(req.Context(), robotID, service, body.Args)
	}, func(traceID string) {
		apiresp.OK(w, map[string]any{"robot_id": robotID, "service": service, "called": true}, traceID)
	})
}

// decodeBody 解析请求体并限制大小。
func decodeBody(w http.ResponseWriter, req *http.Request, target any) error {
	req.Body = http.MaxBytesReader(w, req.Body, maxInternalBodyBytes)
	return json.NewDecoder(req.Body).Decode(target)
}

func (r *router) respondAction(w http.ResponseWriter, robotID, state, traceID string) {
	apiresp.OK(w, map[string]string{"robot_id": robotID, "keys": state}, traceID)
}
