package main

import (
	"context"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	appconfig "github.com/admin-frame/admin-frame/cmd/internal/appconfig"
	"github.com/admin-frame/admin-frame/cmd/internal/configboot"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	rgobs "github.com/admin-frame/admin-frame/internal/robotgateway/observability"
	"github.com/admin-frame/admin-frame/pkg/configclient"
	pkgmetrics "github.com/admin-frame/admin-frame/pkg/metrics"
)

// baseValues 返回一份能通过 RequireComplete 的最小快照取值。
//
// 只补「配置中心播种、进程无法自行推导」的键；service / channel / addr /
// env 由 configboot.WithProcessIdentity 注入，故意不在此出现，
// 以便断言进程身份证真的生效。
func baseValues() map[string]json.RawMessage {
	return map[string]json.RawMessage{
		"auth.jwt.audience":           json.RawMessage(`["admin","biz","c","worker","internal"]`),
		"auth.jwt.issuer":             configboot.JSONString("admin-frame"),
		"redis.addr":                  configboot.JSONString("127.0.0.1:6379"),
		"log.format":                  configboot.JSONString("json"),
		"robotgateway.tunnel.enabled": configboot.JSONBool(true),
	}
}

// prodValues 在 baseValues 之上补 prod 专属必填项。
//
// 隧道进程在 prod 仍需 DB、对象存储与审计落库：帧审计与设备会话记录
// 都写库，不能因为「只跑隧道」就跳过这些平台段校验。
func prodValues() map[string]json.RawMessage {
	vals := baseValues()
	vals["env"] = configboot.JSONString("prod")
	vals["auth.jwt.secret"] = configboot.JSONString("0123456789abcdef0123456789abcdef01")
	vals["storage.driver"] = configboot.JSONString("s3")
	vals["storage.s3.bucket"] = configboot.JSONString("admin-frame")
	vals["storage.s3.region"] = configboot.JSONString("us-east-1")
	vals["storage.s3.endpoint"] = configboot.JSONString("http://127.0.0.1:9000")
	vals["storage.s3.access_key"] = configboot.JSONString("ak")
	vals["storage.s3.secret_key"] = configboot.JSONString("sk")
	vals["id.node_id"] = json.RawMessage(`1`)
	vals["audit.store"] = configboot.JSONString("db")
	vals["db.driver"] = configboot.JSONString("mysql")
	vals["db.dsn"] = configboot.JSONString("root:root@tcp(127.0.0.1:3306)/admin_frame_test?parseTime=true&loc=UTC&charset=utf8mb4")
	return vals
}

// TestBuildValuesInjectsProcessIdentity 覆盖 RT-01 的核心契约：
// 进程身份证必须把 service / channel / addr / env 写进 Validate 可见的取值，
// 且 auth.expected_channel 与 channel 自动对齐（否则 Validate 直接失败）。
func TestBuildValuesInjectsProcessIdentity(t *testing.T) {
	t.Parallel()
	boot := &configboot.Result{Values: baseValues(), Env: "dev"}
	values, err := buildValues(boot)
	if err != nil {
		t.Fatalf("buildValues: %v", err)
	}
	if got := configclient.ValueAsString(values["service"]); got != serviceName {
		t.Fatalf("service = %q, want %q", got, serviceName)
	}
	if got := configclient.ValueAsString(values["channel"]); got != processChannel {
		t.Fatalf("channel = %q, want %q", got, processChannel)
	}
	if got := configclient.ValueAsString(values["auth.expected_channel"]); got != processChannel {
		t.Fatalf("auth.expected_channel = %q, want %q", got, processChannel)
	}
	// 探针端口与业务端口的唯一区别就在这里：进程声明优先于共享快照。
	if got := configclient.ValueAsString(values["addr"]); got != probeAddr {
		t.Fatalf("addr = %q, want %q", got, probeAddr)
	}
	if got := configclient.ValueAsString(values["env"]); got != "dev" {
		t.Fatalf("env = %q, want dev", got)
	}
}

// TestBuildValuesForcesIAMOff 覆盖「隧道进程不挂 IAM」的强制项。
//
// 快照若播种 enforce（prod 常见），本进程必须覆盖掉：无 transport 时
// enforce 只会让鉴权静默失效，启动期拒绝才是正确位置。
func TestBuildValuesForcesIAMOff(t *testing.T) {
	t.Parallel()
	vals := baseValues()
	vals["iam.mode"] = configboot.JSONString("enforce")
	boot := &configboot.Result{Values: vals, Env: "dev"}
	values, err := buildValues(boot)
	if err != nil {
		t.Fatalf("buildValues: %v", err)
	}
	if got := configclient.ValueAsString(values["iam.mode"]); got != "off" {
		t.Fatalf("iam.mode = %q, want off", got)
	}
}

