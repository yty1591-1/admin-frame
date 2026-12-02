package config

import (
	"strings"
	"testing"
	"time"
)

func validConfig() Config {
	return Config{
		Token:   TokenConfig{Issuer: "admin-frame", MaxTTL: 5 * time.Minute},
		Signing: SigningConfig{KID: "v1"},
		Tunnel:  TunnelConfig{Enabled: true, ListenAddr: ":9443", ClientCARef: "robotgateway.tunnel.client_ca"},
	}
}

func TestValidateAcceptsCompleteConfig(t *testing.T) {
	cfg := validConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateRejectsInvalidTokenTTL(t *testing.T) {
	cfg := validConfig()
	cfg.Token.MaxTTL = 48 * time.Hour
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for ttl > 24h")
	}
}

// 通用校验不得要求设备 CA：admin-api / c-api / worker 不启动隧道，
// 强制 client_ca_ref 会让所有进程在缺该密钥时无法启动。
func TestValidateDoesNotRequireTunnelCA(t *testing.T) {
	cfg := validConfig()
	cfg.Tunnel = TunnelConfig{}
	cfg.ApplyDefaults()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("通用校验不应要求隧道 CA: %v", err)
	}
}

func TestValidateTunnelRejectsMalformedAddr(t *testing.T) {
	cfg := validConfig()
	cfg.Tunnel.ListenAddr = "9443"
	if err := cfg.ValidateTunnel("staging"); err == nil {
		t.Fatal("expected error for addr without port")
	} else if !strings.Contains(err.Error(), "host:port") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateTunnelRejectsEmptyAddr(t *testing.T) {
	cfg := validConfig()
	cfg.Tunnel.ListenAddr = "  "
	if err := cfg.ValidateTunnel("staging"); err == nil {
		t.Fatal("expected error for empty listen_addr")
	}
}

// 生产环境缺设备 CA 必须启动失败：空 CA 池会让 RequireAndVerifyClientCert
// 拒绝一切客户端，属于「看起来启动了但完全不可用」，比启动失败更难排查。
func TestValidateTunnelRequiresClientCAOutsideLocal(t *testing.T) {
	// 该判定会读 ROBOT_TUNNEL_CLIENT_CA_FILE，必须显式清空，否则在配了
	// 文件来源的机器上这条用例会静默失效（测不到缺 CA 的拒绝路径）。
	t.Setenv(RobotTunnelClientCAFileEnv, "")
	cfg := validConfig()
	cfg.Tunnel.ClientCARef = ""
	for _, env := range []string{"staging", "prod", ""} {
		if err := cfg.ValidateTunnel(env); err == nil {
			t.Fatalf("env=%q 缺少 client_ca_ref 时应报错", env)
		}
	}
	for _, env := range []string{"local", "dev", "test"} {
		if err := cfg.ValidateTunnel(env); err != nil {
			t.Fatalf("env=%q 允许缺省 client_ca_ref，实际报错: %v", env, err)
		}
	}
}

// 设备 CA 也可以来自挂载文件：此时 client_ca_ref 可以为空，prod 照样能启动。
// 两个来源都没有才拒绝——这才是 fail-closed 的正确边界。
func TestValidateTunnelAcceptsClientCAFile(t *testing.T) {
	t.Setenv(RobotTunnelClientCAFileEnv, "/certs/device-ca.crt")
	cfg := validConfig()
	cfg.Tunnel.ClientCARef = ""
	for _, env := range []string{"prod", "staging", "local"} {
		if err := cfg.ValidateTunnel(env); err != nil {
			t.Fatalf("env=%q 配了 CA 文件应通过，实际报错: %v", env, err)
		}
	}
	// 空白值不算配置：只有空白字符时仍按「未提供」处理。
	t.Setenv(RobotTunnelClientCAFileEnv, "   ")
	if err := cfg.ValidateTunnel("prod"); err == nil {
		t.Fatal("CA 文件变量为空白时应视为未配置")
	}
}

func TestTunnelEnabled(t *testing.T) {
	cfg := validConfig()
	if !cfg.TunnelEnabled() {
		t.Fatal("enabled=true 且 listen_addr 非空应视为启用")
	}
	// 默认值总会填 listen_addr，因此启用与否必须由显式开关决定，
	// 否则每个进程都会去抢 :9443。
	cfg.Tunnel.Enabled = false
	if cfg.TunnelEnabled() {
		t.Fatal("enabled=false 时不应启用隧道")
	}
	cfg.Tunnel.Enabled = true
	cfg.Tunnel.ListenAddr = " "
	if cfg.TunnelEnabled() {
		t.Fatal("空白 listen_addr 应视为未启用")
	}
}

func TestApplyDefaultsFillsTunnelAddr(t *testing.T) {
	var cfg Config
	cfg.ApplyDefaults()
	if cfg.Tunnel.ListenAddr != ":9443" {
		t.Fatalf("listen_addr=%q", cfg.Tunnel.ListenAddr)
	}
	if cfg.Signing.KID != "v1" || cfg.Token.MaxTTL != 5*time.Minute {
		t.Fatalf("defaults not applied: %+v", cfg)
	}
	// 默认不开启监听：端口占用是显式的部署决策。
	if cfg.TunnelEnabled() {
		t.Fatal("默认不应启用隧道监听")
	}
}
