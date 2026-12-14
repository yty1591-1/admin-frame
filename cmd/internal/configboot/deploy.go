package configboot

import (
	"encoding/json"
	"os"
	"strings"

	platformconfig "github.com/admin-frame/admin-frame/internal/platform/config"
	"github.com/admin-frame/admin-frame/pkg/configclient"
)

// configAPIProcessJWTSecret 仅供 config-api 自举过 Validate；非业务签发密钥。
const configAPIProcessJWTSecret = "config-api-process-jwt-rehearsal-secret-32b" //nolint:gosec // G101: 进程自举占位密钥，非业务签发凭据。

// ApplyConfigAPIBootstrapValues 为 config-api 内部面自举补齐 prod-like Validate 必填项。
//
// 内部 mTLS 面仍不经 HTTP 消费快照（ADR-0016）；控制台面在装配后由
// configcenterruntime.LoadConsoleBootstrap 从本地库 Peek 身份密钥与 redis.addr
// （清单第 12 项），与本函数的进程占位 JWT 分离。
func ApplyConfigAPIBootstrapValues(values map[string]json.RawMessage, env string) {
	if values == nil {
		return
	}
	SetStringIfEmpty(values, "auth.expected_channel", "internal")
	ApplyDeployNodeID(values)
	if !platformconfig.IsProdLikeEnv(env) {
		return
	}
	SetStringIfEmpty(values, "auth.mode", "jwt")
	SetStringIfEmpty(values, "auth.jwt.alg", "HS256")
	SetStringIfEmpty(values, "auth.jwt.issuer", "admin-frame")
	SetIfEmpty(values, "auth.jwt.audience", json.RawMessage(`["internal"]`))
	SetStringIfEmpty(values, "auth.jwt.secret", configAPIProcessJWTSecret)
	// 进程本地盘即可；业务快照仍按 prod-like overlay 播种 storage.driver=s3。
	// 容器内 /app 对 appuser 只读：优先 ADMIN_FRAME_STORAGE_LOCAL_ROOT（如 /tmp/...）。
	SetStringIfEmpty(values, "storage.driver", "local")
	if root := strings.TrimSpace(os.Getenv("ADMIN_FRAME_STORAGE_LOCAL_ROOT")); root != "" {
		SetStringIfEmpty(values, "storage.local.root", root)
	} else {
		SetStringIfEmpty(values, "storage.local.root", "var/prod-storage")
	}
	SetStringIfEmpty(values, "audit.store", "db")
	SetStringIfEmpty(values, "http.timeout", "30s")
}

// ApplyDeployNodeID 从 ADMIN_FRAME_ID_NODE_ID 注入 id.node_id（部署身份，不进配置中心）。
func ApplyDeployNodeID(values map[string]json.RawMessage) {
	if values == nil {
		return
	}
	if nodeID := strings.TrimSpace(os.Getenv("ADMIN_FRAME_ID_NODE_ID")); nodeID != "" {
		// 节点号是 int 字段；写入 JSON 数字而非字符串。
		SetIfEmpty(values, "id.node_id", json.RawMessage(nodeID))
	}
}

// ApplyDeployStorage 保留为兼容回退：从部署侧 env 注入对象存储连接参数。
//
// 自配置中心接管（CONFIG_STANDARDS §3.1.1 修订）后，正式路径是快照提供
// storage.s3.*（安装向导 / 管理面审批），AK/SK 走 config_secret；
// storage.local.* 仍属节点部署（不进 KeySpec）。本函数只在快照缺这些键时兜底。
func ApplyDeployStorage(values map[string]json.RawMessage) {
	if values == nil {
		return
	}
	driver := strings.ToLower(strings.TrimSpace(configclient.ValueAsString(values["storage.driver"])))
	if driver == "local" {
		if root := strings.TrimSpace(os.Getenv("ADMIN_FRAME_STORAGE_LOCAL_ROOT")); root != "" {
			SetStringIfEmpty(values, "storage.local.root", root)
		} else {
			SetStringIfEmpty(values, "storage.local.root", "var/prod-storage")
		}
		return
	}
	if driver != "s3" && driver != "minio" {
		return
	}
	setStorage := func(envKey, valueKey string) {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			SetStringIfEmpty(values, valueKey, v)
		}
	}
	setStorage("ADMIN_FRAME_STORAGE_S3_ENDPOINT", "storage.s3.endpoint")
	setStorage("ADMIN_FRAME_STORAGE_S3_BUCKET", "storage.s3.bucket")
	setStorage("ADMIN_FRAME_STORAGE_S3_REGION", "storage.s3.region")
	setStorage("ADMIN_FRAME_STORAGE_S3_ACCESS_KEY", "storage.s3.access_key")
	setStorage("ADMIN_FRAME_STORAGE_S3_SECRET_KEY", "storage.s3.secret_key")
	if strings.EqualFold(strings.TrimSpace(os.Getenv("ADMIN_FRAME_STORAGE_S3_FORCE_PATH_STYLE")), "true") {
		SetIfEmpty(values, "storage.s3.force_path_style", json.RawMessage(`true`))
	}
}

// ApplyDeployOverlays 合并 node_id 与 storage 部署侧注入；业务进程在 Validate 前调用。
//
// redis.addr / redis.db / redis.username 仅来自配置中心快照（安装向导 / 审批发布），
// 不再从 ADMIN_FRAME_REDIS_* 兜底。业务开关（M2M/SCIM/异步导出等）一律走配置中心。
func ApplyDeployOverlays(values map[string]json.RawMessage) {
	ApplyDeployNodeID(values)
	ApplyDeployStorage(values)
}
