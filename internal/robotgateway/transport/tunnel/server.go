package tunnel

import (
	"bufio"
	"context"
	"crypto/tls"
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

type Server struct {
	tlsConfig    *tls.Config
	auth         *app.TunnelAuthenticator
	provisioner  *app.KeySetProvisioner
	sessions     *app.TunnelSessionRegistry
	readTimeout  time.Duration
	writeTimeout time.Duration
}

type Options struct {
	TLSConfig     *tls.Config
	Authenticator *app.TunnelAuthenticator
	Provisioner   *app.KeySetProvisioner
	Sessions      *app.TunnelSessionRegistry
	ReadTimeout   time.Duration
	WriteTimeout  time.Duration
}

func NewServer(opts Options) (*Server, error) {
	if opts.TLSConfig == nil || opts.TLSConfig.ClientAuth != tls.RequireAndVerifyClientCert || opts.TLSConfig.ClientCAs == nil || len(opts.TLSConfig.ClientCAs.Subjects()) == 0 || opts.Authenticator == nil || opts.Provisioner == nil || opts.Sessions == nil {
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
func (s *Server) ListenAndServe(ctx context.Context, address string) error {
	listener, err := tls.Listen("tcp", address, s.tlsConfig)
	if err != nil {
		return err
	}
	go func() { <-ctx.Done(); _ = listener.Close() }()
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

type frame struct {
	Op      string `json:"op"`
	RobotID string `json:"robot_id"`
	Version string `json:"version"`
}

func (s *Server) handle(ctx context.Context, raw net.Conn) {
	defer raw.Close()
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
