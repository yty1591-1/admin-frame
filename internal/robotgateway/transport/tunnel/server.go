// Package tunnel 实现机器人设备 mTLS 隧道协议与会话握手。
package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/protocol"
)

const maxTunnelFrameBytes = 1 << 20

// errFrameTooLarge 表示单帧超过 1 MiB 上限。
//
// 超限直接断链而不是回 status 后继续：bufio 无法在超限后可靠丢弃
// 剩余字节，继续读会把残余数据当新帧解析（规划 DD-5 已登记偏差）。
var errFrameTooLarge = errors.New("robotgateway tunnel: frame too large")

// Metrics 是隧道协议层的可选计数器；传 nil 时全部静默。
//
// 用接口而不是直接依赖 observability 包：transport 层按分层规则
// 只依赖 app/domain，指标实现由进程装配层注入。
type Metrics interface {
	// ObserveHello 记录一次登录及其版本可识别性。
	ObserveHello(firmwareKnown bool, profile string)
	// ObserveManifest 记录一次清单装载结果（granted/empty/rejected）。
	ObserveManifest(result string)
	// ObservePing 记录一次心跳。
	ObservePing()
	// ObserveInboundOp 记录一次入站帧处置结果。
	ObserveInboundOp(op, result string)
	// ObserveTelemetry 记录一条已落缓存的遥测。
	ObserveTelemetry(topic string)
	// ObserveTelemetryDropped 记录一条被丢弃的遥测（按原因分类）。
	ObserveTelemetryDropped(reason string)
	// ObserveAffinityWriteFailure 记录一次注册表写入失败（ADR-0023 决策 6）。
	ObserveAffinityWriteFailure()
	// ObserveAffinityLookup 记录一次注册表路由查询结果（hit/miss/stale/error）。
	ObserveAffinityLookup(result string)
}

// Server 接受设备隧道连接并完成登录、密钥预置与能力授权握手。
type Server struct {
	tlsConfig    *tls.Config
	auth         *app.TunnelAuthenticator
	provisioner  *app.KeySetProvisioner
	sessions     *app.TunnelSessionRegistry
	negotiator   *app.CapabilityNegotiator
	ledger       *app.DeviceFirmwareLedger
	logger       *slog.Logger
	metrics      Metrics
	readTimeout  time.Duration
	writeTimeout time.Duration
	// requestTimeout 是等设备 status 应答的上限（ADR-0021 决策 4）。
	requestTimeout time.Duration
	// telemetry 是遥测落地实现，默认进程内最新值缓存（ADR-0022）。
	telemetry app.TelemetrySink
	// affinity 为空表示不做会话位置登记（单副本或未启用亲和的部署）。
	affinity *app.SessionAffinity

	mu    sync.RWMutex
	conns map[string]*sessionConn

	// pending 按请求 id 关联等待中的业务帧应答。
	pendingMu sync.Mutex
	pending   map[string]chan protocol.Status
	reqSeq    atomic.Int64

	// subs 记录本副本为该设备建立的订阅话题。
	subsMu sync.Mutex
	subs   map[string]map[string]struct{}
}

// sessionConn 是一条已登录的隧道连接，允许被其他 goroutine 写入。
type sessionConn struct {
	conn    net.Conn
	robotID string
	session app.TunnelSessionContext
	// keysActivated 保证同一会话内密钥只激活一次（重复回执幂等）。
	keysActivated atomic.Bool
	writeMu       sync.Mutex
	generation    int64
}

// Options 构造隧道 Server 的 TLS 与业务依赖。
type Options struct {
	TLSConfig     *tls.Config
	Authenticator *app.TunnelAuthenticator
	Provisioner   *app.KeySetProvisioner
	Sessions      *app.TunnelSessionRegistry
	// Negotiator 为空时使用「候选集全量下发」的默认策略（规划 DD-4）。
	Negotiator *app.CapabilityNegotiator
	// Ledger 为空时自动创建进程内台账。
	Ledger *app.DeviceFirmwareLedger
	// Logger 为空时使用 slog.Default()。
	Logger *slog.Logger
	// Metrics 可为空，为空时不上报指标。
	Metrics Metrics
	// Telemetry 为空时使用进程内最新值缓存（ADR-0022 默认实现）。
	Telemetry app.TelemetrySink
	// Affinity 为空表示不登记会话位置（单副本部署即可留空）。
	Affinity *app.SessionAffinity
	// RequestTimeout 覆盖等设备应答的上限（0 表示 5s）。
	RequestTimeout time.Duration
	ReadTimeout    time.Duration
	WriteTimeout   time.Duration
}

