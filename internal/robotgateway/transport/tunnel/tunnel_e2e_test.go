package tunnel

import (
	"bufio"
	"bytes"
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
	"errors"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/memory"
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

func (f *fakeDevices) BindCertificateFingerprint(_ context.Context, robotID, fingerprint string, updatedAt time.Time) (domain.Device, error) {
	device, ok := f.devices[robotID]
	if !ok {
		return domain.Device{}, domain.ErrDeviceNotFound
	}
	device.CertificateFingerprint = fingerprint
	device.UpdatedAt = updatedAt
	f.devices[robotID] = device
	f.byCert[fingerprint] = device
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
	mu          sync.Mutex
	sets        map[string]domain.KeySet
	active      map[string]string
	activations int
	revoked     bool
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
	f.activations++
	return nil
}

func (f *fakeKeys) RevokeAll(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = true
	return nil
}

// snapshot 返回密钥状态的浅拷贝，供断言避免并发读写。
func (f *fakeKeys) snapshot() (active string, activations int, revoked bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active["robot-1"], f.activations, f.revoked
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
	return startTunnelWith(t, pki, devices, keys, nil)
}

// startTunnelWith 允许用例覆盖 Options（请求超时、指标实现等）。
func startTunnelWith(t *testing.T, pki *testPKI, devices *fakeDevices, keys *fakeKeys, apply func(*Options)) *harness {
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
	opts := Options{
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
	}
	if apply != nil {
		apply(&opts)
	}
	server, err := NewServer(opts)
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

// 契约 §6.7：吊销方向是平台→设备，设备发来的同名帧不再触发吊销。
func TestTunnelIgnoresInboundRevokeKeys(t *testing.T) {
	pki, h, keys := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "auth.revoke_keys"})
	reply := readOp(t, reader, "status")
	if reply["code"] != "unsupported_op" {
		t.Fatalf("入站吊销应回 unsupported_op，实际 %v", reply)
	}
	_, _, revoked := keys.snapshot()
	if revoked {
		t.Fatal("设备主动发来的吊销不应触发密钥吊销")
	}
	if _, online := isOnline(h, "robot-1"); !online {
		t.Fatal("会话不应因此断开")
	}
	// 会话仍可用：再发 ping 应得到 pong。
	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 42})
	if pong := readOp(t, reader, "pong"); pong["ts_ms"] != float64(42) {
		t.Fatalf("pong 回填错误: %v", pong)
	}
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

// newHarness 装配一套带 v1 公钥集的隧道环境。
func newHarness(t *testing.T) (*testPKI, *harness, *fakeKeys) {
	t.Helper()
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
	return pki, startTunnel(t, pki, devices, keys), keys
}

// loginTunnel 完成 TLS + hello + 读登录确认 + 读 auth.keys。
func loginTunnel(t *testing.T, pki *testPKI, h *harness, hello map[string]any) (*tls.Conn, *bufio.Reader) {
	t.Helper()
	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	reader := bufio.NewReader(conn)
	writeLine(t, conn, hello)
	ack := readOp(t, reader, "tunnel_login_ack")
	if ack["ok"] != true {
		t.Fatalf("登录失败: %v", ack)
	}
	keysFrame := readOp(t, reader, "auth.keys")
	if keysFrame["version"] != "v1" {
		t.Fatalf("auth.keys 版本错误: %v", keysFrame["version"])
	}
	return conn, reader
}

// readOp 跳过中间帧直到读到指定 op；连续 5 帧不符即失败。
func readOp(t *testing.T, reader *bufio.Reader, want string) map[string]any {
	t.Helper()
	for i := 0; i < 5; i++ {
		frame := readJSON(t, reader)
		if frame == nil {
			t.Fatalf("未收到 %s（连接已关闭或超时）", want)
		}
		if frame["op"] == want {
			return frame
		}
	}
	t.Fatalf("连续 5 帧都不是 %s", want)
	return nil
}

// GA-02：登录上报的版本矩阵必须进台账，且不阻断登录。
func TestTunnelRecordsHelloFirmwareMatrix(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, _ := loginTunnel(t, pki, h, map[string]any{
		"op": "tunnel_hello", "robot_id": "robot-1",
		"firmware_version": "0.1.0", "ros_profile": "rk3588", "ros_distro": "humble",
	})
	defer func() { _ = conn.Close() }()

	record, ok := h.server.Ledger().Get("robot-1")
	if !ok {
		t.Fatal("台账应记录登录设备")
	}
	if record.FirmwareVersion != "0.1.0" || !record.FirmwareKnown || record.ROSProfile != "rk3588" || !record.ProfileKnown {
		t.Fatalf("台账字段错误: %+v", record)
	}
	if len(record.Issues) != 0 {
		t.Fatalf("完整 hello 不应有问题: %v", record.Issues)
	}
	state, _ := h.sessions.Snapshot("robot-1")
	if state.ROSProfile != "rk3588" || !state.ProfileKnown {
		t.Fatalf("会话应记录 profile: %+v", state)
	}
}

