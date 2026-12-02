package tunnel

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

// Subscribe 订阅设备只读话题并等待设备确认。
func (s *Server) Subscribe(ctx context.Context, robotID, topic string, throttleMs int) error {
	sc, err := s.prepareRequest(robotID, domain.ScopeStateSubscribe)
	if err != nil {
		return err
	}
	if !s.sessions.HasReadTopic(robotID, topic) {
		// 清单外的话题设备必回 not_found；平台侧先拒可以让调用方立刻拿到
		// 「名字不在清单」而不是「权限不足/资源不存在」的模糊结论。
		return fmt.Errorf("%w: topic %s not in capability manifest", app.ErrResourceNotFound, topic)
	}
	id := s.nextRequestID(robotID)
	frame, err := protocol.EncodeSubscribe(id, topic, throttleMs)
	if err != nil {
		return err
	}
	if err := s.exchange(ctx, sc, id, "subscribe", frame); err != nil {
		return err
	}
	s.markSubscribed(robotID, topic)
	return nil
}

// Unsubscribe 退订并等待设备确认；未订阅过也会真实下发，由设备给出最终结论。
func (s *Server) Unsubscribe(ctx context.Context, robotID, topic string) error {
	sc, err := s.prepareRequest(robotID, domain.ScopeStateSubscribe)
	if err != nil {
		return err
	}
	id := s.nextRequestID(robotID)
	frame, err := protocol.EncodeUnsubscribe(id, topic)
	if err != nil {
		return err
	}
	if err := s.exchange(ctx, sc, id, "unsubscribe", frame); err != nil {
		return err
	}
	s.unmarkSubscribed(robotID, topic)
	return nil
}

// Publish 向设备写话题发布消息（运动指令等）。
func (s *Server) Publish(ctx context.Context, robotID, topic string, msg json.RawMessage) error {
	sc, err := s.prepareResource(robotID, topic)
	if err != nil {
		return err
	}
	id := s.nextRequestID(robotID)
	frame, err := protocol.EncodePublish(id, topic, msg)
	if err != nil {
		return err
	}
	return s.exchange(ctx, sc, id, "publish", frame)
}

// CallService 调用设备白名单服务。
func (s *Server) CallService(ctx context.Context, robotID, service string, args json.RawMessage) error {
	sc, err := s.prepareResource(robotID, service)
	if err != nil {
		return err
	}
	id := s.nextRequestID(robotID)
	frame, err := protocol.EncodeCallService(id, service, args)
	if err != nil {
		return err
	}
	return s.exchange(ctx, sc, id, "call_service", frame)
}

// Telemetry 返回该设备在本副本的遥测最新值；second 为 false 表示本副本无该设备会话。
//
// 必须区分「无会话」与「无数据」：查错副本时返回空数组会让调用方误判成
// 「设备没有这些话题」（ADR-0022 决策 3）。
func (s *Server) Telemetry(robotID string, topics []string) ([]app.TelemetrySample, bool) {
	if s == nil {
		return nil, false
	}
	if _, ok := s.sessions.Snapshot(robotID); !ok {
		return nil, false
	}
	reader, ok := s.telemetry.(app.TelemetryReader)
	if !ok {
		// 注入了非进程内实现（如外置存储）时，本副本没有可读快照。
		return nil, true
	}
	return reader.Snapshot(robotID, topics), true
}

// Subscriptions 返回本副本记录的设备订阅话题，按登记顺序去重。
func (s *Server) Subscriptions(robotID string) []string {
	return s.subscriptionTopics(robotID)
}

// prepareRequest 要求会话在线、密钥就绪且持有指定能力位。
func (s *Server) prepareRequest(robotID string, scope domain.Scope) (*sessionConn, error) {
	sc, err := s.readySession(robotID)
	if err != nil {
		return nil, err
	}
	if !s.sessions.HasScope(robotID, scope) {
		return nil, fmt.Errorf("%w: missing %s", app.ErrScopeDenied, scope)
	}
	return sc, nil
}

