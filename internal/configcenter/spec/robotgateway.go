package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	robotgatewayconfig "github.com/admin-frame/admin-frame/internal/robotgateway/config"
)

// NamespaceRobotGateway 是机器人网关配置命名空间。
const NamespaceRobotGateway = "robotgateway"

// robotGatewayKeySpecs adapts declarations owned by the robotgateway module.
func robotGatewayKeySpecs() []domain.KeySpec {
	return adaptFields(robotgatewayconfig.FieldSpecs())
}