// GA-02：旧固件无版本字段时登录照常成功，问题只记录。
func TestTunnelAcceptsLegacyHelloWithIssues(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	record, ok := h.server.Ledger().Get("robot-1")
	if !ok || record.FirmwareKnown || record.ProfileKnown {
		t.Fatalf("旧固件应记录为未知版本: %+v", record)
	}
	joined := strings.Join(record.Issues, "|")
	if !strings.Contains(joined, "firmware_version missing") || !strings.Contains(joined, "ros_profile missing") {
		t.Fatalf("应记录缺失问题: %v", record.Issues)
	}
}

// GA-03：清单 → 裁剪 → ack，授权落入会话状态。
func TestTunnelManifestGrantsAndAcks(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{
		"op": "tunnel_hello", "robot_id": "robot-1", "firmware_version": "0.1.0", "ros_profile": "rk3588",
	})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{
		"op": "capability_manifest", "schema": 1, "revision": "fnv1a:84ae266a5b320200", "profile": "rk3588",
		"topics": []map[string]any{
			{"name": "/battery_state", "dir": "read", "scope": "state.subscribe", "present": true},
			{"name": "/cmd_vel_limited", "dir": "write", "scope": "motion.command", "present": true},
		},
		"services":   []map[string]any{{"name": "/stand_up", "scope": "body.stand", "entry": "tunnel"}},
		"extensions": []map[string]any{{"id": "motion", "available": true}},
	})
	ack := readOp(t, reader, "capability_ack")
	if ack["revision"] != "fnv1a:84ae266a5b320200" {
		t.Fatalf("revision 应原样回显: %v", ack["revision"])
	}
	granted, ok := ack["granted"].([]any)
	if !ok || len(granted) != 3 {
		t.Fatalf("授权数量错误: %v", ack["granted"])
	}
	if !h.sessions.HasScope("robot-1", domain.ScopeStateSubscribe) || !h.sessions.HasScope("robot-1", domain.ScopeMotionCommand) {
		t.Fatal("会话应记录下发的能力位")
	}
	state, _ := h.sessions.Capability("robot-1")
	if !state.Negotiated || state.Revision != "fnv1a:84ae266a5b320200" {
		t.Fatalf("授权快照错误: %+v", state)
	}
}

// 契约 §5.4：未收到清单等于零权限，且 ack 之前不装载任何能力位。
func TestTunnelWithoutManifestHasZeroScope(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	state, err := h.sessions.Capability("robot-1")
	if err != nil || state.Negotiated || len(state.Scopes) != 0 {
		t.Fatalf("未上报清单时应为零权限: %+v err=%v", state, err)
	}
	if h.sessions.HasScope("robot-1", domain.ScopeStateSubscribe) {
		t.Fatal("零权限会话不应持有能力位")
	}
}

// GA-03：schema 不支持时不回 ack，只回 unsupported_op，会话继续。
func TestTunnelRejectsUnsupportedManifestSchema(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "capability_manifest", "schema": 2, "revision": "fnv1a:84ae266a5b320200"})
	reply := readOp(t, reader, "status")
	if reply["code"] != "unsupported_op" {
		t.Fatalf("schema 不支持应回 unsupported_op: %v", reply)
	}
	if state, _ := h.sessions.Capability("robot-1"); state.Negotiated {
		t.Fatal("被拒绝的清单不应装载授权")
	}
	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 7})
	if pong := readOp(t, reader, "pong"); pong["ts_ms"] != float64(7) {
		t.Fatalf("会话应继续可用: %v", pong)
	}
}

// GA-04：ping 必回 pong，ts_ms 原样回填。
func TestTunnelAnswersPing(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	for i := 0; i < 10; i++ {
		ts := int64(1795766400000 + i)
		writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": ts})
		pong := readOp(t, reader, "pong")
		if pong["ts_ms"] != float64(ts) {
			t.Fatalf("第 %d 个心跳回填错误: %v", i, pong["ts_ms"])
		}
	}
	if _, online := isOnline(h, "robot-1"); !online {
		t.Fatal("心跳期间会话应保持在线")
	}
}

