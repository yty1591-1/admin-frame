# 机器人网关接入实施规划（Robot Gateway Implementation Plan）

> **归档说明（2026-11-30）**：任务已关闭，本文保留交付与验收记录；下文效力描述为执行时约定。现行依据见[后端接入需求基线](../../design/robotgateway/backend-integration-requirements.md)与[架构总纲](../../architecture/overview.md)。

> **状态**：已完成（v1.0，2026-11-29）
> **需求基线**：[`backend-integration-requirements.md`](../../design/robotgateway/backend-integration-requirements.md)（网关后端接入开发要求）
> **定位**：把「平台侧对接 `ros-gateway` 设备 mTLS 隧道 + scoped token 签发」的差距转化为可执行、可验收、可回滚的任务包
> **效力**：本文件的验收标准与门禁对合入具有约束力；任务关闭须附验收命令与输出
> **执行方式**：每条 `RG` 独立提交，验收标准全绿 + 相关门禁通过 + 文档回写完成，方可标记关闭
> **最后更新**：2026-11-29（RG-01～RG-09 全部关闭；同日追加 RG-03 后续：隧道拆分为 `cmd/robot-tunnel`，见 [`robot-tunnel-process-split-plan.md`](./robot-tunnel-process-split-plan.md)）

---

## 一、现状基线

### 1.1 已有实现（工作区未提交）

| 层 | 内容 | 状态 |
| --- | --- | --- |
| 领域 | 17 个 scope 白名单、资源→scope 映射、入口限制、JWKS 公钥校验（拒绝 `d/p/q/...`） | 完成 |
| 应用 | token 签发（scope 取交集、`jti`、`cnf.jkt`）、隧道证书身份绑定、keyset 预置/激活/全量吊销、`jti` 防重放 | 完成 |
| 基础设施 | ES256 + EdDSA 签名器、JWKS/thumbprint、MySQL `device/keyset/jti` 仓储、内存实现 | 完成 |
| 传输 | `POST /biz/v1/robots/token`、mTLS 隧道 `tunnel_hello`/`auth.keys`/`auth.revoke_keys` | 完成但未装配 |
| 数据 | `000042_create_robotgateway_devices`（3 张表） | 完成 |
| 契约 | OpenAPI 路径 + `RobotTokenRequest/Response` | 完成 |
| 配置 | `robotgateway` 配置段 + 配置中心 namespace（7 键）+ 私钥走密钥子域 | 完成 |

自查结果：`go build ./...` 通过；`go test ./internal/robotgateway/... ./cmd/internal/robotgatewayruntime/...` 全绿。

### 1.2 覆盖率（RG-08 完成后实测）

| 包 | 覆盖率 |
| --- | --- |
| `transport/tunnel` | 69.7%（原 2.2%） |
| `transport/admin` | 65.3% |
| `transport/rest` | 68.1% |
| `app` | 41.6% |
| `domain` | 69.0% |
| `config` | 92.6% |
| `infrastructure/memory` | 60.5% |
| `infrastructure/persistence` | 14.8%（fake driver 只覆盖 SQL 拼装，真实语句需 MySQL 集成测试） |
| `infrastructure/signing` | 53.7% |

`internal/robotgateway/*` 不在 `check-test-gates.sh` 的强制覆盖率名单内（该门禁只覆盖 domain / platform / security / identity）；后续如需纳入，需先把 `persistence` 的真实 SQL 路径补到 MySQL 集成测试。

### 1.3 阻塞项（按严重度）

| ID | 缺口 | 后果 | 优先级 |
| --- | --- | --- | --- |
| GAP-01 | IAM 目录无 `robot:*` 权限码 | `validateGrant` 报 unknown code；`AuthorizedScopes` 恒空 → 签发接口必然 403 | P0 |
| GAP-02 | 设备注册 / keyset 预置无入口 | 表建好但无调用方，隧道永远 fail-closed | P0 |
| GAP-03 | 隧道服务未装配任何进程 | 9443 从不监听；`listen_addr`/`client_ca_ref` 未被 `Validate` 校验 | P0 |
| GAP-04 | 审计只走 Slog，未进审计表 | 不满足需求 §2「记录签发主体/scope/jti 供审计」；`robot.token.issue` 未登记 EVENTS | P1 |
| GAP-05 | 响应未走 `apiresp` 统一信封 | 违反 API-03，与同仓 transport 风格割裂 | P1 |
| GAP-06 | 密钥缺失静默降级 | 服务正常启动但路由 404，无健康检查/告警 | P1 |
| GAP-07 | 部署无机器人网关配置 | Helm 无端口/Service/NetworkPolicy/密钥挂载 | P1 |
| GAP-08 | 隧道主链路零测试 | 需求 §8 十条验收清单 0 项自动化 | P2 |
| GAP-09 | 需求 §10 引用的 4 份文档缺失 | 文档断链 | P2 |

