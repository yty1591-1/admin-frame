# 本地开发环境

> **定位**：L2 开发手册（如何在本机用 Docker Compose 拉起依赖与五进程）。  
> **关联**：[CONFIG_STANDARDS.md](../standards/config-standards.md)、[ADR-0016](../adr/0016-config-service-pull-model.md)、[runbooks/config-center.md](../runbooks/config-center.md)、[migration-guide.md](./migration-guide.md)。  
> **最后更新**：2026-12-01（接入 robot-tunnel：本地证书脚本、`--profile tunnel`、安装期播种隧道开关）

## 1. 进程与端口

| 进程 | 默认端口 | 说明 |
|------|----------|------|
| `config-api` | `:8085` | 必须最先启动；播种基线 + 配置/密钥拉取入口 |
| `admin-api` | `:8081` | A 端 |
| `biz-api` | `:8082` | B 端 |
| `c-api` | `:8083` | C 端 |
| `worker` | `:8090` | Outbox / 通知 / 审计等；暴露 `/healthz` `/readyz` `/metrics` |
| `robot-tunnel` | `:9443` / `:8091` | 设备 mTLS 接入（9443）与探针 + 内部 API（8091）；**默认不启动**，需 `--profile tunnel` |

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

# 设备接入面（可选）：先生成本地自签证书，再按 profile 拉起隧道
make local-tunnel   # = local-certs + --profile tunnel 启动 robot-tunnel
```

机端裸机获客入口（Stage-0，只拉引导器）：见 [robot-stage0-install.md](./robot-stage0-install.md)。
联调时把 `ROBOT_INSTALL_PUBLIC_BASE_URL` / `ROBOT_INSTALL_BOOTSTRAP_BASE_URL` 配成机端可达地址。


等价 Compose：

```bash
docker compose -f deploy/compose/local.yml --env-file deploy/compose/local.env up -d --build --wait
```

编排行为要点：

- 顺序：`migrate` → `config-api` → `install-runner`（begin/apply/complete）→ `worker` / 三端 API
- 每个进程注入独立 `CONFIG_SERVICE_IDENTITY` 与唯一 `ADMIN_FRAME_ID_NODE_ID`
- 安装向导 overrides：`db.driver=mysql`、`redis.addr=redis:6379`、`auth.mode=jwt`、`storage.driver=memory`、`robotgateway.tunnel.enabled=true`
  - 最后一项是隧道进程的硬门禁（未开直接退出启动）。放在安装期播种，是为了不必为了本地联调先走一遍「配置项改动 → 发布版本」的管理面流程
  - 该键对其它四进程无副作用；不起 `--profile tunnel` 时完全不会用到
- 手工导入模板：[`deploy/compose/install/`](../../deploy/compose/install/)（`dev.yaml` 对齐本栈；勿放入 `configs/`）
- 日志：`docker compose -f deploy/compose/local.yml logs -f admin-api`
- 隧道证书：`deploy/compose/scripts/gen-dev-tunnel-certs.sh` 生成到 `var/local-tunnel/`（已 gitignore），含 CA、服务端证书、一张**模拟设备**证书（`client-device.*`）与机器人令牌签名私钥（`signing-private-key.pem`）。脚本幂等，`FORCE_REGEN=1` 才重签
- 隧道与 prod 演练栈的区别：本地 config-api 走明文 HTTP，隧道不需要 `CONFIG_API_CLIENT_CERT`；设备 CA 与平台 CA 也是分开的两套
- 签名私钥为什么本地也要准备：`robotgateway.signing.private_key` 的 `secret_rule` 是 `AutoGenerate=false`，`EnsureAutoSecrets` 又只在 prod-like 环境强制播种——dev 下它永远不存在，biz-api 会跳过 `/biz/v1/robots/token` 并在 `/readyz` 报 degraded。向导把它以明文写进密钥子域（与其它 overrides 同一事务）
- **`iam.mode` 由进程补齐**：admin/biz 在 dev 也会被设为 `enforce`（`ApplyChannelProcessDefaults`）。原因见下条，缺了会让本地全站 403

### 2.3 破坏性重置密钥表

日常勿清空密钥。若需换 KEK / 重播种子，停掉应用后对 MySQL 手工 `TRUNCATE config_secret*`，再 `make local-restart`。prod 演练见 [prod-rehearsal.md](./prod-rehearsal.md) 的 `reset-config-secrets.sh`。

### 2.4 本地管理员账号与登录锁定

**登录成功但所有业务接口 403。** JWT 按设计不携带 `roles` / `permissions`（权限只认 IAM 快照），
而 `iam.mode=off` 时走静态守卫、按 JWT 里的 roles 判定——那份 roles 恒为空，于是需要权限点的
接口全部拒绝，只有绕开权限中间件的接口（如 `/admin/v1/iam/me/permissions`）看着正常。
admin/biz 进程现在会在 dev 也补 `iam.mode=enforce`；若你手工把它改成 `off` 就会重现这个现象。

**`biz-api` 的 `/readyz` 报 `robotgateway_signing_key` 失败。** 说明签名私钥没进密钥子域，
`/biz/v1/robots/token` 因此未注册。先确认 `make local-certs` 已生成 `var/local-tunnel/signing-private-key.pem`，
确认 `CONFIG_BOOTSTRAP_ADMIN_*` 已注入；config-api 会在空库时创建根账号（已有根则忽略变量）。

**登录一直提示 `invalid credentials`，但密码没记错。** 先看是不是锁定，而不是口令问题：

| 项 | 值 |
|---|---|
| 引导账号 | `CONFIG_BOOTSTRAP_ADMIN_SUBJECT`（本地默认 `admin@example.com`） |
| 引导口令 | `CONFIG_BOOTSTRAP_ADMIN_PASSWORD`（本地默认 `Admin#Bootstrap2026`；首次登录强制改密） |
| 锁定策略 | 15 分钟内失败 5 次 → 锁 15 分钟（`identity.lockout.*`） |

