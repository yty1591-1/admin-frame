package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

// handleManifest 装载能力清单并静默回 capability_ack（契约 §5.4 不等待回执）。
func (s *Server) handleManifest(ctx context.Context, sc *sessionConn, payload []byte) {
	manifest, err := protocol.ParseManifest(payload)
	if err != nil {
		s.observeManifest("rejected")
		msg := "capability manifest rejected"
		if errors.Is(err, protocol.ErrUnsupportedSchema) {
			msg = "capability schema unsupported"
		}
		s.logger.WarnContext(ctx, "tunnel capability manifest rejected", "robot_id", sc.robotID, "error", err)
		s.replyStatus(sc, protocol.StatusReply{Level: protocol.StatusError, Code: "unsupported_op", Msg: msg})
		return
	}
	grant, err := s.negotiator.Negotiate(ctx, sc.session, manifest)
	if err != nil {
		s.observeManifest("rejected")
		s.logger.ErrorContext(ctx, "tunnel capability negotiation failed", "robot_id", sc.robotID, "error", err)
		s.replyStatus(sc, protocol.StatusReply{Level: protocol.StatusError, Code: "internal", Msg: "capability negotiation failed"})
		return
	}
	frame, err := protocol.EncodeCapabilityAck(grant.Revision, grant.Names())
	if err != nil {
		s.logger.ErrorContext(ctx, "tunnel capability ack encode failed", "robot_id", sc.robotID, "error", err)
		return
	}
	if err := s.writeFrame(sc, frame); err != nil {
		return
	}
	result := "granted"
	if len(grant.Granted) == 0 {
		result = "empty"
	}
	s.observeManifest(result)
	if len(grant.Issues) > 0 {
		s.logger.WarnContext(ctx, "tunnel capability manifest issues", "robot_id", sc.robotID, "issues", strings.Join(grant.Issues, "; "))
	}
	s.logger.InfoContext(ctx, "tunnel capability granted", "robot_id", sc.robotID, "revision", grant.Revision, "scopes", len(grant.Granted))
}

// handlePing 回 pong；ts_ms 原样回填设备上报值（设备不校验该值）。
//
// 顺带续期会话位置登记：心跳是唯一稳定的周期性信号，断线检测本身由
// 读超时负责，续期只影响「平台能否找到这台设备」。
func (s *Server) handlePing(ctx context.Context, sc *sessionConn, payload []byte) {
	ping := protocol.ParsePing(payload)
	ts := time.Now().UnixMilli()
	if ping.TsMs != nil {
		ts = *ping.TsMs
	}
	frame, err := protocol.EncodePong(ts)
	if err != nil {
		return
	}
	if err := s.writeFrame(sc, frame); err != nil {
		return
	}
	s.observePing()
	s.renewAffinity(ctx, sc.robotID, sc.generation)
}

// handleKeysAck 处理 0.1.0 之前的 auth.keys.ack 回执（兼容窗口）。
func (s *Server) handleKeysAck(ctx context.Context, sc *sessionConn, keyVersion string, payload []byte) {
	var frame struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(payload, &frame); err != nil || strings.TrimSpace(frame.Version) != keyVersion {
		s.logger.WarnContext(ctx, "tunnel auth.keys.ack version mismatch", "robot_id", sc.robotID, "expected", keyVersion, "got", strings.TrimSpace(frame.Version))
		return
	}
	s.activateKeys(ctx, sc, keyVersion)
}

// handleStatus 处理设备业务应答。
//
// 0.1.0 的 auth.keys 成功回执是 `status{level:"info",data:{}}`（无 id），
// 因此把它当作激活信号；带 id 的 status 属于业务应答，控制面暂不消费。
func (s *Server) handleStatus(ctx context.Context, sc *sessionConn, keyVersion string, payload []byte) {
	status, err := protocol.ParseStatus(payload)
	if err != nil {
		s.rejectFrame(sc, protocol.ErrMalformedFrame)
		return
	}
	if status.ID != "" {
		// 带 id 的 status 是业务应答：交给等待方，迟到应答只记日志。
		if !s.resolvePending(status) {
			s.logger.DebugContext(ctx, "tunnel dropped late status", "robot_id", sc.robotID, "id", status.ID)
		}
		return
	}
	if status.Succeeded() && !sc.keysActivated.Load() {
		s.activateKeys(ctx, sc, keyVersion)
	}
}

func (s *Server) activateKeys(ctx context.Context, sc *sessionConn, keyVersion string) {
	if !sc.keysActivated.CompareAndSwap(false, true) {
		return
	}
	if err := s.provisioner.MarkProvisioned(ctx, sc.robotID, keyVersion); err != nil {
		sc.keysActivated.Store(false)
		s.logger.ErrorContext(ctx, "tunnel key activation failed", "robot_id", sc.robotID, "version", keyVersion, "error", err)
		return
	}
	s.logger.InfoContext(ctx, "tunnel keys activated", "robot_id", sc.robotID, "version", keyVersion)
}

// rejectFrame 按契约 §7.7 回格式错误，且不中断会话。
func (s *Server) rejectFrame(sc *sessionConn, err error) {
	msg := "malformed frame"
	if errors.Is(err, protocol.ErrMissingOp) {
		msg = "missing op"
	}
	s.observeOp("malformed", "rejected")
	s.replyStatus(sc, protocol.StatusReply{Level: protocol.StatusError, Code: "unsupported_op", Msg: msg})
}

func (s *Server) replyStatus(sc *sessionConn, reply protocol.StatusReply) {
	frame, err := protocol.EncodeStatusReply(reply)
	if err != nil {
		return
	}
	_ = s.writeFrame(sc, frame)
}