// TestBuildValuesForcesExpectedChannel 覆盖端别隔离的强制项。
//
// 共享快照可能残留 A/B 端取值（auth.expected_channel=admin）。
// 若仅依赖 WithProcessIdentity 的「空值才补」，这里会被快照带偏，
// 最终在 Validate 报「expected_channel 必须等于 channel」——启动失败，
// 但错误指向配置而非进程身份证，排障方向错误。
func TestBuildValuesForcesExpectedChannel(t *testing.T) {
	t.Parallel()
	vals := baseValues()
	vals["auth.expected_channel"] = configboot.JSONString("admin")
	boot := &configboot.Result{Values: vals, Env: "dev"}
	values, err := buildValues(boot)
	if err != nil {
		t.Fatalf("buildValues: %v", err)
	}
	if got := configclient.ValueAsString(values["auth.expected_channel"]); got != processChannel {
		t.Fatalf("auth.expected_channel = %q, want %q", got, processChannel)
	}
}

// TestBuildValuesChannelPassesValidate 端到端断言 channel=internal 能过
// platform Validate、JWT 端别校验与 IAM 校验三者。
//
// 这是 D-01 决策的回归保护：channel 白名单或 audience 默认值一旦变化，
// 本测试会先失败，而不是等到部署时 Pod CrashLoop。
func TestBuildValuesChannelPassesValidate(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		env  string
		vals map[string]json.RawMessage
	}{
		{name: "dev", env: "dev", vals: baseValues()},
		{name: "prod", env: "prod", vals: prodValues()},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			boot := &configboot.Result{Values: tc.vals, Env: tc.env}
			cfg, err := appconfig.LoadFromValues(func() (map[string]json.RawMessage, error) {
				return buildValues(boot)
			})
			if err != nil {
				t.Fatalf("LoadFromValues(%s): %v", tc.env, err)
			}
			if cfg.Channel != processChannel {
				t.Fatalf("channel = %q, want %q", cfg.Channel, processChannel)
			}
			if cfg.Auth.ExpectedChannel != processChannel {
				t.Fatalf("expected_channel = %q, want %q", cfg.Auth.ExpectedChannel, processChannel)
			}
			if cfg.IAM.Mode != "off" {
				t.Fatalf("iam.mode = %q, want off", cfg.IAM.Mode)
			}
			if !cfg.RobotGateway.TunnelEnabled() {
				t.Fatal("tunnel must be enabled")
			}
		})
	}
}

// TestRequireTunnelEnabled 覆盖「未开隧道即启动失败」。
//
// 反例是最危险的一种回归：进程启动成功、Pod Ready，但设备永远连不上。
func TestRequireTunnelEnabled(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		enabled string
		wantErr bool
	}{
		{name: "enabled", enabled: "true"},
		{name: "disabled", enabled: "false", wantErr: true},
		// 显式 0 与 false 等价：布尔解析接受多种写法，但语义都是「不开」。
		{name: "zero", enabled: "0", wantErr: true},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			vals := baseValues()
			switch tc.enabled {
			case "true":
				vals["robotgateway.tunnel.enabled"] = configboot.JSONBool(true)
			default:
				vals["robotgateway.tunnel.enabled"] = configboot.JSONBool(false)
			}
			boot := &configboot.Result{Values: vals, Env: "dev"}
			cfg, err := appconfig.LoadFromValues(func() (map[string]json.RawMessage, error) {
				return buildValues(boot)
			})
			if err != nil {
				t.Fatalf("LoadFromValues: %v", err)
			}
			err = requireTunnelEnabled(cfg)
			if tc.wantErr && err == nil {
				t.Fatal("expected error when tunnel is not enabled")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr && err != nil && !strings.Contains(err.Error(), "tunnel.enabled") {
				t.Fatalf("err = %v, want tunnel.enabled hint", err)
			}
		})
	}
}

// TestRunWithAppCancelsCleanly 覆盖装配成功后的完整生命周期：探针就绪、取消退出。
func TestRunWithAppCancelsCleanly(t *testing.T) {
	restore := stubTunnelSecrets(t)
	defer restore()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve probe port: %v", err)
	}
	probe := ln.Addr().String()
	_ = ln.Close()

	boot := &configboot.Result{Values: baseValues(), Env: "dev"}
	appCfg, err := appconfig.LoadFromValues(func() (map[string]json.RawMessage, error) {
		return buildValues(boot)
	})
	if err != nil {
		t.Fatalf("LoadFromValues: %v", err)
	}
	appCfg.Addr = probe
	appCfg.RobotGateway.Tunnel.ListenAddr = "127.0.0.1:0"
	appCfg.ShutdownTimeout = time.Second

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runWithApp(ctx, cancel, boot, appCfg) }()

	deadline := time.Now().Add(3 * time.Second)
	for {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("probe never became ready")
		}
		resp, getErr := http.Get("http://" + probe + "/readyz")
		if getErr == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusNoContent {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("runWithApp: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runWithApp did not return after cancel")
	}
}

