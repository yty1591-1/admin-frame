# 本地开发环境

> **定位**：L2 开发手册（如何在本机用 Docker Compose 拉起依赖与五进程）。  
> **关联**：[CONFIG_STANDARDS.md](../standards/config-standards.md)、[ADR-0016](../adr/0016-config-service-pull-model.md)、[runbooks/config-center.md](../runbooks/config-center.md)、[migration-guide.md](./migration-guide.md)。  
> **最后更新**：2026-11-30（宿主启动脚本迁入 `deploy/compose` 容器编排）

## 1. 进程与端口

| 进程 | 默认端口 | 说明 |
|------|----------|------|
| `config-api` | `:8085` | 必须最先启动；播种基线 + 配置/密钥拉取入口 |
| `admin-api` | `:8081` | A 端 |
| `biz-api` | `:8082` | B 端 |
| `c-api` | `:8083` | C 端 |
| `worker` | `:8090` | Outbox / 通知 / 审计等；暴露 `/healthz` `/readyz` `/metrics` |

业务进程经 config-api 拉取配置；JWT 等业务密钥经 `secretclient` resolve。基础设施仅 `ADMIN_FRAME_DB_*`。

## 2. 推荐：Compose 一键编排

### 2.1 准备

```bash
# 生成本地 dotenv（已 gitignore）
make local-env
# 等价：cp deploy/compose/local.env.example deploy/compose/local.env
```

默认 `local.env` 对齐 compose 服务名：`mysql` / `redis` / `config-api`，库 `admin_frame_test`，并带本地 LocalKEK（**禁止用于 prod**）。

仅起依赖（给 `make run-*` 宿主排障用）：

```bash
make local-deps                 # MySQL + Redis
make local-deps-object          # 再加 RustFS（--profile object）
```

### 2.2 启动 / 重启 / 停止 / 状态

```bash
make local-up       # 首次推荐：构建镜像 + 迁移 + 安装向导 + 五进程
make local-start    # 同上（已有 env 时）
make local-restart  # 强制重建应用容器
make local-stop     # 只停应用进程，保留 MySQL/Redis
make local-status
make local-install  # 单独重跑安装向导（ready 时为空操作）
```

等价 Compose：

```bash
docker compose -f deploy/compose/local.yml --env-file deploy/compose/local.env up -d --build --wait
```

编排行为要点：

- 顺序：`migrate` → `config-api` → `install-runner`（begin/apply/complete）→ `worker` / 三端 API
- 每个进程注入独立 `CONFIG_SERVICE_IDENTITY` 与唯一 `ADMIN_FRAME_ID_NODE_ID`
- 安装向导 overrides：`db.driver=mysql`、`redis.addr=redis:6379`、`auth.mode=jwt`、`storage.driver=memory`
- 手工导入模板：[`deploy/compose/install/`](../../deploy/compose/install/)（`dev.yaml` 对齐本栈；勿放入 `configs/`）
- 日志：`docker compose -f deploy/compose/local.yml logs -f admin-api`

### 2.3 破坏性重置密钥表

日常勿清空密钥。若需换 KEK / 重播种子，停掉应用后对 MySQL 手工 `TRUNCATE config_secret*`，再 `make local-restart`。prod 演练见 [prod-rehearsal.md](./prod-rehearsal.md) 的 `reset-config-secrets.sh`。

## 3. 手动逐步启动（排障）

容器栈已起时，可用宿主二进制对着映射端口调试：

```bash
export $(grep -v '^#' deploy/compose/local.env | xargs)
# 注意：宿主进程要把 DSN/URL 改成 127.0.0.1，不能用容器服务名
export ADMIN_FRAME_DB_DSN='root:root@tcp(127.0.0.1:3306)/admin_frame_test?parseTime=true&loc=UTC&charset=utf8mb4'
export CONFIG_API_URL=http://127.0.0.1:8085

make run-config    # 终端 1；等待 /readyz
make local-install # 或手工 POST /internal/v1/install/{begin,apply,complete}

export CONFIG_SERVICE_IDENTITY=admin-api && make run-admin
```

探测：

```bash
curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8085/readyz
curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8081/readyz
```

登录（首登可能强制改密）：

```bash
curl -s -X POST http://127.0.0.1:8081/admin/v1/auth/login \
  -H "Content-Type: application/json" \
  -d '{"subject":"admin@example.com","password":"Admin#Bootstrap2026"}'
```

## 4. 环境变量清单

| 变量 | 用途 |
|------|------|
| `ADMIN_FRAME_DB_DRIVER` / `ADMIN_FRAME_DB_DSN` | 基础设施 DB（各进程） |
| `CONFIG_API_URL` | 业务进程拉取入口（容器内用 `http://config-api:8085`） |
| `CONFIG_SERVICE_IDENTITY` | 服务身份（compose 按进程注入） |
| `CONFIGCENTER_ENV` | 配置环境，本地默认 `dev` |
| `CONFIGCENTER_CACHE_DIR` | 容器内缓存，默认 `/tmp/configcenter-cache` |
| `CONFIGCENTER_KEK_DRIVER` / `CONFIGCENTER_LOCAL_KEK_HEX` | 仅本地 LocalKEK；prod 必须 Vault |
| `CONFIG_INSTALL_SETUP_TOKEN` | 安装向导凭据（所有环境必填） |

禁止在 `.env` 中放 JWT 明文或业务配置覆盖（CFG-04）。

### 4.1 文件中心（filestore）本地注意

默认 `filestore.enabled=false`，路由不注册。若要本地联调直传：

- `storage.driver=local` / `memory` **不支持** POST Policy 表单直传；大文件须改用 RustFS/S3，或把 `filestore.single_put_max_bytes=0` 强制走分片预签名。`make local-deps-object` 可拉起本地 RustFS。
- 详见 [filestore.md](../design/filestore/filestore.md) §4.5。

## 5. Windows 注意

- 需要 Docker Desktop（Compose v2）与可用的 `make` / `bash`（Git Bash）执行 Makefile 辅助目标。
- 不要从 **WSL** 去 `start` 原生 Windows 二进制；应用栈请一律走 Compose。
- 本机 **prod 演练**（Vault + mTLS）见 [prod-rehearsal.md](./prod-rehearsal.md)：`make prod-up`。

## 6. 相关路径

| 路径 | 说明 |
|------|------|
| `deploy/compose/local.env.example` | 可跟踪的样例 |
| `deploy/compose/local.env` | 本机 dotenv（gitignore） |
| `deploy/compose/local.yml` | 本地入口（依赖 + 应用 + 安装向导） |
| `deploy/compose/scripts/install-wizard.sh` | 自动安装 begin/apply/complete |
| `deploy/compose/services/apps.yml` | 应用镜像构建定义 |
| `deploy/compose/ci.yml` | MySQL / Redis / RustFS（集成测试 / ci-full） |
| `deploy/compose/prod-rehearsal.yml` | prod 演练（见 [prod-rehearsal.md](./prod-rehearsal.md)） |
| `deploy/docker/Dockerfile` | 后端多 target 镜像构建 |
| `scripts/tools/configcenter-drill` | 配置中心拉取模型演练取证 |
