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
	"io"
	"net"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
)

const maxTunnelFrameBytes = 1 << 20

// Server 接受设备隧道连接并完成登录与密钥预置握手。
type Server struct {
	tlsConfig    *tls.Config
	auth         *app.TunnelAuthenticator
	provisioner  *app.KeySetProvisioner
	sessions     *app.TunnelSessionRegistry
	readTimeout  time.Duration
	writeTimeout time.Duration
}

// Options 构造隧道 Server 的 TLS 与业务依赖。
type Options struct {
	TLSConfig     *tls.Config
	Authenticator *app.TunnelAuthenticator
	Provisioner   *app.KeySetProvisioner
	Sessions      *app.TunnelSessionRegistry
	ReadTimeout   time.Duration
	WriteTimeout  time.Duration
}

// NewServer 校验 mTLS 配置并构造隧道 Server。
func NewServer(opts Options) (*Server, error) {
	if opts.TLSConfig == nil || opts.TLSConfig.ClientAuth != tls.RequireAndVerifyClientCert || !certPoolNonEmpty(opts.TLSConfig.ClientCAs) || opts.Authenticator == nil || opts.Provisioner == nil || opts.Sessions == nil {
		return nil, errors.New("robotgateway tunnel requires verified mutual TLS and handlers")
	}
	cfg := opts.TLSConfig.Clone()
	cfg.MinVersion = tls.VersionTLS13
	if opts.ReadTimeout <= 0 {
		opts.ReadTimeout = 15 * time.Second
	}
	if opts.WriteTimeout <= 0 {
		opts.WriteTimeout = 10 * time.Second
	}
	return &Server{tlsConfig: cfg, auth: opts.Authenticator, provisioner: opts.Provisioner, sessions: opts.Sessions, readTimeout: opts.ReadTimeout, writeTimeout: opts.WriteTimeout}, nil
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

type frame struct {
	Op      string `json:"op"`
	RobotID string `json:"robot_id"`
	Version string `json:"version"`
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
	line, err := readFrame(reader)
	if err != nil || len(line) > maxTunnelFrameBytes {
		return
	}
	var hello frame
	if json.Unmarshal([]byte(strings.TrimSpace(line)), &hello) != nil || hello.Op != "tunnel_hello" {
		_ = s.writeJSON(conn, map[string]any{"op": "tunnel_login_ack", "ok": false})
		return
	}
	session, err := s.auth.AuthenticateCertificate(ctx, state.PeerCertificates[0], hello.RobotID)
	if err != nil {
		_ = s.writeJSON(conn, map[string]any{"op": "tunnel_login_ack", "ok": false, "robot_id": hello.RobotID})
		return
	}
	s.sessions.Connected(session.RobotID)
	defer s.sessions.Disconnected(session.RobotID)
	if err := s.writeJSON(conn, map[string]any{"op": "tunnel_login_ack", "ok": true, "robot_id": session.RobotID, "uplink": "online"}); err != nil {
		return
	}
	version, keyFrame, err := s.provisioner.FrameForAuthenticatedSession(ctx, app.TunnelSessionContext{RobotID: session.RobotID, Fingerprint: session.Fingerprint, TenantID: session.TenantID})
	if err != nil || s.writeRawJSON(conn, keyFrame) != nil {
		return
	}
	_ = conn.SetDeadline(time.Now().Add(s.readTimeout))
	for {
		line, err = readFrame(reader)
		if err != nil {
			return
		}
		if len(line) > maxTunnelFrameBytes {
			return
		}
		var ack frame
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &ack) != nil {
			return
		}
		if ack.Op == "auth.keys.ack" && ack.Version == version {
			if s.provisioner.MarkProvisioned(ctx, session.RobotID, version) != nil {
				return
			}
			continue
		}
		if ack.Op == "auth.revoke_keys" {
			if err := s.provisioner.RevokeKeys(ctx, session.RobotID); err != nil {
				return
			}
			_ = s.writeJSON(conn, map[string]any{"op": "auth.revoke_keys.ack", "ok": true})
			return
		}
	}
}
func readFrame(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	if len(line) > maxTunnelFrameBytes {
		return "", errors.New("tunnel frame too large")
	}
	return string(line), nil
}

func (s *Server) writeJSON(conn net.Conn, value any) error {
	_ = conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(data) > maxTunnelFrameBytes {
		return errors.New("tunnel frame too large")
	}
	_, err = conn.Write(append(data, '\n'))
	return err
}
func (s *Server) writeRawJSON(conn net.Conn, value string) error {
	if !json.Valid([]byte(value)) {
		return fmt.Errorf("invalid tunnel JSON frame")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(s.writeTimeout))
	_, err := io.WriteString(conn, value+"\n")
	return err
}

// certPoolNonEmpty 探测自定义 CA 池是否非空。
//
//nolint:staticcheck // SA1019: 自定义 CertPool 尚无 Subjects 替代 API，仅作非空校验
func certPoolNonEmpty(pool *x509.CertPool) bool {
	return pool != nil && len(pool.Subjects()) > 0
}