---

## 二、任务分解

### P0 — 打通最小可用闭环

#### RG-01 落地 `robot:*` 权限码

**范围**：`internal/iam/perm.go`、`internal/iam/catalog/catalog.go`、`migrations/000043_seed_robotgateway_permissions.{up,down}.sql`、`docs/iam/PERMISSIONS.md`

**内容**：新增 21 条权限码。

- 17 条 scope 授权码（B 端可授，与 `domain.Scope` 一一对应）：
  `robot:state:read`、`robot:state:subscribe`、`robot:motion:acquire`、`robot:motion:command`、
  `robot:motion:speed`、`robot:control:mode`、`robot:network:cellular`、`robot:network:wifi`、
  `robot:auth:revoke`、`robot:body:connect`、`robot:body:stand`、`robot:body:lie`、`robot:body:skill`、
  `robot:navigation:mission`、`robot:navigation:charge`、`robot:voice:control`、`robot:hmi:alarm`
- 2 条设备管理码（A 端）：`robot:device:read`、`robot:device:write`
- 2 条密钥治理码（A 端）：`robot:keys:read`、`robot:keys:write`

**验收**：

- `go test ./internal/iam/catalog/...` 通过（常量/目录/种子/文档四处一致）
- `bash scripts/ci/check-migrations.sh` 通过
- scope 授权码的 `channel` 为 `biz`，确保 `IAMPermissionProvider`（查 `ChannelBiz`）能取到

#### RG-02 设备与公钥管理面

**范围**：`internal/robotgateway/transport/rest/`（新增 device/keys handler）、`cmd/admin-api/`、OpenAPI `paths/admin/robotgateway.yaml`

**内容**：

- 设备注册：`POST /admin/v1/robots/devices`（robot_id、tenant_id、证书指纹、profile），由 `robot:device:write` 保护
- 设备查询 / 停用：`GET /admin/v1/robots/devices`、`POST /admin/v1/robots/devices/{robot_id}/status`
- keyset 预置：`POST /admin/v1/robots/devices/{robot_id}/keys`（`KeySetService.Stage`），由 `robot:keys:write` 保护
- keyset 全量吊销：`DELETE /admin/v1/robots/devices/{robot_id}/keys`
- 审计动作：`robot.device.register`、`robot.device.status`、`robot.keys.stage`、`robot.keys.revoke`

**验收**：

- 上述路由在 `tests/contract` 双向比对通过
- 设备注册后 `tunnel_hello` 可通过；keyset 预置后 `auth.keys` 可下发
- 所有写操作落审计表

#### RG-03 装配隧道服务

**范围**：`internal/robotgateway/config/`、`cmd/internal/robotgatewayruntime/`、新增 `cmd/internal/tunnelruntime/`（或并入 biz-api）

**内容**：

- `Config.Validate()` 校验 `tunnel.listen_addr` 非空、`client_ca_ref` 在非本地环境必填
- 从密钥子域解析设备 CA，构造 `tls.Config{ClientAuth: RequireAndVerifyClientCert}`
- 装配 `TunnelAuthenticator` + `KeySetProvisioner` + `TunnelSessionRegistry`
- 随进程启动 `ListenAndServe`，ctx 取消时优雅关闭；监听失败 fail-fast
- 明确该服务归属进程（建议独立进程，避免 mTLS 端口与 HTTP 端口混布）

**验收**：

- 单测覆盖 CA 缺失、监听失败、ctx 取消三条路径
- 本地起进程后 `openssl s_client` 无客户端证书被拒
- `deploy/helm` 增加 9443 端口声明

> **RG-03 后续（2026-11-29）**：初版实际并入 `biz-api`（经 `deps.Background`），与上文「建议独立进程」及密钥边界（签发私钥与设备 CA 同进程）冲突，且监听失败仅记日志不退出。已按 [`robot-tunnel-process-split-plan.md`](./robot-tunnel-process-split-plan.md)（RT-01～RT-08）拆为 `cmd/robot-tunnel`：`channel=internal`、同步 Listen fail-fast、`/readyz` 挂 `robotgateway_tunnel`、单副本 StatefulSet；`biz-api` 只保留 token 签发。

#### RG-04 审计出口与事件登记

**范围**：`cmd/biz-api/register.go`、`docs/audit/EVENTS.md`、`internal/shared/audit/actions.go`

