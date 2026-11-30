package secretruntime

import (
	"context"
	"fmt"
	"strings"

	"github.com/admin-frame/admin-frame/pkg/secretclient"
)

const RobotGatewaySigningKeySecretName = "robotgateway.signing.private_key" //nolint:gosec // G101: 配置中心密钥名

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