// NewServer 校验 mTLS 配置并构造隧道 Server。
func NewServer(opts Options) (*Server, error) {
	if opts.TLSConfig == nil || opts.TLSConfig.ClientAuth != tls.RequireAndVerifyClientCert || !certPoolNonEmpty(opts.TLSConfig.ClientCAs) || opts.Authenticator == nil || opts.Provisioner == nil || opts.Sessions == nil {
		return nil, errors.New("robotgateway tunnel requires verified mutual TLS and handlers")
	}
	cfg := opts.TLSConfig.Clone()
	cfg.MinVersion = tls.VersionTLS13
	negotiator := opts.Negotiator
	if negotiator == nil {
		defaultNegotiator, err := app.NewCapabilityNegotiator(opts.Sessions, app.ScopePolicy{})
		if err != nil {
			return nil, err
		}
		negotiator = defaultNegotiator
	}
	ledger := opts.Ledger
	if ledger == nil {
		ledger = app.NewDeviceFirmwareLedger()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	// 读超时必须覆盖多个心跳周期：设备默认每 15 s 发一次 ping，
	// 若按单周期设超时，空闲会话会在两个 ping 之间被平台自己踢掉。
	if opts.ReadTimeout <= 0 {
		opts.ReadTimeout = 75 * time.Second
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 10 * time.Second
	}
	if opts.RequestTimeout <= 0 {
		opts.RequestTimeout = 5 * time.Second
	}
	telemetry := opts.Telemetry
	cache, isCache := telemetry.(*app.TelemetryCache)
	if telemetry == nil {
		cache = app.NewTelemetryCache(0)
		telemetry = cache
		isCache = true
	}
	server := &Server{
		tlsConfig:      cfg,
		auth:           opts.Authenticator,
		provisioner:    opts.Provisioner,
		sessions:       opts.Sessions,
		negotiator:     negotiator,
		ledger:         ledger,
		logger:         logger,
		metrics:        opts.Metrics,
		readTimeout:    opts.ReadTimeout,
		writeTimeout:   opts.WriteTimeout,
		requestTimeout: opts.RequestTimeout,
		telemetry:      telemetry,
		affinity:       opts.Affinity,
		conns:          make(map[string]*sessionConn),
		pending:        make(map[string]chan protocol.Status),
		subs:           make(map[string]map[string]struct{}),
	}
	if isCache && cache != nil {
		// 缓存淘汰也属于丢弃，必须计数，否则「订阅了但没数据」无法归因。
		cache.SetEvictHook(func(_, _ string) { server.observeTelemetryDropped("cache_evicted") })
	}
	return server, nil
}

// SetMetrics 在装配完成后注入指标实现（进程启动顺序决定它晚于 NewServer）。
func (s *Server) SetMetrics(metrics Metrics) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.metrics = metrics
}

// Ledger 返回设备版本台账，供运维视图与灰度决策读取。
func (s *Server) Ledger() *app.DeviceFirmwareLedger {
	if s == nil {
		return nil
	}
	return s.ledger
}

// Session 返回设备的会话快照（内部 API 与运维排障用）。
func (s *Server) Session(robotID string) (app.SessionState, bool) {
	if s == nil {
		return app.SessionState{}, false
	}
	return s.sessions.Snapshot(robotID)
}

// Listen 同步绑定 mTLS 监听地址。
//
// 把绑定从 Serve 中拆出，是为了让进程在启动阶段就能 fail-fast：
// 地址占用、证书配置非法等错误必须在「进程宣告就绪」之前返回，
// 不能进到后台 accept 循环后再靠日志暴露（见 robot-tunnel-process-split-plan RT-02）。
func (s *Server) Listen(address string) (net.Listener, error) {
	if s == nil || s.tlsConfig == nil {
		return nil, errors.New("robotgateway tunnel: server is not initialized")
	}
	return tls.Listen("tcp", address, s.tlsConfig)
}

// Serve 在已绑定的 listener 上接受连接，直到 ctx 取消。
//
// ctx 取消时关闭 listener 并返回 nil（与 ListenAndServe 历史语义一致）；
// 其他 Accept 错误原样返回，由宿主决定是否退出进程。
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	if s == nil {
		return errors.New("robotgateway tunnel: server is not initialized")
	}
	if listener == nil {
		return errors.New("robotgateway tunnel: listener is required")
	}
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		go s.handle(ctx, conn)
	}
}

// ListenAndServe 是 Listen + Serve 的薄封装，保留既有调用方兼容。
func (s *Server) ListenAndServe(ctx context.Context, address string) error {
	listener, err := s.Listen(address)
	if err != nil {
		return err
	}
	return s.Serve(ctx, listener)
}