**内容**：

- 签发 handler 复用其它域的 `buildEmitter` 模式：`OutboxEmitter` → `SQLEmitter` + `SlogEmitter`
- 在 `EVENTS.md` 登记 `robot.token.issue` 与 RG-02 的 4 个动作，写明 attrs、保留期、触发点
- 在 `actions.go` 增加对应常量

**验收**：

- `bash scripts/ci/check-audit.sh` 通过
- 签发成功/失败均落库（失败路径记录 outcome=failure 与失败原因，不记录 token 原文）

### P1 — 合规与可运维性

#### RG-05 统一响应信封

`internal/robotgateway/transport/rest/token.go` 改用 `apiresp.OK` / `apiresp.FromError`，移除裸 `http.Error`；错误码复用 `internal/shared/apperr`，不新增语义。

#### RG-06 密钥缺失 fail-fast

签名私钥缺失时不再静默跳过路由注册：生产 / 预发环境启动失败；本地、开发与安装未完成场景跳过路由并登记 `/readyz` 检查项（`robotgateway_signing_key`），让环境明确呈现 degraded 而不是看起来一切正常。

**顺带修正（阻断级）**：隧道启用判定从「`listen_addr` 非空」改为显式 `tunnel.enabled` 开关。原实现里 `listen_addr` 有默认值 `:9443`，于是 `TunnelEnabled()` 恒为 true，`Config.Validate()` 又无条件要求 `client_ca_ref`——结果是 **admin-api / c-api / worker 等不承载隧道的进程在缺设备 CA 时全部无法启动**（`cmd/internal/appconfig` 46 个配置测试全红）。改动三处：`TunnelConfig` 增加 `Enabled`、通用校验只校验地址格式、隧道专属校验（要求 CA）移到 `ValidateTunnel` 且仅在真正启动监听前调用；Helm 侧 `_helpers.tpl` 同步写入 `robotgateway.tunnel.enabled=true`，配置中心新增 `robotgateway.tunnel.enabled` 键（默认 `false`）。

**验收**：`go test ./cmd/biz-api/ ./internal/robotgateway/config/ ./cmd/internal/appconfig/ -count=1` 全绿；覆盖「prod/staging 缺私钥必失败」「local 降级并暴露 readyz 失败项」「非 PEM / 非 EC 拒绝」三类。

#### RG-07 部署配置

`deploy/helm/admin-frame/`：新增隧道端口、Service、NetworkPolicy（仅设备网段）、`robotgateway.*` values、私钥与 CA 的 secret 挂载、Prometheus 告警规则。

### P2 — 测试与文档

#### RG-08 隧道主链路测试

补齐 `transport/tunnel` 集成测试：证书不匹配、`ok:false`、`auth.keys` 下发、`auth.keys.ack` 激活、`auth.revoke_keys`、过期/篡改 token、`jti` 重放。对照需求 §8 十条逐条落用例。

**实现**：`internal/robotgateway/transport/tunnel/tunnel_e2e_test.go` 用自签 CA 起真实 TLS 1.3 监听（`127.0.0.1:0`），逐帧断言协议行为：

| 用例 | 覆盖的需求验收项 |
| --- | --- |
| `TestTunnelRejectsConnectionWithoutClientCertificate` | §8-1：无 mTLS 证书无法登录、不进会话表 |
| `TestTunnelRejectsMismatchedRobotID` | §8-2：证书与 `robot_id` 不匹配回 `ok:false` |
| `TestTunnelRejectsUnknownCertificate` | §8-2：证书指纹未注册时 fail-closed |
| `TestTunnelProvisionsKeysAndActivatesOnAck` | §8-3 / §8-9：下发 `auth.keys`，仅 ack 后激活 |
| `TestTunnelRevokesKeys` | §8-9：`auth.revoke_keys` 触发全量吊销 |
| `TestTunnelRejectsUnexpectedFirstFrame` | §5.4 / §6：首帧非 `tunnel_hello` 一律拒绝 |
| `TestTunnelRejectsOversizedFrame` | §7：超过 `maxTunnelFrameBytes`（1 MiB）的帧拒绝 |
| `TestTunnelSessionClearedOnDisconnect` | §7：断连后会话表清理，在线状态不滞留 |

协议修正：`auth.keys` 帧补 `version` 字段。需求 §6 未定义版本协商，但设备回 `auth.keys.ack` 必须带上平台下发的版本，否则平台无法判定激活的是哪一版密钥集（`MarkProvisioned` 会因版本不匹配失败）。该字段为平台侧附加，不影响仅按 `op`/`jwks` 解析的网关实现。

