package tunnel

import (
	"context"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

func (s *Server) track(ctx context.Context, sc *sessionConn) error {
	s.mu.Lock()
	old := s.conns[sc.robotID]
	s.conns[sc.robotID] = sc
	s.clearSubscriptions(sc.robotID)
	s.sessions.Connected(sc.robotID)
	generation, err := s.registerAffinity(ctx, sc.robotID)
	sc.generation = generation
	s.mu.Unlock()
	if old != nil && old != sc {
		_ = old.conn.Close()
	}
	return err
}

func (s *Server) untrack(sc *sessionConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if current, ok := s.conns[sc.robotID]; ok && current == sc {
		delete(s.conns, sc.robotID)
		s.clearSubscriptions(sc.robotID)
		s.sessions.Disconnected(sc.robotID)
	}
}

func (s *Server) lookup(robotID string) (*sessionConn, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sc, ok := s.conns[robotID]
	return sc, ok
}

func (s *Server) metricsSnapshot() Metrics {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.metrics
}

func (s *Server) observeHello(hello protocol.Hello) {
	if metrics := s.metricsSnapshot(); metrics != nil {
		profile := hello.ROSProfile
		if !hello.ProfileKnown {
			profile = "unknown"
		}
		metrics.ObserveHello(hello.FirmwareKnown, profile)
	}
}

func (s *Server) observeManifest(result string) {
	if metrics := s.metricsSnapshot(); metrics != nil {
		metrics.ObserveManifest(result)
	}
}

func (s *Server) observeTelemetry(topic string) {
	if metrics := s.metricsSnapshot(); metrics != nil {
		metrics.ObserveTelemetry(topic)
	}
}

func (s *Server) observeTelemetryDropped(reason string) {
	if metrics := s.metricsSnapshot(); metrics != nil {
		metrics.ObserveTelemetryDropped(reason)
	}
}

// affinityRegisterTimeout 是登录时登记会话位置的上限。
//
// 注册只是让平台能主动调过来，不该让设备为平台的路由表付延迟；
// 超时后照常完成登录，由心跳续期重试落库。
const affinityRegisterTimeout = 500 * time.Millisecond

// Route 返回设备所在副本（集群视图），供内部 API 的两跳路由使用。
func (s *Server) Route(ctx context.Context, robotID string) (app.Routing, error) {
	if s.affinity == nil {
		return app.Routing{}, app.ErrAffinityUnavailable
	}
	return s.affinity.Lookup(ctx, robotID)
}

// PodName 返回本副本 pod 名；未装配亲和时为空。
func (s *Server) PodName() string {
	return s.affinity.PodName()
}

// registerAffinity 登记设备当前连接，返回本次连接的令牌。
func (s *Server) registerAffinity(ctx context.Context, robotID string) (int64, error) {
	if s.affinity == nil {
		return 0, nil
	}
	regCtx, cancel := context.WithTimeout(ctx, affinityRegisterTimeout)
	defer cancel()
	return s.affinity.Register(regCtx, robotID)
}

// dropAffinity 删除会话位置登记。
//
// 用脱离取消的上下文：连接关闭时传入的 ctx 往往已被取消，直接复用会让
// 删除请求立刻失败，留下一条要等 60s TTL 才失效的记录。
func (s *Server) dropAffinity(ctx context.Context, robotID string, generation int64) {
	if s.affinity == nil || generation == 0 {
		return
	}
	dropCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if err := s.affinity.Unregister(dropCtx, robotID, generation); err != nil {
		s.logger.WarnContext(dropCtx, "tunnel session affinity unregister failed",
			"robot_id", robotID, "error", err)
	}
}

// renewAffinity 心跳续期；失败只记 debug，过期会由路由侧体现为不可达。
func (s *Server) renewAffinity(ctx context.Context, robotID string, generation int64) {
	if s.affinity == nil || generation == 0 {
		return
	}
	renewCtx, cancel := context.WithTimeout(ctx, affinityRegisterTimeout)
	defer cancel()
	if err := s.affinity.RenewGeneration(renewCtx, robotID, generation); err != nil {
		s.observeAffinityWriteFailure()
		s.logger.WarnContext(ctx, "tunnel session affinity renew failed",
			"robot_id", robotID, "error", err)
	}
}

func (s *Server) observeAffinityWriteFailure() {
	if metrics := s.metricsSnapshot(); metrics != nil {
		metrics.ObserveAffinityWriteFailure()
	}
}

func (s *Server) observePing() {
	if metrics := s.metricsSnapshot(); metrics != nil {
		metrics.ObservePing()
	}
}

func (s *Server) observeOp(op, result string) {
	if metrics := s.metricsSnapshot(); metrics != nil {
		metrics.ObserveInboundOp(op, result)
	}
}
