# admin-frame

A/B/C 三端业务的 Go 模块化单体骨架，实现见 [docs/architecture/overview.md](docs/architecture/overview.md)。

| 进程 | 端口（默认） | 说明 |
|---|---|---|
| `config-api` | `:8085` | 配置/密钥拉取入口（须最先启动） |
| `admin-api` | `:8081` | A 平台运营 |
| `biz-api` | `:8082` | B 商家/企业 |
| `c-api` | `:8083` | C 消费者 |
| `worker` | `:8090` | Outbox Relay、通知投递、审计导出等 |
| `migrate` | — | 迁移脚本执行器（唯一 schema 变更入口） |

## 快速开始

业务进程按 [ADR-0016](docs/adr/0016-config-service-pull-model.md) 从 **config-api 拉取**配置（本地缓存灾备）；远端与缓存都不可用则 fail-fast。`ADMIN_FRAME_*` 仅 DB；JWT 等业务密钥经 secretclient。

完整说明见 **[docs/guides/local-development.md](docs/guides/local-development.md)**。

```bash
# 推荐：一键（Compose 构建镜像 → 迁移 → 安装向导 → 五进程）
make local-env
make local-up

# 日常
make local-status
make local-restart
make local-stop
```

等价 Compose：

```bash
cp deploy/compose/local.env.example deploy/compose/local.env
docker compose -f deploy/compose/local.yml --env-file deploy/compose/local.env up -d --build --wait
```

单进程排障仍可用 `make run-config` / `run-admin` 等（须自行 export 引导变量与 `CONFIG_SERVICE_IDENTITY`，DSN/URL 改用 `127.0.0.1`）。

本机 **prod 演练**（Vault KEK + mTLS）：见 [docs/guides/prod-rehearsal.md](docs/guides/prod-rehearsal.md)，`make prod-up`。

## 鉴权

三端统一使用 JWT（`auth.mode: jwt`，HS256 或 RS256），不存在 Demo Token：

```bash
# A 端登录；引导账号 admin@example.com / Admin#Bootstrap2026 首登强制改密
curl -s -X POST http://127.0.0.1:8081/admin/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"subject":"admin@example.com","password":"Admin#Bootstrap2026"}'
```

刷新、登出、会话撤销链路见 [docs/design/identity/identity-authn.md](docs/design/identity/identity-authn.md)；
`tests/e2e` 覆盖「登录 → 刷新轮换 → 登出撤销 → 刷新令牌重放拒绝」。

### A 端 IAM 示例

```bash
curl -s "http://127.0.0.1:8081/admin/v1/iam/permissions?page=1&page_size=20" \
  -H "Authorization: Bearer $ACCESS_TOKEN"
```

### 健康检查

```bash
curl -s http://127.0.0.1:8083/healthz
curl -s http://127.0.0.1:8083/readyz
```

## 目录要点

- `internal/iam/domain|app|infrastructure`：IAM 核心逻辑（三端共享）
- `internal/iam/transport/{admin,biz}`：按端隔离 Handler/DTO
- `internal/platform`、`internal/security`：进程生命周期、配置、鉴权中间件
- `api/openapi/{admin,biz,c}.yaml`：分端契约
- `migrations/`：可回滚 SQL
- `deploy/compose/`：本地 / CI / prod 演练 Compose 编排

## 工程规范

- **文档地图**：[docs/README.md](docs/README.md)（分层入口、领域设计、值班与发布）
- **架构总纲**：[docs/architecture/overview.md](docs/architecture/overview.md)
- **工程硬约束**：[docs/standards/README.md](docs/standards/README.md)（CI / 安全 / API / 配置 / 发布等）
- **本地与迁移**：[docs/guides/local-development.md](docs/guides/local-development.md)、[docs/guides/migration-guide.md](docs/guides/migration-guide.md)
- **机器人隧道部署演练**：[扩缩容与滚动runbook](docs/runbooks/robot-tunnel-scaling.md)，默认 `bash scripts/ops/robot-tunnel-drill.sh --offline`；真实变更须显式指定目标，未采集的重连与延迟不得写为通过。
- **CI 入口**：GitHub `.github/workflows/ci.yml`；Gitee 见 [.workflow/README.md](.workflow/README.md)
- **pkg 路线图**：[docs/plans/platform/pkg-roadmap.md](docs/plans/platform/pkg-roadmap.md)

## 测试与 CI

```bash
make test
make test-ci              # -race + coverage + TEST 门禁
make check-deps           # go.sum / replace / 许可证
make check-no-static-config # CFG-01 防回退（禁止新增 configs 文件）
make check-migrations     # 迁移 up/down 配对
make check-reliability    # 超时客户端 / 限流码
make check-observability  # 日志字段 / 探针
make check-git            # PR 模板 / commitlint 配置
make check-release        # Dockerfile / 版本注入
make check-runbooks       # 基线 runbook / ALERTS
make check-audit          # 审计事件目录 / audit 包
make check-license        # 许可证允许/禁止列表
make check-codegen        # 生成物 MANIFEST
make check-perf           # 关键路径 Benchmark
make lint                 # 需已安装 golangci-lint
make openapi              # 分端 OpenAPI validate + breaking
make openapi-docs         # 渲染分端 HTML 文档（dist/openapi/docs）
make openapi-client       # 生成 TypeScript 类型（dist/openapi/client）
make openapi-changelog    # 相对基线生成变更日志（dist/openapi/changelog）
make openapi-artifacts    # 一次生成以上三类契约产物（需 Node.js 20+）
make ci                   # 本地对齐托管平台必跑项
```

## 说明

- 数据库只支持 **MySQL 8.0**：SQL 仓储与迁移脚本均为 MySQL 方言（`DATETIME(3)`、`AUTO_INCREMENT`、`InnoDB`），`db.driver` 仅允许 `memory` / `mysql`；`postgres` 已被启动校验拒绝。
- 跨进程联调必须使用共享 MySQL；`memory` 仅用于单进程测试与本地快速验证。
- `cmd/migrate` 仍保留多方言执行能力，但仓库内迁移脚本只提供 MySQL 版本，生产禁止使用其它方言。
- 通知渠道在 `notification.channels` 中显式配置（SMTP / 阿里云 / APNs / FCM / disabled）；prod/staging 禁止 memory，见 [docs/design/notification/notification-channels.md](docs/design/notification/notification-channels.md)。