// RevokeKeys 由平台主动下发 auth.revoke_keys，清空设备信任密钥。
//
// 与入站同名帧的区别：设备发来的 auth.revoke_keys 不再触发任何吊销
// （契约 §6.7 规定方向是平台→设备），只回 unsupported_op。
func (s *Server) RevokeKeys(ctx context.Context, robotID string) error {
	sc, ok := s.lookup(robotID)
	if !ok {
		return app.ErrSessionUnavailable
	}
	frame, err := protocol.EncodeRevokeKeys()
	if err != nil {
		return err
	}
	// 先写帧再改状态：设备侧清空信任是止损点，落库失败也不能让它继续用旧密钥。
	if err := s.writeFrame(sc, frame); err != nil {
		return err
	}
	if err := s.provisioner.RevokeTrust(ctx, robotID); err != nil {
		return err
	}
	sc.keysActivated.Store(false)
	if err := s.sessions.KeysReset(robotID); err != nil {
		return err
	}
	s.logger.WarnContext(ctx, "tunnel keys revoked by platform", "robot_id", robotID)
	return nil
}

// ProvisionKeys 重新向在线会话下发 auth.keys（吊销后的恢复路径）。
func (s *Server) ProvisionKeys(ctx context.Context, robotID string) error {
	sc, ok := s.lookup(robotID)
	if !ok {
		return app.ErrSessionUnavailable
	}
	_, frame, err := s.provisioner.FrameForAuthenticatedSession(ctx, sc.session)
	if err != nil {
		return err
	}
	sc.keysActivated.Store(false)
	if err := s.sessions.KeysReset(robotID); err != nil {
		return err
	}
	return s.writeRaw(sc, frame)
}

func (s *Server) handle(ctx context.Context, raw net.Conn) {
	defer func() { _ = raw.Close() }()
	conn, ok := raw.(*tls.Conn)
	if !ok {
		return
	}
	_ = conn.SetDeadline(time.Now().Add(s.readTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		return
	}
	state := conn.ConnectionState()
	if len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
		return
	}
	reader := bufio.NewReaderSize(conn, 4096)
	_ = conn.SetDeadline(time.Now().Add(s.readTimeout))
	line, err := readFrame(reader)
	if err != nil {
		return
	}
	hello, err := protocol.ParseHello(line)
	if err != nil {
		_ = s.writeJSON(conn, loginAck(false, ""))
		return
	}
	session, err := s.auth.AuthenticateCertificate(ctx, state.PeerCertificates[0], hello.RobotID)
	if err != nil {
		_ = s.writeJSON(conn, loginAck(false, hello.RobotID))
		return
	}
	sc := &sessionConn{
		conn:    conn,
		robotID: session.RobotID,
		session: app.TunnelSessionContext{RobotID: session.RobotID, Fingerprint: session.Fingerprint, TenantID: session.TenantID},
	}
	// 同设备在本副本只保留一个连接。替换和本地状态初始化在同一锁内，
	// 旧连接退出时不得清理新连接的授权、订阅或会话状态。
	registerErr := s.track(ctx, sc)
	defer s.untrack(sc)

	// 注册会话位置：写失败不阻断登录（ADR-0023 决策 6）。
	// token 与本地连接替换一起登记，避免旧连接的迟到登记覆盖新连接。
	if registerErr != nil {
		s.logger.WarnContext(ctx, "tunnel session affinity register failed",
			"robot_id", session.RobotID, "error", registerErr)
		s.observeAffinityWriteFailure()
	}
	defer s.dropAffinity(ctx, session.RobotID, sc.generation)

	s.recordHello(ctx, hello)
	_ = s.sessions.HelloRecorded(session.RobotID, helloInfo(hello))
	s.observeHello(hello)
	if err := s.writeJSON(conn, loginAck(true, session.RobotID)); err != nil {
		return
	}

	version, keyFrame, err := s.provisioner.FrameForAuthenticatedSession(ctx, sc.session)
	if err != nil || s.writeRaw(sc, keyFrame) != nil {
		// 无可用公钥集时主动断开：设备在 fail-closed 下本就无法验签，
		// 保持连接只会让平台误判设备在线且可控。
		return
	}
	s.serveSession(ctx, sc, reader, version)
}

