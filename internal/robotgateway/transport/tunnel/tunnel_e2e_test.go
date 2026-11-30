package tunnel

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ---- 测试用 PKI ----------------------------------------------------------

// testPKI 是一套自签 CA + 服务端 / 客户端叶证书，用于真实 TLS 握手。
type testPKI struct {
	caPool     *x509.CertPool
	serverCert tls.Certificate
	clientCert tls.Certificate
	clientDER  []byte
}

func newTestPKI(t *testing.T) *testPKI {
	t.Helper()
	caKey, caCert := newCA(t)
	serverCert := newLeaf(t, caCert, caKey, "gateway", []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, []string{"localhost"})
	clientCert, clientDER := newClientLeaf(t, caCert, caKey, "robot-device")

	pool := x509.NewCertPool()
	pool.AddCert(caCert)
	return &testPKI{caPool: pool, serverCert: serverCert, clientCert: clientCert, clientDER: clientDER}
}

func newCA(t *testing.T) (*ecdsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "robot-device-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return key, cert
}

func newLeaf(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string, usages []x509.ExtKeyUsage, dns []string) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  usages,
		DNSNames:     dns,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

//nolint:gocritic // unnamedResult: 调用点按 (cert, der) 位置解构
func newClientLeaf(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, cn string) (tls.Certificate, []byte) {
	t.Helper()
	cert := newLeaf(t, ca, caKey, cn, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, nil)
	return cert, cert.Certificate[0]
}

// fingerprint 计算证书 DER 的 SHA-256 小写十六进制摘要（与平台侧一致）。
func fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

// ---- 测试用仓储 / 依赖 ----------------------------------------------------

// fakeDevices 只实现隧道链路需要的三个方法。
type fakeDevices struct {
	mu      sync.Mutex
	devices map[string]domain.Device
	byCert  map[string]domain.Device
}

func (f *fakeDevices) Create(context.Context, domain.Device) error { return nil }
func (f *fakeDevices) List(context.Context, domain.DeviceFilter) ([]domain.Device, int, error) {
	return nil, 0, nil
}
func (f *fakeDevices) SetStatus(context.Context, string, domain.DeviceStatus, time.Time) error {
	return nil
}

func (f *fakeDevices) Get(_ context.Context, robotID string) (domain.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	device, ok := f.devices[robotID]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	return device, nil
}

func (f *fakeDevices) GetByCertificateFingerprint(_ context.Context, fp string) (domain.Device, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	device, ok := f.byCert[fp]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	return device, nil
}

// fakeKeys 记录下发与激活，便于断言 auth.keys / ack 语义。
type fakeKeys struct {
	mu      sync.Mutex
	sets    map[string]domain.KeySet
	active  map[string]string
	revoked bool
}

func newFakeKeys() *fakeKeys {
	return &fakeKeys{sets: map[string]domain.KeySet{}, active: map[string]string{}}
}

func (f *fakeKeys) Put(set domain.KeySet) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets[set.RobotID] = set
	return nil
}

func (f *fakeKeys) Current(robotID string) (domain.KeySet, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	set, ok := f.sets[robotID]
	if !ok {
		return domain.KeySet{}, domain.ErrInvalidJWKS
	}
	return set, nil
}

func (f *fakeKeys) ActivateAfterProvision(_ context.Context, robotID, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active[robotID] = version
	return nil
}

func (f *fakeKeys) RevokeAll(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = true
	return nil
}

func (f *fakeKeys) Versions(_ context.Context, _ string) ([]domain.KeySetVersion, error) {
	return nil, nil
}

// ---- 装配 ----------------------------------------------------------------

type harness struct {
	server   *Server
	sessions *app.TunnelSessionRegistry
	keys     *fakeKeys
	addr     string
	stop     context.CancelFunc
}

// startTunnel 在随机端口启动隧道服务器，测试结束自动关闭。
func startTunnel(t *testing.T, pki *testPKI, devices *fakeDevices, keys *fakeKeys) *harness {
	t.Helper()
	authenticator, err := app.NewTunnelAuthenticator(devices)
	if err != nil {
		t.Fatal(err)
	}
	sessions := app.NewTunnelSessionRegistry()
	provisioner, err := app.NewKeySetProvisioner(devices, keys, sessions)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{pki.serverCert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    pki.caPool,
		MinVersion:   tls.VersionTLS13,
	})
	if err != nil {
		t.Fatal(err)
	}
	server, err := NewServer(Options{
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{pki.serverCert},
			ClientAuth:   tls.RequireAndVerifyClientCert,
			ClientCAs:    pki.caPool,
		},
		Authenticator: authenticator,
		Provisioner:   provisioner,
		Sessions:      sessions,
		ReadTimeout:   2 * time.Second,
		WriteTimeout:  2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			go server.handle(ctx, conn)
		}
	}()
	t.Cleanup(func() { cancel(); _ = listener.Close() })
	return &harness{server: server, sessions: sessions, keys: keys, addr: listener.Addr().String(), stop: cancel}
}