// GA-05：0.1.0 只回 status，同样要能激活密钥。
func TestTunnelActivatesOnStatusReceipt(t *testing.T) {
	pki, h, keys := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	if active, _, _ := keys.snapshot(); active != "" {
		t.Fatal("回执之前不应激活")
	}
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "data": map[string]any{}})
	waitFor(t, 2*time.Second, func() bool {
		active, _, _ := keys.snapshot()
		return active == "v1"
	}, "status 回执应激活 v1")
	if _, err := h.sessions.Ready("robot-1"); err != nil {
		t.Fatalf("激活后会话应就绪: %v", err)
	}
	_ = reader
}

// GA-05：两路回执都到时不重复激活（幂等）。
func TestTunnelActivationIsIdempotent(t *testing.T) {
	pki, h, keys := newHarness(t)
	conn, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "data": map[string]any{}})
	waitFor(t, 2*time.Second, func() bool {
		active, _, _ := keys.snapshot()
		return active == "v1"
	}, "status 回执应激活 v1")
	writeLine(t, conn, map[string]any{"op": "auth.keys.ack", "version": "v1"})
	writeLine(t, conn, map[string]any{"op": "auth.keys.ack", "version": "v1"})
	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 1})

	waitFor(t, 2*time.Second, func() bool {
		_, activations, _ := keys.snapshot()
		return activations == 1
	}, "重复回执不应重复激活")
}

// GA-06：平台主动吊销下发 auth.revoke_keys，并可通过重新下发 auth.keys 恢复。
func TestTunnelPlatformRevokeAndRecover(t *testing.T) {
	pki, h, keys := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "data": map[string]any{}})
	waitFor(t, 2*time.Second, func() bool {
		active, _, _ := keys.snapshot()
		return active == "v1"
	}, "先确认已激活")

	if err := h.server.RevokeKeys(context.Background(), "robot-1"); err != nil {
		t.Fatalf("平台吊销失败: %v", err)
	}
	if frame := readOp(t, reader, "auth.revoke_keys"); frame == nil {
		t.Fatal("设备应收到 auth.revoke_keys")
	}
	if _, _, revoked := keys.snapshot(); !revoked {
		t.Fatal("平台吊销应清空信任密钥")
	}
	if _, err := h.sessions.Ready("robot-1"); !errors.Is(err, app.ErrKeysNotReady) {
		t.Fatalf("吊销后应未就绪，实际 %v", err)
	}
	if _, online := isOnline(h, "robot-1"); !online {
		t.Fatal("吊销不应断开连接")
	}

	if err := h.server.ProvisionKeys(context.Background(), "robot-1"); err != nil {
		t.Fatalf("重新下发失败: %v", err)
	}
	if frame := readOp(t, reader, "auth.keys"); frame["version"] != "v1" {
		t.Fatalf("恢复时应重新下发 v1: %v", frame)
	}
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "data": map[string]any{}})
	waitFor(t, 2*time.Second, func() bool {
		_, err := h.sessions.Ready("robot-1")
		return err == nil
	}, "重新下发并回执后应恢复就绪")
}

func TestTunnelRevokeOfflineDeviceReportsUnavailable(t *testing.T) {
	_, h, _ := newHarness(t)
	if err := h.server.RevokeKeys(context.Background(), "robot-1"); !errors.Is(err, app.ErrSessionUnavailable) {
		t.Fatalf("离线设备应报 ErrSessionUnavailable，实际 %v", err)
	}
	if err := h.server.ProvisionKeys(context.Background(), "robot-1"); !errors.Is(err, app.ErrSessionUnavailable) {
		t.Fatalf("离线设备应报 ErrSessionUnavailable，实际 %v", err)
	}
}

// 契约 §7.7：未知 op 回 unsupported_op，且不中断会话。
func TestTunnelUnknownOpKeepsSession(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "advertise", "topics": []string{}})
	if reply := readOp(t, reader, "status"); reply["code"] != "unsupported_op" {
		t.Fatalf("未知 op 应回 unsupported_op: %v", reply)
	}
	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 3})
	if pong := readOp(t, reader, "pong"); pong["ts_ms"] != float64(3) {
		t.Fatalf("会话应继续可用: %v", pong)
	}
}

// 契约 §13.1 用例 9：顶层数组是畸形帧，会话继续。
func TestTunnelTopLevelArrayIsMalformed(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	if _, err := conn.Write([]byte(`[{"op":"ping"}]` + "\n")); err != nil {
		t.Fatalf("写帧失败: %v", err)
	}
	reply := readOp(t, reader, "status")
	if reply["msg"] != "malformed frame" {
		t.Fatalf("顶层数组应回 malformed frame: %v", reply)
	}
	if _, online := isOnline(h, "robot-1"); !online {
		t.Fatal("畸形帧不应断开会话")
	}
}

