package robotgatewayruntime

import (
	"os"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/app"
)

// devEnv 判断是否允许退回内存仓储。
//
// 与既有装配口径一致：显式 memory 驱动，或本地 / 测试 / 开发环境；
// 其余环境必须拿到持久化数据库，否则密钥版本会随进程重启丢失。
func devEnv(env, driver string) bool {
	switch env {
	case "local", "test", "dev":
		return true
	}
	return driver == "memory"
}

func installOptionsFrom(opts Options) app.InstallOptions {
	baseURL := strings.TrimSpace(opts.InstallPublicBaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("ROBOT_INSTALL_PUBLIC_BASE_URL"))
	}
	mirror := strings.TrimSpace(opts.InstallMirrorBase)
	if mirror == "" {
		mirror = strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_MIRROR_BASE"))
	}
	artifact := app.InstallArtifactConfig{
		Version:     strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_VERSION")),
		ArtifactURL: strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_URL")),
		SHA256:      strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_SHA256")),
		Sig:         strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_SIG")),
		MinVersion:  strings.TrimSpace(os.Getenv("ROBOT_INSTALL_MIN_VERSION")),
		ForceUpdate: envTruthy(os.Getenv("ROBOT_INSTALL_FORCE_UPDATE")),
		Arch:        strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_ARCH")),
		OS:          strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_OS")),
	}
	if opts.InstallArtifact != nil {
		artifact = *opts.InstallArtifact
	}
	stage0 := app.Stage0CommandConfig{
		ScriptURL:        strings.TrimSpace(os.Getenv("ROBOT_INSTALL_STAGE0_SCRIPT_URL")),
		ArtifactBase:     strings.TrimSpace(os.Getenv("ROBOT_INSTALL_BOOTSTRAP_BASE_URL")),
		TunnelEndpoint:   strings.TrimSpace(os.Getenv("ROBOT_INSTALL_TUNNEL_ENDPOINT")),
		TunnelServerName: strings.TrimSpace(os.Getenv("ROBOT_INSTALL_TUNNEL_SERVER_NAME")),
		GatewayVersion:   strings.TrimSpace(os.Getenv("ROBOT_INSTALL_ARTIFACT_VERSION")),
		FactoryCABase:    strings.TrimSpace(os.Getenv("ROBOT_INSTALL_FACTORY_CA_BASE")),
	}
	return app.InstallOptions{
		PublicBaseURL: baseURL,
		MirrorBase:    mirror,
		Artifact:      artifact,
		Stage0:        stage0,
	}
}

func envTruthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}