**验收**：`go test ./internal/robotgateway/... -count=1` 全绿（10 个包）。

#### RG-09 文档补齐

需求 §10 引用的 `capabilities-and-flows.md`、`rk3588-gateway-mapping.md`、`robot-rk3588-ros2-capabilities.md`、`ros2-rust-gateway-architecture.md` 缺失；补齐或从需求文档移除引用。

**处置**：这 4 份是网关（设备端）文档，本仓库从未包含，也不应由平台仓库补写；改为移除失效引用，换成平台侧真实可用的落地文档清单（实施规划、权限点目录、两份 OpenAPI 契约、审计事件目录），并说明实现与文档不一致时的裁决顺序。同时修正本规划 RG-02 里遗留的旧路径 `/admin/v1/robots/{robot_id}/keys`（实现已改为 `/robots/devices/{robot_id}/keys`）。

**验收**：`python scripts/ci/doclink_check.py docs/` 无新增失效链接。

---

## 三、执行顺序

```text
RG-01 ──► RG-02 ──► RG-03 ──► RG-04 ──► RG-05 ──► RG-06 ──► RG-07 ──► RG-08 ──► RG-09
  │         │         │
  └─ 权限    └─ 数据    └─ 端口
     底座      入口      闭环
```

1. **RG-01** 先行：不落地权限码，RG-02 的路由无法鉴权，签发链路恒 403。
2. **RG-02** 依赖 RG-01 的 `robot:device:*`、`robot:keys:*`。
3. **RG-03** 依赖 RG-02 产生的设备与 keyset 数据，否则隧道无数据可验。
4. **RG-04～RG-07** 可在 RG-03 后并行。
5. **RG-08** 依赖 RG-03 的进程装配；**RG-09** 独立。

---

## 四、风险与回滚

| 风险 | 缓解 |
| --- | --- |
| 新增 21 条权限码污染现有角色 | 种子只授予 `system_admin`；scope 码为 `biz` 通道，不自动授予任何商户角色 |
| 隧道进程引入第二监听端口 | 独立进程 + NetworkPolicy 限设备网段；监听失败 fail-fast 而非静默 |
| 改为 fail-fast 影响本地开发 | 按 `Env` 分支；本地保留 degraded + readiness 探针 |
| 审计改 Outbox 后写放大 | 复用既有 outbox topic 与批量投递，不新建通道 |
| 权限码命名与 scope 不一致 | `cmd/internal/robotgatewayruntime/iam_permissions.go` 的映射表作为唯一对照，单测双向断言 |

回滚：全部任务均可通过回退对应提交恢复；迁移 `000043` 的 down 只删除本迁移新增的权限码与授权。

### 4.1 遗留的非本任务问题（已核实，未改动）

以下两项告警在本轮验证中出现，但根因均不在机器人网关范围内，未纳入本计划：

| 现象 | 根因 | 建议归属 |
| --- | --- | --- |
| `TestPlatformKeyCoverage` 报 13 个 `filestore.*` 键「无对应 yaml 字段」 | `internal/configcenter/spec/filestore.go` 已声明键，但 `cmd/internal/appconfig` 尚无 `filestore` 配置段（ADR-0020 落地中） | 文件存储域（ADR-0020） |
| `check-doclinks` 报 `configs/prod/**` 4 条失效链接 | `docs/archive/iam/iam-audit-report-2026-11-05.md` 引用的是被移除的 `configs/prod/*.example`；归档文档按 `docs/README.md` §六 约定不追溯历史路径 | 文档归档（历史事实，保持原样） |

机器人网关相关的 `robotgateway.*` 键在同一测试中**零告警**，说明配置中心声明与 yaml 字段已对齐。

---

## 五、状态跟踪

| ID | 任务 | 优先级 | 状态 | 验收命令 |
| --- | --- | --- | --- | --- |
| RG-01 | 落地 `robot:*` 权限码 | P0 | 已完成 | `go test ./internal/iam/catalog/...` |
| RG-02 | 设备与公钥管理面 | P0 | 已完成 | `go test ./internal/robotgateway/transport/admin/...` |
| RG-03 | 装配隧道服务 | P0 | 已完成 | `go test ./cmd/internal/robotgatewayruntime/...` |
| RG-04 | 审计出口与事件登记 | P1 | 已完成 | `bash scripts/ci/check-audit.sh` |
| RG-05 | 统一响应信封 | P1 | 已完成 | `go test ./internal/robotgateway/transport/rest/...` |
| RG-06 | 密钥缺失 fail-fast | P1 | 已完成 | `go test ./cmd/biz-api/ ./internal/robotgateway/config/` |
| RG-07 | 部署配置 | P1 | 已完成 | `bash scripts/ci/check-deploy.sh` |
| RG-08 | 隧道主链路测试 | P2 | 已完成 | `go test ./internal/robotgateway/...` |
| RG-09 | 文档补齐 | P2 | 已完成 | `python scripts/ci/doclink_check.py docs/` |