// dial 用给定客户端证书建立 TLS 连接。
func dial(t *testing.T, h *harness, pki *testPKI, cert *tls.Certificate) *tls.Conn {
	t.Helper()
	cfg := &tls.Config{RootCAs: pki.caPool, ServerName: "localhost", MinVersion: tls.VersionTLS13}
	if cert != nil {
		cfg.Certificates = []tls.Certificate{*cert}
	}
	conn, err := tls.Dial("tcp", h.addr, cfg)
	if err != nil {
		// 无客户端证书时握手失败是预期行为。
		return nil
	}
	return conn
}

func writeLine(t *testing.T, conn net.Conn, value any) {
	t.Helper()
	payload, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(append(payload, '\n')); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

// readJSON 读取一行并解析；超时返回 nil。
func readJSON(t *testing.T, reader *bufio.Reader) map[string]any {
	t.Helper()
	line, err := reader.ReadString('\n')
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(line)), &out); err != nil {
		t.Fatalf("decode frame %q: %v", line, err)
	}
	return out
}

func registeredDevice(t *testing.T, pki *testPKI, robotID string) (*fakeDevices, domain.Device) {
	t.Helper()
	fp := fingerprint(pki.clientDER)
	device, err := domain.NewDevice(1, robotID, "tenant-1", fp, "rk3588", time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	devices := &fakeDevices{
		devices: map[string]domain.Device{robotID: device},
		byCert:  map[string]domain.Device{fp: device},
	}
	return devices, device
}

// ---- 测试 ---------------------------------------------------------------

// 需求 §8：无客户端证书必须失败（不能降级到「凭 robot_id 登录」）。
//
// TLS 1.3 下客户端不等待服务端校验结果，因此 tls.Dial 可能成功；
// 真正的判定标准是：连接上无法完成隧道登录，服务端必定断开。
func TestTunnelRejectsConnectionWithoutClientCertificate(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	h := startTunnel(t, pki, devices, newFakeKeys())

	conn := dial(t, h, pki, nil)
	if conn == nil {
		return // 握手阶段即被拒绝，同样满足要求
	}
	defer func() { _ = conn.Close() }()

	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte(`{"op":"tunnel_hello","robot_id":"robot-1"}` + "\n")); err == nil {
		if ack := readJSON(t, bufio.NewReader(conn)); ack != nil && ack["ok"] == true {
			t.Fatalf("无客户端证书不应登录成功: %v", ack)
		}
	}
	if _, online := isOnline(h, "robot-1"); online {
		t.Fatal("无客户端证书不应建立隧道会话")
	}
}

// 需求 §8：证书与 robot_id 不匹配必须返回 ok:false，且不进会话表。
func TestTunnelRejectsMismatchedRobotID(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	h := startTunnel(t, pki, devices, newFakeKeys())

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	defer func() { _ = conn.Close() }()
	writeLine(t, conn, map[string]any{"op": "tunnel_hello", "robot_id": "robot-other"})

	ack := readJSON(t, bufio.NewReader(conn))
	if ack == nil || ack["ok"] != false {
		t.Fatalf("期望 ok:false，实际 %v", ack)
	}
	if _, online := isOnline(h, "robot-other"); online {
		t.Fatal("失败的登录不应注册会话")
	}
}

// 需求 §8：证书指纹未注册的设备必须被拒（fail-closed）。
func TestTunnelRejectsUnknownCertificate(t *testing.T) {
	pki := newTestPKI(t)
	// 库里没有任何设备：即便持有合法 CA 签发的证书也不能登录。
	devices := &fakeDevices{devices: map[string]domain.Device{}, byCert: map[string]domain.Device{}}
	h := startTunnel(t, pki, devices, newFakeKeys())

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("证书链合法时 TLS 应建立，鉴权在应用层拒绝")
	}
	defer func() { _ = conn.Close() }()
	writeLine(t, conn, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})

	ack := readJSON(t, bufio.NewReader(conn))
	if ack == nil || ack["ok"] != false {
		t.Fatalf("未注册证书应被拒绝，实际 %v", ack)
	}
}

