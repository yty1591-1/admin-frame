# 配置台联调验收记录

> 日期：2026-12-12  
> 分支：`feat/configcenter-admin-console`  
> 环境：本机 Compose（`make local-up`），控制台 `http://127.0.0.1:8086`  
> 冒烟脚本：`scripts/tools/config-console-smoke.ps1`

## 1. 基础设施重建

| 步骤 | 结果 |
|---|---|
| `docker compose … down -v` 清空卷 | 通过（不保留旧库） |
| 全新 `migrate` 应用 `000001`～`000065` | 通过；**无**手工改 `schema_migrations.checksum` |
| config-api `:8085` / `:8086` | healthy |
| worker / admin-api / biz-api / c-api | healthy |

说明：旧库曾因 `000030` 文件与历史 checksum 漂移无法续迁；按要求整栈重建后迁移一次过。

伴随修复（支撑本机可启动，待审查后提交）：

- `redis.addr` 非生产 `envDefaults=redis:6379`（向导下线后启动自举可播种）
- `install-runner` 改为占位 `true`（避免已删除的 `install-wizard.sh` 被 Docker 建成空目录）
- admin/biz/c 进程在强制 `identity.enabled=true` 时同步强制 `auth.mode=jwt`（覆盖快照非生产 `demo`）

## 2. HTTP 冒烟（配置台主路径）

首登完成强制改密后执行：

```text
powershell -NoProfile -ExecutionPolicy Bypass -File scripts/tools/config-console-smoke.ps1 `
  -BaseUrl http://127.0.0.1:8086 `
  -Subject admin@example.com `
  -Password <改密后口令>
```

| 检查项 | 结果 | 备注 |
|---|---|---|
| healthz | PASS | HTTP 200 |
| login（config-console audience） | PASS | 得 access_token |
| GET /config/v1/overview | PASS | |
| GET /config/v1/items?all=true | PASS | 61 条；JSON id 为字符串 |
| GET /config/v1/namespaces | PASS | |
| GET /config/v1/releases | PASS | 含 `item_count` |
| GET /config/v1/secrets?all=true | PASS | |
| GET /admin/v1/audit/events | PASS | 近 7 天；服务端限制 `config.` 前缀 |
| actor_name 落库/过滤 | PASS | 补齐 `display_name=根管理员` 后新 `config.change` 带 `actor_name`；按名精确过滤命中（默认中文无 ASCII 大小写样本，`LOWER` 仍由单测覆盖） |
| 无令牌访问 overview | PASS | HTTP 401 |

汇总：**10 项均 PASS**（`actor_name` 大小写翻转对中文默认名不适用，精确匹配已补证）。

## 3. 结论

配置台对账缺口表中的实现项已可在本机真栈联调；主路径可读可登录。根账号引导默认写入展示名「根管理员」，启动时对空昵称幂等补齐；此后人工操作产生的 `config.*` 审计带 `actor_name`，配置台可按展示名筛选。