---

## 六、执行记录

| 日期 | 任务 | 结果 |
| --- | --- | --- |
| 2026-11-29 | 建档 + 差距评估 | 完成；确认 GAP-01～GAP-09 |
| 2026-11-29 | RG-01 落地 `robot:*` 权限码 | 完成。新增 21 条（17 条 biz scope 码 + 4 条 admin 治理码）+ 种子 `000043`；`domain.AllScopes()` 作为 scope 唯一真相；新增 scope↔权限码双向断言。`go test ./internal/iam/...` 通过。顺带修正 `TestBizPermissionCatalogFiltersAdminOnly` 的分页截断误报（B 端可见权限点增至 37 条 > 默认 page_size=20） |
| 2026-11-29 | RG-02 设备与公钥管理面 | 完成。新增 `transport/admin`（4 设备 + 3 公钥路由）；`DeviceRepository.List`、`KeySetVersionRepository.Versions`；`robot:device:*`/`robot:keys:*` 鉴权；4 个审计动作；OpenAPI `paths/admin/robotgateway.yaml` + 6 个 schema。路由改挂 `/robots/devices/{robot_id}/keys`，因原路径与 `/robots/devices/{id}` 在 Go 1.22 mux 下模式冲突会 panic |
| 2026-11-29 | RG-03 装配隧道服务 | 完成。`robotgatewayruntime.NewTunnel` 独立入口（不装配签发私钥）；`Config.ValidateTunnel` 校验 `host:port` 与非本地环境必填 `client_ca_ref`；biz-api 经 `deps.Background` 启停，监听失败即启动失败；顺带修正通知路由缩进 |
| 2026-11-29 | RG-04/RG-05 审计与信封 | 完成。`robot.token.issue` 等 5 个动作进 `shared/audit` 常量与 `EVENTS.md`；签发与设备/公钥链路改用 outbox→SQL+Slog 多出口；`token.go` 裸 `http.Error` 全部替换为 `apiresp`/`apperr` |
| 2026-11-29 | RG-06/RG-07 加固与部署 | 完成。隧道缺 CA 时装配期失败（不静默）；Helm 增加 `workloads.biz.tunnel` 段、`robot-tunnel` 端口、独立 Service 与 NetworkPolicy（未配 `allowedCIDRs` 默认拒绝） |
| 2026-11-29 | RG-08 隧道主链路测试 | 完成。`tunnel_e2e_test.go` 自签 CA + 真实 TLS 1.3 监听，8 个用例覆盖需求 §8-1/2/3/9 与 §5.4/§6/§7；`transport/tunnel` 覆盖率 2.2% → 69.7%。修正：`auth.keys` 帧补 `version` 字段（否则 `auth.keys.ack` 无法回传版本，`MarkProvisioned` 恒失败）；`auth.keys` 帧新增 `version` 后同步更新 `provision_test.go` |
| 2026-11-29 | RG-09 文档补齐 | 完成。需求 §10 的 4 份设备端文档在本仓库从未存在（`git log --all` 无记录），改为指向平台侧真实落地的 5 份文档，并声明「代码与文档冲突以代码+单测为准」；修正规划里 RG-02 的旧路径 |
| 2026-11-29 | RG-06 收尾（阻断级修正） | 完成。① 隧道启用改为显式 `tunnel.enabled`：原「`listen_addr` 非空即启用」+ 通用 `Validate()` 强制 `client_ca_ref`，导致 admin-api / c-api / worker 在缺设备 CA 时全部无法启动（46 个配置测试红）；② `biz-api` 签发私钥缺失在生产 / 预发启动失败，本地降级并在 `/readyz` 暴露 `robotgateway_signing_key`；③ 新增 `cmd/biz-api/register_test.go` 覆盖三类私钥场景；④ Helm 与配置中心同步 `robotgateway.tunnel.enabled` |
| 2026-11-29 | RG-03 后续：隧道独立进程 | 完成。按 `robot-tunnel-process-split-plan.md` 关闭 RT-01～RT-08：`cmd/robot-tunnel` 独立宿主、从 biz-api 摘除、Helm `workloads.tunnel`、可观测性与镜像矩阵、覆盖率 ≥70%。偏离原「或并入 biz-api」的落地选择，回归规划建议的独立进程 |