// 契约 §5.5：重连是全新会话，必须重走 hello → ack。
func TestTunnelReconnectRedoesHandshake(t *testing.T) {
	pki, h, _ := newHarness(t)
	first, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	_ = first.Close()
	waitFor(t, 2*time.Second, func() bool {
		_, online := isOnline(h, "robot-1")
		return !online
	}, "断开后应清理旧会话")

	second, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = second.Close() }()
	if state, _ := h.sessions.Capability("robot-1"); state.Negotiated {
		t.Fatal("新连接不应继承旧授权")
	}
	writeLine(t, second, map[string]any{
		"op": "capability_manifest", "schema": 1, "revision": "fnv1a:00000000000000aa", "profile": "rk3588",
		"topics": []map[string]any{{"name": "/battery_state", "dir": "read", "scope": "state.subscribe"}},
	})
	if ack := readOp(t, reader, "capability_ack"); ack["revision"] != "fnv1a:00000000000000aa" {
		t.Fatalf("重连后应重新装载授权: %v", ack)
	}
}

// 契约 §5.2 / §13.1 用例 2：登录确认必须是紧凑单行且是第一行。
//
// 设备对原始行做文本匹配，`"ok" : true` 或美化输出都会被判为登录被拒。
func TestTunnelLoginAckIsCompactFirstLine(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn := dial(t, h, pki, &pki.clientCert)
	if conn == nil {
		t.Fatal("合法证书应能建连")
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	writeLine(t, conn, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1", "firmware_version": "0.1.0", "ros_profile": "rk3588"})
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("未读到登录确认: %v", err)
	}
	if !strings.HasPrefix(line, `{"op":"tunnel_login_ack"`) {
		t.Fatalf("第一行必须是登录确认: %q", line)
	}
	if !strings.Contains(line, `"ok":true`) || strings.Contains(line, `"ok": true`) {
		t.Fatalf("ok 必须紧凑写法: %q", line)
	}
	if strings.Count(line, "{") != 1 || strings.Count(line, "\n") != 1 {
		t.Fatalf("登录确认必须是单行紧凑 JSON: %q", line)
	}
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

// ---- GA-09 数据面 ---------------------------------------------------------

// recordingMetrics 记录遥测与丢弃计数，供断言分类是否正确。
type recordingMetrics struct {
	mu        sync.Mutex
	telemetry []string
	dropped   []string
}

func (m *recordingMetrics) ObserveHello(bool, string)       {}
func (m *recordingMetrics) ObserveManifest(string)          {}
func (m *recordingMetrics) ObservePing()                    {}
func (m *recordingMetrics) ObserveInboundOp(string, string) {}

func (m *recordingMetrics) ObserveAffinityLookup(string) {}

func (m *recordingMetrics) ObserveAffinityWriteFailure() {}
func (m *recordingMetrics) ObserveTelemetry(topic string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.telemetry = append(m.telemetry, topic)
}

func (m *recordingMetrics) ObserveTelemetryDropped(reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.dropped = append(m.dropped, reason)
}

func (m *recordingMetrics) droppedFor(reason string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, item := range m.dropped {
		if item == reason {
			count++
		}
	}
	return count
}

func (m *recordingMetrics) telemetryCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.telemetry)
}

// dataPlaneLogin 完成登录并装载清单，返回连接与 reader。
func dataPlaneLogin(t *testing.T, pki *testPKI, h *harness, manifest string) (*tls.Conn, *bufio.Reader) {
	t.Helper()
	conn, reader := loginTunnel(t, pki, h, map[string]any{
		"op": "tunnel_hello", "robot_id": "robot-1", "firmware_version": "0.1.0", "ros_profile": "rk3588",
	})
	// 业务帧的前置条件是密钥已激活：0.1.0 用 status 回执激活。
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "data": map[string]any{}})
	waitFor(t, 2*time.Second, func() bool {
		_, err := h.sessions.Ready("robot-1")
		return err == nil
	}, "密钥应已激活")
	// 清单是原始 JSON 文本：用 writeLine 会被序列化成字符串字面量；
	// 直接写入又必须压成单行，否则隧道按 "\n" 切帧会把半个对象当一帧。
	var compact bytes.Buffer
	if err := json.Compact(&compact, []byte(manifest)); err != nil {
		t.Fatalf("清单不是合法 JSON: %v", err)
	}
	if _, err := conn.Write(append(compact.Bytes(), '\n')); err != nil {
		t.Fatalf("写清单失败: %v", err)
	}
	if ack := readOp(t, reader, "capability_ack"); ack == nil {
		t.Fatal("应收到 capability_ack")
	}
	return conn, reader
}

