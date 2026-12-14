package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	iamconfig "github.com/admin-frame/admin-frame/internal/iam/config"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
)

// 各模块字段声明归属对应 config.FieldSpecs；本文件负责显式装配注册。
//
// 规则（CONFIG_STANDARDS CFG-07 / 模块字段规划 M2）：
//   - 只登记允许进入配置中心的键；DB DSN 与部署身份不登记；
//   - 模块声明由各域 config 包拥有，配置中心在 Platform() 装配边界显式注册。
const (
	// NamespacePlatform 是进程级平台配置命名空间。
	NamespacePlatform = "platform"
	// NamespaceIAM 是 IAM 治理配置命名空间。
	NamespaceIAM = "iam"
)

// YAMLPath 返回配置键对应的文件路径；无别名时与键一致。
func YAMLPath(key string) string {
	if path, ok := ValueAliases()[key]; ok {
		return path
	}
	return key
}

// ValueAliases 返回平台字段绑定别名，供 pkg/config 装载器应用快照覆盖。
func ValueAliases() map[string]string {
	return platformconfig.ValueAliases()
}

// Platform 在装配边界显式注册各模块声明。
func Platform() (*Registry, error) {
	registry := NewRegistry()
	groups := [][]domain.KeySpec{
		platformSpecs(),
		iamSpecs(),
		identityKeySpecs(),
		auditKeySpecs(),
		tenantKeySpecs(),
		notificationKeySpecs(),
		robotGatewayKeySpecs(),
		filestoreKeySpecs(),
	}
	for _, specs := range groups {
		if err := registry.Register(specs...); err != nil {
			return nil, err
		}
	}
	return registry, nil
}

// platformSpecs adapts declarations owned by the platform config package.
func platformSpecs() []domain.KeySpec {
	return adaptFields(platformconfig.FieldSpecs())
}

// iamSpecs adapts declarations owned by the IAM module.
//
// Exclusion: breakglass.allowed_subjects remains a deploy-side subject allowlist.
func iamSpecs() []domain.KeySpec {
	return adaptFields(iamconfig.FieldSpecs())
}
