package secretruntime

import (
	"context"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/pkg/secretclient"
)

// RobotGatewaySigningKeySecretName 是机器人网关签发私钥在配置中心的密钥名。
const RobotGatewaySigningKeySecretName = "robotgateway.signing.private_key"

// ResolveRobotGatewaySigningKey 从 secretclient 解析机器人网关 ES256 私钥 PEM。
func ResolveRobotGatewaySigningKey(ctx context.Context, env string, client *secretclient.Client) (string, error) {
	if client == nil || strings.TrimSpace(env) == "" {
		return "", fmt.Errorf("secretruntime: robotgateway signing secret client and env are required")
	}
	value, err := client.Resolve(ctx, strings.TrimSpace(env), "robotgateway", RobotGatewaySigningKeySecretName)
	if err != nil {
		return "", fmt.Errorf("secretruntime: resolve %s: %w", RobotGatewaySigningKeySecretName, err)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("secretruntime: %s resolved empty", RobotGatewaySigningKeySecretName)
	}
	return value, nil
}