const dataPlaneManifest = `{"op":"capability_manifest","schema":1,"revision":"fnv1a:00000000000000bb","profile":"rk3588",
 "topics":[{"name":"/battery_state","dir":"read","scope":"state.subscribe"},
           {"name":"/cmd_vel_limited","dir":"write","scope":"motion.command"}],
 "services":[{"name":"/stand_up","scope":"body.stand","entry":"tunnel"}]}`

const readOnlyManifest = `{"op":"capability_manifest","schema":1,"revision":"fnv1a:00000000000000cc","profile":"rk3588",
 "topics":[{"name":"/battery_state","dir":"read","scope":"state.subscribe"}]}`

// 订阅 → 设备回 status → 平台登记订阅；随后遥测可读。
func TestTunnelSubscribeAndTelemetry(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := dataPlaneLogin(t, pki, h, dataPlaneManifest)
	defer func() { _ = conn.Close() }()

	errCh := make(chan error, 1)
	go func() { errCh <- h.server.Subscribe(context.Background(), "robot-1", "/battery_state", 200) }()
	frame := readOp(t, reader, "subscribe")
	if frame["topic"] != "/battery_state" {
		t.Fatalf("订阅话题错误: %v", frame["topic"])
	}
	if frame["throttle_rate"] != float64(200) {
		t.Fatalf("节流参数错误: %v", frame["throttle_rate"])
	}
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "id": frame["id"], "data": map[string]any{"topic": "/battery_state"}})
	if err := <-errCh; err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	if subs := h.server.Subscriptions("robot-1"); len(subs) != 1 || subs[0] != "/battery_state" {
		t.Fatalf("订阅登记错误: %v", subs)
	}

	writeLine(t, conn, map[string]any{"op": "publish", "topic": "/battery_state", "msg": map[string]any{"percentage": 0.86}})
	waitFor(t, 2*time.Second, func() bool {
		samples, ok := h.server.Telemetry("robot-1", []string{"/battery_state"})
		return ok && len(samples) == 1
	}, "遥测应落入快照")
	samples, _ := h.server.Telemetry("robot-1", nil)
	if len(samples) != 1 || !strings.Contains(string(samples[0].Payload), "0.86") {
		t.Fatalf("遥测内容错误: %+v", samples)
	}
}

// 清单外的话题：平台侧先拒，不下发帧（避免设备回 not_found 的模糊结论）。
func TestTunnelSubscribeRejectsTopicOutsideManifest(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := dataPlaneLogin(t, pki, h, readOnlyManifest)
	defer func() { _ = conn.Close() }()

	err := h.server.Subscribe(context.Background(), "robot-1", "/zsibot/odom", 100)
	if !errors.Is(err, app.ErrResourceNotFound) {
		t.Fatalf("期望 ErrResourceNotFound，实际 %v", err)
	}
	// 会话仍然可用：ping 有回应。
	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 9})
	if pong := readOp(t, reader, "pong"); pong["ts_ms"] != float64(9) {
		t.Fatalf("会话应继续可用: %v", pong)
	}
}

// 未授予能力位：平台侧 403 语义错误，不下发帧。
func TestTunnelPublishRequiresScope(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, _ := dataPlaneLogin(t, pki, h, readOnlyManifest)
	defer func() { _ = conn.Close() }()

	err := h.server.Publish(context.Background(), "robot-1", "/cmd_vel_limited", json.RawMessage(`{"linear":{"x":0.1}}`))
	if !errors.Is(err, app.ErrScopeDenied) {
		t.Fatalf("期望 ErrScopeDenied，实际 %v", err)
	}
	// 清单里没有的资源同样按资源不存在处理。
	err = h.server.Publish(context.Background(), "robot-1", "/unknown_topic", json.RawMessage(`{}`))
	if !errors.Is(err, app.ErrResourceNotFound) {
		t.Fatalf("期望 ErrResourceNotFound，实际 %v", err)
	}
}