// prepareResource 按资源名推导能力位并校验（契约 §7.1 判定链第 ②③ 步）。
func (s *Server) prepareResource(robotID, resource string) (*sessionConn, error) {
	sc, err := s.readySession(robotID)
	if err != nil {
		return nil, err
	}
	state, err := s.sessions.Capability(robotID)
	if err != nil {
		return nil, err
	}
	scopes := make([]domain.Scope, 0, len(state.Scopes))
	for _, name := range state.Scopes {
		scopes = append(scopes, domain.Scope(name))
	}
	if err := domain.AuthorizeResource(resource, domain.EntryPointTunnel, scopes); err != nil {
		if errors.Is(err, domain.ErrResourceNotFound) {
			return nil, fmt.Errorf("%w: %s", app.ErrResourceNotFound, resource)
		}
		return nil, fmt.Errorf("%w: %s", app.ErrScopeDenied, resource)
	}
	return sc, nil
}

func (s *Server) readySession(robotID string) (*sessionConn, error) {
	sc, ok := s.lookup(robotID)
	if !ok {
		return nil, app.ErrSessionUnavailable
	}
	if _, err := s.sessions.Ready(robotID); err != nil {
		return nil, err
	}
	return sc, nil
}

// exchange 写帧并等待同 id 的 status 应答。
func (s *Server) exchange(ctx context.Context, sc *sessionConn, id, op string, frame []byte) error {
	ch := make(chan protocol.Status, 1)
	s.pendingMu.Lock()
	s.pending[id] = ch
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
	}()

	if err := s.writeFrame(sc, frame); err != nil {
		return err
	}
	timer := time.NewTimer(s.requestTimeout)
	defer timer.Stop()
	select {
	case status := <-ch:
		if !status.Succeeded() {
			return &app.DeviceRejectError{Op: op, Code: status.Code, Message: status.Msg}
		}
		return nil
	case <-timer.C:
		return fmt.Errorf("%w: %s (id=%s)", app.ErrDeviceTimeout, op, id)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// resolvePending 把应答交给等待方；没有等待方说明是超时后迟到的应答。
func (s *Server) resolvePending(status protocol.Status) bool {
	s.pendingMu.Lock()
	ch, ok := s.pending[status.ID]
	if ok {
		delete(s.pending, status.ID)
	}
	s.pendingMu.Unlock()
	if !ok {
		return false
	}
	select {
	case ch <- status:
	default:
	}
	return true
}

func (s *Server) nextRequestID(robotID string) string {
	return robotID + "-" + strconv.FormatInt(s.reqSeq.Add(1), 10)
}

// handleTelemetry 处理设备推送的遥测帧。
//
// 丢弃必须分类计数：`unsubscribed` 与 `no_session` 混在一起会让
// 「订阅了但没数据」无法与「压根没订阅」区分（ADR-0022 决策 5）。
func (s *Server) handleTelemetry(sc *sessionConn, payload []byte) {
	telemetry, err := protocol.ParseTelemetry(payload)
	if err != nil {
		s.observeTelemetryDropped("malformed")
		return
	}
	if _, ok := s.sessions.Snapshot(sc.robotID); !ok {
		s.observeTelemetryDropped("no_session")
		return
	}
	if !s.isSubscribed(sc.robotID, telemetry.Topic) {
		s.observeTelemetryDropped("unsubscribed")
		return
	}
	if s.telemetry == nil {
		s.observeTelemetryDropped("no_session")
		return
	}
	s.telemetry.Publish(sc.robotID, telemetry.Topic, telemetry.Msg, time.Now().UTC())
	s.observeTelemetry(telemetry.Topic)
}

func (s *Server) markSubscribed(robotID, topic string) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	if s.subs[robotID] == nil {
		s.subs[robotID] = make(map[string]struct{})
	}
	s.subs[robotID][topic] = struct{}{}
}

func (s *Server) unmarkSubscribed(robotID, topic string) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	if topics, ok := s.subs[robotID]; ok {
		delete(topics, topic)
		if len(topics) == 0 {
			delete(s.subs, robotID)
		}
	}
}

func (s *Server) isSubscribed(robotID, topic string) bool {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	_, ok := s.subs[robotID][topic]
	return ok
}

func (s *Server) subscriptionTopics(robotID string) []string {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	topics := s.subs[robotID]
	out := make([]string, 0, len(topics))
	for topic := range topics {
		out = append(out, topic)
	}
	return out
}

// clearSubscriptions 在会话结束时清空订阅登记：新连接是全新会话，
// 旧订阅不会自动恢复（契约 §5.5）。
func (s *Server) clearSubscriptions(robotID string) {
	s.subsMu.Lock()
	defer s.subsMu.Unlock()
	delete(s.subs, robotID)
}
