package app

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

const defaultTunnelPort = "9443"

// buildStage0Command 组装机端 Stage-0 一键命令；缺 script/artifact 基址时返回空。
func buildStage0Command(cfg Stage0CommandConfig, publicBaseURL, artifactVersion, bootstrapURL string) (string, bool) {
	script := strings.TrimSpace(cfg.ScriptURL)
	artifactBase := strings.TrimRight(strings.TrimSpace(cfg.ArtifactBase), "/")
	if script == "" || artifactBase == "" {
		return "", false
	}
	bootstrapURL = strings.TrimSpace(bootstrapURL)
	if bootstrapURL == "" {
		return "", false
	}

	endpoint := strings.TrimSpace(cfg.TunnelEndpoint)
	if endpoint == "" {
		endpoint = deriveTunnelEndpoint(publicBaseURL)
	}
	if endpoint == "" || !strings.Contains(endpoint, ":") {
		return "", false
	}

	version := strings.TrimSpace(cfg.GatewayVersion)
	if version == "" {
		version = strings.TrimSpace(artifactVersion)
	}
	if version == "" {
		return "", false
	}

	factoryCABase := strings.TrimRight(strings.TrimSpace(cfg.FactoryCABase), "/")
	if factoryCABase == "" {
		factoryCABase = deriveFactoryCABase(artifactBase)
	}

	var b strings.Builder
	b.WriteString("curl -fsSL ")
	b.WriteString(shellSingleQuote(script))
	b.WriteString(" | sudo bash -s -- \\\n")
	b.WriteString("  --artifact-base ")
	b.WriteString(shellSingleQuote(artifactBase))
	b.WriteString(" \\\n")
	b.WriteString("  --bootstrap-url ")
	b.WriteString(shellSingleQuote(bootstrapURL))
	b.WriteString(" \\\n")
	b.WriteString("  --tunnel-endpoint ")
	b.WriteString(shellSingleQuote(endpoint))
	b.WriteString(" \\\n")
	if sni := strings.TrimSpace(cfg.TunnelServerName); sni != "" {
		b.WriteString("  --tunnel-server-name ")
		b.WriteString(shellSingleQuote(sni))
		b.WriteString(" \\\n")
	}
	if factoryCABase != "" {
		b.WriteString("  --factory-ca-base ")
		b.WriteString(shellSingleQuote(factoryCABase))
		b.WriteString(" \\\n")
	}
	b.WriteString("  --gateway-version ")
	b.WriteString(shellSingleQuote(version))
	return b.String(), true
}

// deriveFactoryCABase：http://host:8765/0.1.0 → http://host:8765/factory-ca
func deriveFactoryCABase(artifactBase string) string {
	base := strings.TrimRight(strings.TrimSpace(artifactBase), "/")
	if base == "" {
		return ""
	}
	u, err := url.Parse(base)
	if err != nil || u.Scheme == "" || u.Host == "" {
		// 非 URL 时按路径剥最后一段
		if i := strings.LastIndex(base, "/"); i > 0 {
			return base[:i] + "/factory-ca"
		}
		return ""
	}
	p := strings.TrimRight(u.Path, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		u.Path = p[:i] + "/factory-ca"
	} else {
		u.Path = "/factory-ca"
	}
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func deriveTunnelEndpoint(publicBaseURL string) string {
	raw := strings.TrimSpace(publicBaseURL)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	host := u.Hostname()
	if host == "" {
		return ""
	}
	// IPv6 需要方括号
	if strings.Contains(host, ":") {
		return net.JoinHostPort(host, defaultTunnelPort)
	}
	return fmt.Sprintf("%s:%s", host, defaultTunnelPort)
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// InstallOptions 控制安装签发、引导清单与发版元数据。
type InstallOptions struct {
	// PublicBaseURL 是机端可访问的安装 HTTP 基址（拼 bootstrap URL）。
	PublicBaseURL string
	// MirrorBase 非空时改写 manifest.artifact_url 到镜像前缀（混合发版 1C）。
	MirrorBase string
	// Artifact 是默认发版元数据；字段不全时 Manifest 返回不可用。
	Artifact InstallArtifactConfig
	// Progress 为空时 Progress/InstallStatus 中的进度部分不可用。
	Progress domain.InstallProgressRepository
	// Stage0 控制签发响应中的一键命令组装；ScriptURL 与 ArtifactBase 皆空则不生成。
	Stage0 Stage0CommandConfig
}

// Stage0CommandConfig 描述 Admin 签发时组装的 Stage-0 一键命令模板。
type Stage0CommandConfig struct {
	ScriptURL        string // 公开 install.sh，如 https://cdn/robot/install.sh
	ArtifactBase     string // bootstrap 制品目录基址（含 SHA256SUMS）
	TunnelEndpoint   string // host:9443；空则尝试从 PublicBaseURL 推导
	TunnelServerName string // 可选 SNI
	GatewayVersion   string // --gateway-version；可回落 Artifact.Version
	FactoryCABase    string // 联调/产线 CA 目录；空则由 ArtifactBase 推导 <origin>/factory-ca
}

// InstallArtifactConfig 描述一份可下载的 ros_gateway 制品。
type InstallArtifactConfig struct {
	Version     string
	ArtifactURL string
	SHA256      string
	Sig         string
	MinVersion  string
	ForceUpdate bool
	Arch        string
	OS          string
}

// Complete 表示制品配置足以对外提供 manifest。
func (c InstallArtifactConfig) Complete() bool {
	return strings.TrimSpace(c.Version) != "" &&
		strings.TrimSpace(c.ArtifactURL) != "" &&
		len(strings.TrimSpace(c.SHA256)) == 64 &&
		strings.TrimSpace(c.Sig) != ""
}

func (c InstallArtifactConfig) normalizedArch() string {
	arch := strings.ToLower(strings.TrimSpace(c.Arch))
	if arch == "" {
		return "arm64"
	}
	return arch
}

func (c InstallArtifactConfig) normalizedOS() string {
	osName := strings.ToLower(strings.TrimSpace(c.OS))
	if osName == "" {
		return "linux"
	}
	return osName
}

// rewriteArtifactURL 将外仓 URL 的文件名挂到镜像基址下；mirrorBase 空则原样返回。
func rewriteArtifactURL(artifactURL, mirrorBase string) (rewritten string, mirrored bool, err error) {
	artifactURL = strings.TrimSpace(artifactURL)
	mirrorBase = strings.TrimRight(strings.TrimSpace(mirrorBase), "/")
	if mirrorBase == "" {
		return artifactURL, false, nil
	}
	src, err := url.Parse(artifactURL)
	if err != nil || src.Scheme == "" || src.Host == "" {
		return "", false, ErrInstallArtifactUnavailable
	}
	base, err := url.Parse(mirrorBase)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return "", false, ErrInstallArtifactUnavailable
	}
	name := path.Base(src.Path)
	if name == "" || name == "." || name == "/" {
		return "", false, ErrInstallArtifactUnavailable
	}
	base.Path = strings.TrimRight(base.Path, "/") + "/" + name
	base.RawQuery = ""
	base.Fragment = ""
	return base.String(), true, nil
}