// 发布成功路径 + 设备拒绝透传。
func TestTunnelPublishFlowAndDeviceRejection(t *testing.T) {
	pki, h, _ := newHarness(t)
	conn, reader := dataPlaneLogin(t, pki, h, dataPlaneManifest)
	defer func() { _ = conn.Close() }()

	errCh := make(chan error, 1)
	go func() {
		errCh <- h.server.Publish(context.Background(), "robot-1", "/cmd_vel_limited", json.RawMessage(`{"linear":{"x":0.1},"generation":2}`))
	}()
	frame := readOp(t, reader, "publish")
	if frame["topic"] != "/cmd_vel_limited" {
		t.Fatalf("发布话题错误: %v", frame["topic"])
	}
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "id": frame["id"], "data": map[string]any{}})
	if err := <-errCh; err != nil {
		t.Fatalf("发布失败: %v", err)
	}

	errCh = make(chan error, 1)
	go func() {
		errCh <- h.server.CallService(context.Background(), "robot-1", "/stand_up", nil)
	}()
	call := readOp(t, reader, "call_service")
	if call["service"] != "/stand_up" {
		t.Fatalf("服务名错误: %v", call["service"])
	}
	writeLine(t, conn, map[string]any{"op": "status", "level": "error", "msg": "mode_locked", "code": "mode_locked", "id": call["id"]})
	err := <-errCh
	var reject *app.DeviceRejectError
	if !errors.As(err, &reject) || reject.Code != "mode_locked" {
		t.Fatalf("应透传设备失败码，实际 %v", err)
	}
}

// 设备不应答：超时错误，且不自动重发（只下发一次帧）。
func TestTunnelRequestTimeout(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{RobotID: "robot-1", Version: "v1", JWKS: `{"keys":[{"kid":"k1","kty":"EC"}]}`, UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	h := startTunnelWith(t, pki, devices, keys, func(opts *Options) {
		opts.RequestTimeout = 150 * time.Millisecond
	})
	conn, reader := dataPlaneLogin(t, pki, h, dataPlaneManifest)
	defer func() { _ = conn.Close() }()

	err := h.server.Subscribe(context.Background(), "robot-1", "/battery_state", 100)
	if !errors.Is(err, app.ErrDeviceTimeout) {
		t.Fatalf("期望 ErrDeviceTimeout，实际 %v", err)
	}
	// 超时后不得补发：再读一帧应该是 ping 的回执，而不是第二个 subscribe。
	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 5})
	next := readOp(t, reader, "pong")
	if next["ts_ms"] != float64(5) {
		t.Fatalf("超时后不应补发订阅: %v", next)
	}
}

// 未订阅就推遥测：按 unsubscribed 丢弃；订阅后正常落缓存。
func TestTunnelTelemetryDropReasons(t *testing.T) {
	metrics := &recordingMetrics{}
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{RobotID: "robot-1", Version: "v1", JWKS: `{"keys":[{"kid":"k1","kty":"EC"}]}`, UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	h := startTunnelWith(t, pki, devices, keys, func(opts *Options) { opts.Metrics = metrics })
	conn, reader := dataPlaneLogin(t, pki, h, dataPlaneManifest)
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "publish", "topic": "/battery_state", "msg": map[string]any{"percentage": 0.5}})
	waitFor(t, 2*time.Second, func() bool { return metrics.droppedFor("unsubscribed") == 1 }, "未订阅应记为 unsubscribed")
	if samples, _ := h.server.Telemetry("robot-1", nil); len(samples) != 0 {
		t.Fatalf("未订阅不应落缓存: %+v", samples)
	}

	errCh := make(chan error, 1)
	go func() { errCh <- h.server.Subscribe(context.Background(), "robot-1", "/battery_state", 100) }()
	frame := readOp(t, reader, "subscribe")
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "id": frame["id"]})
	if err := <-errCh; err != nil {
		t.Fatalf("订阅失败: %v", err)
	}
	writeLine(t, conn, map[string]any{"op": "publish", "topic": "/battery_state", "msg": map[string]any{"percentage": 0.7}})
	waitFor(t, 2*time.Second, func() bool { return metrics.telemetryCount() == 1 }, "订阅后应计入遥测")

	// 畸形遥测（msg 不是对象）单独计数，不误判成 unsubscribed。
	writeLine(t, conn, map[string]any{"op": "publish", "topic": "/battery_state", "msg": "not-an-object"})
	waitFor(t, 2*time.Second, func() bool { return metrics.droppedFor("malformed") == 1 }, "畸形遥测应单独计数")
}