// serveSession 处理登录后的全部入站帧，直到读写失败或对端关闭。
func (s *Server) serveSession(ctx context.Context, sc *sessionConn, reader *bufio.Reader, keyVersion string) {
	for {
		// 每帧滑动续期：读超时用于识别「链路已死」，不是会话总时长上限。
		_ = sc.conn.SetDeadline(time.Now().Add(s.readTimeout))
		line, err := readFrame(reader)
		if err != nil {
			return
		}
		env, err := protocol.ParseEnvelope(line)
		if err != nil {
			s.rejectFrame(sc, err)
			continue
		}
		switch env.Op {
		case "capability_manifest":
			s.handleManifest(ctx, sc, env.Payload)
		case "ping":
			s.handlePing(ctx, sc, env.Payload)
		case "auth.keys.ack":
			s.handleKeysAck(ctx, sc, keyVersion, env.Payload)
		case "status":
			s.handleStatus(ctx, sc, keyVersion, env.Payload)
		case "publish":
			s.handleTelemetry(sc, env.Payload)
		case "auth.revoke_keys":
			// 契约 §6.7：吊销方向是平台→设备。设备发来的同名帧不再被
			// 当作授权吊销，否则设备可以单方面清空平台信任密钥。
			s.logger.WarnContext(ctx, "tunnel received device-initiated auth.revoke_keys", "robot_id", sc.robotID)
			s.observeOp(env.Op, "rejected")
			s.replyStatus(sc, protocol.StatusReply{
				Level: protocol.StatusError, Code: "unsupported_op",
				Msg: "auth.revoke_keys is platform-initiated",
			})
		case "pong", "tunnel_hello":
			// pong 是平台主动心跳的回执；登录后的重复 hello 按契约静默忽略。
			s.observeOp(env.Op, "ignored")
		default:
			s.observeOp(env.Op, "unsupported")
			s.replyStatus(sc, protocol.StatusReply{Level: protocol.StatusError, Code: "unsupported_op", Msg: "op not supported"})
		}
	}
}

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

// recordHello 写版本台账：内存必成，持久化失败只记日志。
//
// 设备登录不能因为台账库抖动而失败——台账是观测数据，不是鉴权前置。
func (s *Server) recordHello(ctx context.Context, hello protocol.Hello) {
	if _, err := s.ledger.Record(ctx, app.FirmwareRecord{
		RobotID:         hello.RobotID,
		FirmwareVersion: hello.FirmwareVersion,
		FirmwareKnown:   hello.FirmwareKnown,
		ROSProfile:      hello.ROSProfile,
		ProfileKnown:    hello.ProfileKnown,
		ROSDistro:       hello.ROSDistro,
		DistroKnown:     hello.DistroKnown,
		Issues:          hello.Issues,
	}); err != nil {
		s.logger.WarnContext(ctx, "tunnel firmware ledger persist failed", "robot_id", hello.RobotID, "error", err)
	}
}

func helloInfo(hello protocol.Hello) app.HelloInfo {
	return app.HelloInfo{
		FirmwareVersion: hello.FirmwareVersion,
		FirmwareKnown:   hello.FirmwareKnown,
		ROSProfile:      hello.ROSProfile,
		ProfileKnown:    hello.ProfileKnown,
		ROSDistro:       hello.ROSDistro,
		DistroKnown:     hello.DistroKnown,
	}
}

// loginAckFrame 是登录确认帧。
//
// 用结构体而不是 map：map 会把键按字典序输出（ok 排在 op 前），
// 设备虽然只做子串匹配，但首行以 op 开头更符合契约示例、便于两侧日志对齐。
type loginAckFrame struct {
	Op      string `json:"op"`
	OK      bool   `json:"ok"`
	RobotID string `json:"robot_id,omitempty"`
	Uplink  string `json:"uplink,omitempty"`
}

func loginAck(ok bool, robotID string) loginAckFrame {
	frame := loginAckFrame{Op: "tunnel_login_ack", OK: ok, RobotID: robotID}
	if ok {
		frame.Uplink = "online"
	}
	return frame
}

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

// readFrame 按行读取一帧，长度上限 maxTunnelFrameBytes。
//
// 用 ReadSlice 循环拼接而不是 ReadBytes：后者会把超长帧整段读进内存，
// 单个恶意客户端就能让进程吃掉数 GB。这里每读一段就校验上限。
func readFrame(reader *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > maxTunnelFrameBytes {
			return nil, errFrameTooLarge
		}
		if err == nil {
			return buf, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return nil, err
		}
	}
}

func (s *Server) writeJSON(conn net.Conn, value any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxTunnelFrameBytes {
		return errFrameTooLarge
	}
	_, err = conn.Write(append(data, '\n'))
	return err
}

func (s *Server) writeFrame(sc *sessionConn, frame []byte) error {
	if len(frame) > maxTunnelFrameBytes {
		return errFrameTooLarge
	}
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_ = sc.conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	_, err := sc.conn.Write(append(frame, '\n'))
	return err
}

func (s *Server) writeRaw(sc *sessionConn, value string) error {
	if !json.Valid([]byte(value)) {
		return fmt.Errorf("invalid tunnel JSON frame")
	}
	return s.writeFrame(sc, []byte(value))
}

// certPoolNonEmpty 探测自定义 CA 池是否非空。
//
//nolint:staticcheck // SA1019: 自定义 CertPool 尚无 Subjects 替代 API，仅作非空校验
func certPoolNonEmpty(pool *x509.CertPool) bool {
	return pool != nil && len(pool.Subjects()) > 0
}