// 需求 §8：登录成功 -> 下发 auth.keys -> ack 后激活。
func TestTunnelProvisionsKeysAndActivatesOnAck(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{
		RobotID: "robot-1", Version: "v1",
		JWKS:      `{"keys":[{"kid":"k1","kty":"EC"}]}`,
		UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	h := startTunnel(t, pki, devices, keys)

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	defer func() { _ = conn.Close() }()
	reader := bufio.NewReader(conn)

	writeLine(t, conn, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	ack := readJSON(t, reader)
	if ack == nil || ack["ok"] != true {
		t.Fatalf("登录失败: %v", ack)
	}
	if _, online := isOnline(h, "robot-1"); !online {
		t.Fatal("登录成功后应注册在线会话")
	}

	keysFrame := readJSON(t, reader)
	if keysFrame == nil || keysFrame["op"] != "auth.keys" {
		t.Fatalf("期望 auth.keys，实际 %v", keysFrame)
	}
	if keysFrame["version"] != "v1" {
		t.Fatalf("下发版本=%v", keysFrame["version"])
	}
	// auth.keys 只是下发，激活必须等 ack。
	keys.mu.Lock()
	if keys.active["robot-1"] != "" {
		keys.mu.Unlock()
		t.Fatal("ack 之前不应激活")
	}
	keys.mu.Unlock()

	writeLine(t, conn, map[string]any{"op": "auth.keys.ack", "version": "v1"})
	waitFor(t, 2*time.Second, func() bool {
		keys.mu.Lock()
		defer keys.mu.Unlock()
		return keys.active["robot-1"] == "v1"
	}, "ack 后应激活 v1")
}

// 需求 §8：auth.revoke_keys 必须触发全量吊销并回 ack。
func TestTunnelRevokesKeys(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{
		RobotID: "robot-1", Version: "v1",
		JWKS:      `{"keys":[{"kid":"k1","kty":"EC"}]}`,
		UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	h := startTunnel(t, pki, devices, keys)

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	defer func() { _ = conn.Close() }()
	reader := bufio.NewReader(conn)

	writeLine(t, conn, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	if ack := readJSON(t, reader); ack == nil || ack["ok"] != true {
		t.Fatalf("登录失败: %v", ack)
	}
	if keysFrame := readJSON(t, reader); keysFrame == nil {
		t.Fatal("应收到 auth.keys")
	}

	writeLine(t, conn, map[string]any{"op": "auth.revoke_keys"})
	waitFor(t, 2*time.Second, func() bool {
		keys.mu.Lock()
		defer keys.mu.Unlock()
		return keys.revoked
	}, "revoke_keys 应触发全量吊销")
}

// 需求 §8：首帧不是 tunnel_hello 必须拒绝。
func TestTunnelRejectsUnexpectedFirstFrame(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	h := startTunnel(t, pki, devices, newFakeKeys())

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	defer func() { _ = conn.Close() }()
	writeLine(t, conn, map[string]any{"op": "auth.keys.ack", "version": "v1"})

	ack := readJSON(t, bufio.NewReader(conn))
	if ack == nil || ack["ok"] != false {
		t.Fatalf("首帧非法应返回 ok:false，实际 %v", ack)
	}
}

// 需求 §8：超长帧必须被拒绝，不能无限读入内存。
func TestTunnelRejectsOversizedFrame(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	h := startTunnel(t, pki, devices, newFakeKeys())

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	defer func() { _ = conn.Close() }()
	// 制造超过 maxTunnelFrameBytes 的单帧。
	huge := strings.Repeat("a", maxTunnelFrameBytes+1024)
	if _, err := conn.Write([]byte(huge + "\n")); err != nil {
		return // 服务端已断开，同样满足要求
	}
	reader := bufio.NewReader(conn)
	if ack := readJSON(t, reader); ack != nil && ack["ok"] == true {
		t.Fatalf("超长帧不应登录成功: %v", ack)
	}
}

// 会话表必须在连接断开后清理，否则在线状态会永久滞留。
func TestTunnelSessionClearedOnDisconnect(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	// 无可用密钥集时平台会主动断开（fail-closed），这里必须有密钥集才能维持长连接。
	if err := keys.Put(domain.KeySet{
		RobotID: "robot-1", Version: "v1",
		JWKS:      `{"keys":[{"kid":"k1","kty":"EC"}]}`,
		UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	h := startTunnel(t, pki, devices, keys)

	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	reader := bufio.NewReader(conn)
	writeLine(t, conn, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	if ack := readJSON(t, reader); ack == nil || ack["ok"] != true {
		t.Fatalf("登录失败: %v", ack)
	}
	if _, online := isOnline(h, "robot-1"); !online {
		t.Fatal("应在线")
	}

	_ = conn.Close()
	waitFor(t, 2*time.Second, func() bool {
		_, online := isOnline(h, "robot-1")
		return !online
	}, "断开后应清理会话")
}

// isOnline 查询隧道是否已注册在线会话。
func isOnline(h *harness, robotID string) (app.SessionState, bool) {
	return h.sessions.Snapshot(robotID)
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal(message)
}