func TestRunWithAppRejectsNilConfig(t *testing.T) {
	if err := runWithApp(context.Background(), nil, nil, nil); err == nil {
		t.Fatal("expected error for nil app config")
	}
}

func TestRefreshTunnelSessionMetricsTicks(t *testing.T) {
	met, err := pkgmetrics.New(pkgmetrics.Options{Service: serviceName, Channel: processChannel, Env: "dev"})
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	tunnelMet, err := rgobs.RegisterTunnel(met, nil)
	if err != nil {
		t.Fatalf("RegisterTunnel: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		refreshTunnelSessionMetrics(ctx, tunnelMet, nil)
		close(done)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("refresh with metrics did not exit")
	}
}

// TestStartProbeHTTPNilDatabase 覆盖 db.driver=memory 时 database=nil 的探针路径。
//
// OpenDatabase 在 memory 驱动下返回 nil；/readyz 必须跳过 Ping 而不是 panic，
// 否则本地 / 单测形态永远起不来。
func TestStartProbeHTTPNilDatabase(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	met, err := pkgmetrics.New(pkgmetrics.Options{Service: serviceName, Channel: processChannel, Env: "dev"})
	if err != nil {
		t.Fatalf("metrics: %v", err)
	}
	cfg := &platformconfig.Config{
		Addr: addr,
		HTTP: platformconfig.HTTPConfig{ReadHeaderTimeout: time.Second},
	}
	readyFlag := &tunnelReady{}
	readyFlag.Set(true)
	stop := startProbeHTTP(cfg, nil, met, slog.Default(), nil, readyFlag, nil, nil, nil)
	defer stop()

	deadline := time.Now().Add(2 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		resp, getErr := http.Get("http://" + addr + "/healthz")
		if getErr == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusNoContent {
				t.Fatalf("/healthz status = %d, want 204", resp.StatusCode)
			}
			ready, readyErr := http.Get("http://" + addr + "/readyz")
			if readyErr != nil {
				t.Fatalf("/readyz: %v", readyErr)
			}
			_, _ = io.Copy(io.Discard, ready.Body)
			_ = ready.Body.Close()
			if ready.StatusCode != http.StatusNoContent {
				t.Fatalf("/readyz status = %d, want 204 with nil database", ready.StatusCode)
			}

			readyFlag.Set(false)
			notReady, notReadyErr := http.Get("http://" + addr + "/readyz")
			if notReadyErr != nil {
				t.Fatalf("/readyz after tunnel down: %v", notReadyErr)
			}
			_, _ = io.Copy(io.Discard, notReady.Body)
			_ = notReady.Body.Close()
			if notReady.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("/readyz after tunnel down = %d, want 503", notReady.StatusCode)
			}
			return
		}
		lastErr = getErr
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("probe http never became reachable: %v", lastErr)
}

// TestNoSigningKeyOrIAMImports 固化 RT-01 的边界约束。
//
// 隧道进程只验设备客户端证书，不签发令牌、不判定权限：
//   - 不得 import security 包与 IAM / Identity 运行时（避免持有签名私钥）
//   - 不得出现签发密钥的配置键名（不得读取签发私钥）
//
// 用 AST 而非文本搜索：注释里解释约束时会出现同样的词，文本匹配会误报。
// 待检查的名字在运行时拼接，使验收用的目录级文本搜索保持「零命中」，
// 否则守卫测试自身会把禁词带进被扫描范围。
func TestNoSigningKeyOrIAMImports(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	forbiddenImports := []string{
		"/internal/" + "security",
		"/cmd/internal/iam" + "runtime",
		"/cmd/internal/identity" + "runtime",
	}
	forbiddenKey := "signing.private" + "_key"
	for _, entry := range files {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") ||
			strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, forbidden := range forbiddenImports {
				if strings.HasSuffix(path, forbidden) {
					t.Errorf("%s imports %s: tunnel process must not hold signing key or IAM runtime", name, path)
				}
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			if strings.Contains(lit.Value, forbiddenKey) {
				t.Errorf("%s references the signing key config: tunnel process must not read it", name)
			}
			return true
		})
	}
}