// 退订后停推：新遥测按 unsubscribed 丢弃，缓存保留旧值。
func TestTunnelUnsubscribeStopsTelemetry(t *testing.T) {
	metrics := &recordingMetrics{}
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{RobotID: "robot-1", Version: "v1", JWKS: `{"keys":[{"kid":"k1","kty":"EC"}]}`, UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	h := startTunnelWith(t, pki, devices, keys, func(opts *Options) { opts.Metrics = metrics })
	conn, reader := dataPlaneLogin(t, pki, h, dataPlaneManifest)
	defer func() { _ = conn.Close() }()

	errCh := make(chan error, 1)
	go func() { errCh <- h.server.Subscribe(context.Background(), "robot-1", "/battery_state", 100) }()
	sub := readOp(t, reader, "subscribe")
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "id": sub["id"]})
	if err := <-errCh; err != nil {
		t.Fatalf("订阅失败: %v", err)
	}

	errCh = make(chan error, 1)
	go func() { errCh <- h.server.Unsubscribe(context.Background(), "robot-1", "/battery_state") }()
	unsub := readOp(t, reader, "unsubscribe")
	writeLine(t, conn, map[string]any{"op": "status", "level": "info", "msg": "ok", "id": unsub["id"]})
	if err := <-errCh; err != nil {
		t.Fatalf("退订失败: %v", err)
	}
	if subs := h.server.Subscriptions("robot-1"); len(subs) != 0 {
		t.Fatalf("退订后不应有登记: %v", subs)
	}

	writeLine(t, conn, map[string]any{"op": "publish", "topic": "/battery_state", "msg": map[string]any{"percentage": 0.1}})
	waitFor(t, 2*time.Second, func() bool { return metrics.droppedFor("unsubscribed") == 1 }, "退订后应丢弃")
}

// GA-10：登录上报的版本矩阵必须写穿到台账仓储（不只是进程内存）。
func TestTunnelPersistsFirmwareLedger(t *testing.T) {
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{RobotID: "robot-1", Version: "v1", JWKS: `{"keys":[{"kid":"k1","kty":"EC"}]}`, UpdatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	repo := memory.NewDeviceLedgerRepository()
	ledger, err := app.NewDeviceFirmwareLedgerWithRepository(repo)
	if err != nil {
		t.Fatalf("构造台账失败: %v", err)
	}
	h := startTunnelWith(t, pki, devices, keys, func(opts *Options) { opts.Ledger = ledger })

	conn, _ := loginTunnel(t, pki, h, map[string]any{
		"op": "tunnel_hello", "robot_id": "robot-1",
		"firmware_version": "0.1.0", "ros_profile": "rk3588", "ros_distro": "humble",
	})
	defer func() { _ = conn.Close() }()

	entry, err := repo.Get(context.Background(), "robot-1")
	if err != nil {
		t.Fatalf("台账仓储应有记录: %v", err)
	}
	if entry.FirmwareVersion != "0.1.0" || !entry.FirmwareKnown || entry.ROSProfile != "rk3588" || entry.ROSDistro != "humble" {
		t.Fatalf("台账字段错误: %+v", entry)
	}
}

// ---- GA-12 会话位置登记 ---------------------------------------------------

// countingSessionRepo 统计注册表写入次数，并可注入写失败。
type countingSessionRepo struct {
	inner      domain.TunnelSessionRepository
	mu         sync.Mutex
	upserts    int
	failUpsert bool
}

func (r *countingSessionRepo) Upsert(ctx context.Context, record domain.TunnelSessionRecord) error {
	r.mu.Lock()
	r.upserts++
	fail := r.failUpsert
	r.mu.Unlock()
	if fail {
		return errors.New("registry unavailable")
	}
	return r.inner.Upsert(ctx, record)
}

func (r *countingSessionRepo) Renew(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	return r.inner.Renew(ctx, record)
}

func (r *countingSessionRepo) InsertIfAbsent(ctx context.Context, record domain.TunnelSessionRecord) (bool, error) {
	return r.inner.InsertIfAbsent(ctx, record)
}

func (r *countingSessionRepo) Delete(ctx context.Context, robotID string, generation int64) (bool, error) {
	return r.inner.Delete(ctx, robotID, generation)
}

func (r *countingSessionRepo) Lookup(ctx context.Context, robotID string, now time.Time) (domain.TunnelSessionRecord, error) {
	return r.inner.Lookup(ctx, robotID, now)
}

func (r *countingSessionRepo) SweepExpired(ctx context.Context, before time.Time, limit int) (int, error) {
	return r.inner.SweepExpired(ctx, before, limit)
}

func (r *countingSessionRepo) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.upserts
}

