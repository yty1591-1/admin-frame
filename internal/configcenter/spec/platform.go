package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
)

// 平台字段声明归属 internal/platform/config；本文件负责显式装配注册。
//
// 规则（CONFIG_STANDARDS CFG-07 / 模块字段规划 M2）：
//   - 只登记允许进入配置中心的键；DB DSN 与部署身份不登记；
//   - 平台声明由平台配置包拥有，配置中心在 Platform() 装配边界显式注册；
//   - 未迁移业务域仍由其现有 *KeySpecs 提供，待后续模块切换。
const (
	// NamespacePlatform 是进程级平台配置命名空间。
	NamespacePlatform = "platform"
	// NamespaceIAM 是 IAM 治理配置命名空间。
	NamespaceIAM = "iam"

	ownerIAM = "team-iam"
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
//
// 平台字段来自 platformconfig.FieldSpecs；其余业务域仍由本包现有声明提供，
// 直至对应模块完成迁移。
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

// iamSpecs 返回 IAM 治理键声明；模式由部署显式声明，不播种默认值。
//
// 排除项：breakglass.allowed_subjects 为部署主体白名单（列表值随环境配置）。
func iamSpecs() []domain.KeySpec {
	keys := namespaceSpecs{namespace: NamespaceIAM, owner: ownerIAM}
	return []domain.KeySpec{
		{
			Namespace:   NamespaceIAM,
			Key:         "iam.mode",
			ValueType:   domain.ValueTypeString,
			Description: "IAM 运行模式；空值按 off 处理",
			Owner:       ownerIAM,
			Enum:        []string{"off", "shadow", "enforce"},
		},
		keys.duration("iam.load_timeout", "300ms", "IAM 快照回源 DB 超时上限"),
		keys.enum("iam.cache.driver", "memory", "IAM 快照缓存驱动", "memory", "redis"),
		keys.duration("iam.cache.l1_ttl", "3s", "IAM 进程内快照 TTL"),
		keys.duration("iam.cache.l2_ttl", "5m", "IAM Redis 快照 TTL"),
		keys.duration("iam.cache.negative_ttl", "30s", "IAM 空快照 TTL"),
		keys.str("iam.cache.key_prefix", "iam", "IAM 缓存域段"),
		keys.integerMin("iam.cache.l1_max_entries", 10000, 1, "IAM 进程内快照最大条目数"),
		keys.integerMin("iam.limits.max_roles_per_subject", 20, 1, "单主体最大生效角色数"),
		keys.integerMin("iam.limits.max_permissions_per_role", 200, 1, "单角色最大权限点数"),
		keys.integerMin("iam.limits.max_bindings_per_subject", 50, 1, "单主体最大绑定数"),
		keys.integerMin("iam.limits.max_custom_roles_per_merchant", 50, 1, "B 端自定义角色数上限"),
		keys.boolean("iam.security.allow_wildcard", false, "是否允许快照携带通配符"),
		keys.boolean("iam.security.require_reason", false, "高风险变更是否强制填写原因"),
		keys.boolean("iam.breakglass.enabled", false, "是否启用破玻璃授权"),
		keys.boolean("iam.approval.enabled", false, "高风险直写是否强制转审批"),
		keys.enum("iam.constraints.mode", "shadow", "RBAC2 约束落库模式",
			"off", "shadow", "enforce"),
		keys.boolean("iam.certification.enabled", true, "是否启用访问复核 API 与到期扫描"),
		keys.boolean("iam.certification.auto_revoke", false, "复核到期后是否自动回收绑定"),
		keys.integerMin("iam.certification.max_tasks_per_campaign", 0, 0,
			"单活动任务上限；0 表示使用服务内置默认"),
	}
}