锁定期间登录**仍然返回 `401 / 40100 invalid credentials`**，与口令错误共用同一响应（避免账号枚举）。
所以看到「密码错误」应先查状态，再怀疑口令：

```bash
docker exec admin-frame-local-mysql-1 mysql -uroot -proot -N -e \
  "select status, locked_until, must_change_password from admin_frame_test.identity_account where id=1900000000000000002"
```

解锁有两条路：

```bash
# 1) 有可用令牌时走管理面（推荐）
curl -sS -X POST http://127.0.0.1:8081/admin/v1/auth/accounts/1900000000000000002/unlock \
  -H "Authorization: Bearer $TOKEN" -H "Idempotency-Key: $(python -c 'import uuid;print(uuid.uuid4())')"

# 2) 无令牌时改库，但必须同时清窗口内失败计数
#    只清锁不清计数，下次失败会立刻再次锁定（计数仍 ≥ 阈值）
REF=<identity_login_attempt.account_ref 中该账号的值>
docker exec admin-frame-local-mysql-1 mysql -uroot -proot -e "
  update admin_frame_test.identity_account set status='active', locked_until=NULL where id=1900000000000000002;
  delete from admin_frame_test.identity_login_attempt where account_ref='$REF';
"
```

本机这套栈的当前口令是 `AdminLocal2026`——刻意不含 `#` / `!`：前者在未加引号的 shell 里会被当注释截断，
后者在交互式 bash 双引号内会触发历史扩展，都容易在手工输入时被吞掉，症状就是「明明复制对了却登不上」。

## 3. 手动逐步启动（排障）

容器栈已起时，可用宿主二进制对着映射端口调试：

```bash
export $(grep -v '^#' deploy/compose/local.env | xargs)
# 注意：宿主进程要把 DSN/URL 改成 127.0.0.1，不能用容器服务名
export ADMIN_FRAME_DB_DSN='root:root@tcp(127.0.0.1:3306)/admin_frame_test?parseTime=true&loc=UTC&charset=utf8mb4'
export CONFIG_API_URL=http://127.0.0.1:8085

make run-config    # 终端 1；等待 /readyz（启动自举后应直接 ready）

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
| `CONFIG_BOOTSTRAP_ADMIN_SUBJECT` / `CONFIG_BOOTSTRAP_ADMIN_PASSWORD` | 无根账号时的 config-api 引导输入；已有根则忽略 |
| `CONFIG_API_CONSOLE_ADDR` | 配置台监听，默认 `:8086` |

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