func newAffinityHarness(t *testing.T, repo domain.TunnelSessionRepository) (*harness, *testPKI) {
	t.Helper()
	affinity, err := app.NewSessionAffinity(repo, "robot-tunnel-0", "10.0.0.7")
	if err != nil {
		t.Fatalf("构造亲和失败: %v", err)
	}
	pki := newTestPKI(t)
	devices, _ := registeredDevice(t, pki, "robot-1")
	keys := newFakeKeys()
	if err := keys.Put(domain.KeySet{
		RobotID: "robot-1", Version: "v1",
		JWKS: `{"keys":[{"kid":"k1","kty":"EC"}]}`, UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	h := startTunnelWith(t, pki, devices, keys, func(opts *Options) { opts.Affinity = affinity })
	return h, pki
}

func TestTunnelReplacementKeepsNewSession(t *testing.T) {
	repo := memory.NewTunnelSessionRepository()
	h, pki := newAffinityHarness(t, repo)
	first, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = first.Close() }()
	old, err := repo.Lookup(context.Background(), "robot-1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	second, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = second.Close() }()
	if err := h.server.affinity.Unregister(context.Background(), "robot-1", old.Generation); err != nil {
		t.Fatal(err)
	}
	writeLine(t, second, map[string]any{"op": "ping", "ts_ms": 17})
	if pong := readOp(t, reader, "pong"); pong["ts_ms"] != float64(17) {
		t.Fatalf("新会话心跳失败: %v", pong)
	}
	current, err := repo.Lookup(context.Background(), "robot-1", time.Now())
	if err != nil || current.Generation == old.Generation {
		t.Fatalf("旧连接退出抹掉新位置: %+v %v", current, err)
	}
	if state, found := h.server.Session("robot-1"); !found || !state.Connected {
		t.Fatal("旧连接清理不得移除新会话")
	}
}

func TestTunnelRegistersSessionLocation(t *testing.T) {
	repo := memory.NewTunnelSessionRepository()
	h, pki := newAffinityHarness(t, repo)
	conn, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	waitFor(t, 2*time.Second, func() bool {
		_, err := repo.Lookup(context.Background(), "robot-1", time.Now().UTC())
		return err == nil
	}, "登录后注册表应有记录")
	record, err := repo.Lookup(context.Background(), "robot-1", time.Now().UTC())
	if err != nil {
		t.Fatalf("查询失败: %v", err)
	}
	if record.PodName != "robot-tunnel-0" || record.PodIP != "10.0.0.7" {
		t.Fatalf("记录应带 pod 身份: %+v", record)
	}
}

func TestTunnelUnregistersOnDisconnect(t *testing.T) {
	repo := memory.NewTunnelSessionRepository()
	h, pki := newAffinityHarness(t, repo)
	conn, _ := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	waitFor(t, 2*time.Second, func() bool {
		_, err := repo.Lookup(context.Background(), "robot-1", time.Now().UTC())
		return err == nil
	}, "登录后注册表应有记录")

	_ = conn.Close()
	waitFor(t, 3*time.Second, func() bool {
		_, err := repo.Lookup(context.Background(), "robot-1", time.Now().UTC())
		return errors.Is(err, domain.ErrSessionRecordNotFound)
	}, "断开后登记应被删除")
}

// 心跳续期按 30s 节流：窗口内连发 ping 不应产生额外写入。
func TestTunnelRenewsAffinityOnPingThrottled(t *testing.T) {
	repo := &countingSessionRepo{inner: memory.NewTunnelSessionRepository()}
	h, pki := newAffinityHarness(t, repo)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	waitFor(t, 2*time.Second, func() bool { return repo.count() == 1 }, "登录应写入一次")
	for i := 0; i < 3; i++ {
		writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 100 + i})
		if pong := readOp(t, reader, "pong"); pong == nil {
			t.Fatal("应回 pong")
		}
	}
	if got := repo.count(); got != 1 {
		t.Fatalf("节流窗口内不应重复写库，实际写入 %d 次", got)
	}
}

// 注册表写失败不阻断登录：设备仍能拿到密钥并得到心跳回应。
func TestTunnelAffinityWriteFailureKeepsSession(t *testing.T) {
	repo := &countingSessionRepo{inner: memory.NewTunnelSessionRepository(), failUpsert: true}
	h, pki := newAffinityHarness(t, repo)
	conn, reader := loginTunnel(t, pki, h, map[string]any{"op": "tunnel_hello", "robot_id": "robot-1"})
	defer func() { _ = conn.Close() }()

	writeLine(t, conn, map[string]any{"op": "ping", "ts_ms": 7})
	if pong := readOp(t, reader, "pong"); pong["ts_ms"] != float64(7) {
		t.Fatalf("写注册表失败不应影响会话: %v", pong)
	}
	if repo.count() == 0 {
		t.Fatal("应至少尝试写入一次")
	}
}
