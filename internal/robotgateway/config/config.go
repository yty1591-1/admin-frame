// Package config 是机器人网关的运行时配置结构与启动期校验。
package config

import (
	"fmt"
	"net"
	"os"
	"strings"
	"time"
)

// Config 聚合令牌签发、签名与 mTLS 隧道相关配置。
type Config struct {
	Token   TokenConfig   `yaml:"token"`
	Signing SigningConfig `yaml:"signing"`
	Tunnel  TunnelConfig  `yaml:"tunnel"`
}

// TokenConfig 定义访问令牌的发行方与最长有效期。
type TokenConfig struct {
	Issuer string        `yaml:"issuer"`
	MaxTTL time.Duration `yaml:"max_ttl"`
}

// SigningConfig 定义 JWT 签名密钥版本与私钥来源。
type SigningConfig struct {
	KID           string `yaml:"kid"`
	PrivateKeyRef string `yaml:"private_key_ref"`
	PrivateKey    string `yaml:"private_key"`
}

// TunnelConfig 定义设备 mTLS 隧道监听的开关、地址与客户端 CA。
type TunnelConfig struct {
	// Enabled 显式声明是否启动 mTLS 隧道监听。
	//
	// 不能靠 listen_addr 非空推断：listen_addr 有默认值，若以「非空即启用」
	// 判定，B 端 / C 端 / worker 这些不承载隧道的进程会在缺设备 CA 时启动失败。
	Enabled     bool   `yaml:"enabled"`
	ListenAddr  string `yaml:"listen_addr"`
	ClientCARef string `yaml:"client_ca_ref"`
}

// ApplyDefaults 为未显式配置的字段填充默认值。
func (c *Config) ApplyDefaults() {
	if c == nil {
		return
	}
	if strings.TrimSpace(c.Token.Issuer) == "" {
		c.Token.Issuer = "admin-frame"
	}
	if c.Token.MaxTTL <= 0 {
		c.Token.MaxTTL = 5 * time.Minute
	}
	if strings.TrimSpace(c.Signing.KID) == "" {
		c.Signing.KID = "v1"
	}
	if strings.TrimSpace(c.Tunnel.ListenAddr) == "" {
		c.Tunnel.ListenAddr = ":9443"
	}
}

// Validate 校验与部署环境无关的部分，供全部进程共用。
//
// 这里刻意不要求 client_ca_ref：admin-api / c-api / worker 不启动隧道，
// 若在通用校验里强制设备 CA，任何进程都会在缺该密钥时无法启动。
// 隧道专属约束由 ValidateTunnel 在真正装配监听前执行（fail-closed 位置正确）。
func (c Config) Validate() error {
	if strings.TrimSpace(c.Token.Issuer) == "" || c.Token.MaxTTL <= 0 || c.Token.MaxTTL > 24*time.Hour {
		return fmt.Errorf("robotgateway: invalid token configuration")
	}
	if strings.TrimSpace(c.Signing.KID) == "" || strings.ContainsAny(c.Signing.KID, " \t\r\n") {
		return fmt.Errorf("robotgateway: invalid signing kid")
	}
	return validateListenAddr(c.Tunnel.ListenAddr)
}

// ValidateTunnel 校验隧道监听配置，仅在确认要启动隧道时调用。
//
// 非本地环境强制要求 client_ca_ref：没有设备 CA 就无法验证客户端证书，
// 此时监听 0.0.0.0 会让任何持有任意证书的客户端都能建立连接，
// 属于必须拦在启动期的问题，而不是运行期静默拒绝全部连接。
func (c Config) ValidateTunnel(env string) error {
	if err := validateListenAddr(c.Tunnel.ListenAddr); err != nil {
		return err
	}
	// 设备 CA 有两个显式来源：密钥子域引用，或已挂载的 CA 证书文件。
	// 二者都没有时，监听 0.0.0.0 会让任意持证客户端都能建连，必须拦在启动期。
	// 本地环境豁免只为「无密钥依赖的单测 / 纯协议调试」，prod 侧两者必居其一。
	if strings.TrimSpace(c.Tunnel.ClientCARef) == "" && !tunnelClientCAFromFile() && !isLocalEnv(env) {
		return fmt.Errorf("robotgateway: tunnel client_ca_ref or %s is required in env=%s",
			RobotTunnelClientCAFileEnv, env)
	}
	return nil
}

// RobotTunnelClientCAFileEnv 是设备 CA 证书文件路径的环境变量名。
//
// 与 secretruntime 的同名常量保持一致（config 包不依赖传输层，因此这里
// 单独定义而不是 import）；改名前请同步 cmd/internal/secretruntime。
const RobotTunnelClientCAFileEnv = "ROBOT_TUNNEL_CLIENT_CA_FILE"

// tunnelClientCAFromFile 判断是否配置了文件形式的设备 CA。
func tunnelClientCAFromFile() bool {
	return strings.TrimSpace(os.Getenv(RobotTunnelClientCAFileEnv)) != ""
}

// TunnelEnabled 表示是否应启动隧道监听：必须显式开启且监听地址可用。
func (c Config) TunnelEnabled() bool {
	return c.Tunnel.Enabled && strings.TrimSpace(c.Tunnel.ListenAddr) != ""
}

func validateListenAddr(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fmt.Errorf("robotgateway: tunnel listen_addr is required")
	}
	if _, _, err := net.SplitHostPort(addr); err != nil {
		return fmt.Errorf("robotgateway: tunnel listen_addr %q is not host:port: %w", addr, err)
	}
	return nil
}

func isLocalEnv(env string) bool {
	switch env {
	case "local", "test", "dev":
		return true
	}
	return false
}
