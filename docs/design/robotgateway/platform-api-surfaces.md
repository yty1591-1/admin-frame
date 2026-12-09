# 平台端四层接口目标态设计

> **状态**：已拍板（2026-12-04），维护中。  
> **适用范围**：`admin-api` / `biz-api` / `robot-tunnel`（行帧、`/internal/v1`、`/install/v1`）的平台侧接口边界与目标契约。  
> **效力**：实现与 OpenAPI 评审依据；与代码不一致时先核对契约再同步修订。  
> **关联**：[后端接入要求](./backend-integration-requirements.md)、[ros2-interface-contract](../../plans/ros2-interface-contract.md)、[安装 Bootstrap 契约规划](../../plans/robotgateway/install-bootstrap-contract-plan.md)、[ADR-0021](../../adr/0021-robot-tunnel-internal-control-api.md)、[ADR-0022](../../adr/0022-robot-telemetry-snapshot.md)、[ADR-0023](../../adr/0023-robot-tunnel-session-affinity.md)、OpenAPI `api/openapi/paths/admin/robotgateway.yaml` / `paths/biz/robotgateway.yaml` / `internal-robotgateway.yaml` / `robot-tunnel-install.yaml`。  
> **SN 规范**：以 ros_gateway 运维文档 `docs/operations/sn-provisioning.md` 为唯一发号权威（本仓库不另造 SN 规则）。

## 0. 已拍板裁决

1. 浏览器不直连设备口 `:9443` 行帧；机端安装兑换走 tunnel **install** HTTP（非 internal 服务身份口）。
2. A 端封闭动作目录 + 白名单遥测；禁止任意 ROS 名透传；禁止任意 `call_service`。
3. 约 20Hz `cmd_vel` 跑在 A 端（`WS .../control/stream` → admin-api → internal publish）。
4. 平台业务数据面经 `robot-tunnel` `/internal/v1`；会话禁止库旁路（ADR-0021）。
5. 点云 Out；急停仅登记 `safety.*`。
6. `body.general_mode` / `body.stair_enter` 为独立 scope。
7. Biz 一期仅 token + jti 吊销 + capabilities 只读。
8. `GET .../control/actions` 纳入一期契约。
9. SN 按 sn-provisioning：平台 Registry 唯一发号；租户可选；证书指纹延后经安装链接绑定。
10. 安装交付优先 Stage-0 一键命令，备选 Bootstrap URL（`/install/v1/bootstrap`），不是直接 redeem；ros_gateway 由引导器按需安装/更新；redeem 仅为写配置与连通性通过后的末环（见 [install-bootstrap-contract-plan](../../plans/robotgateway/install-bootstrap-contract-plan.md)、[robot-stage0-install](../../guides/robot-stage0-install.md)）。

```mermaid
flowchart LR
  subgraph clients [Clients]
    WebAdmin[web-admin]
    BizApp[B端业务客户端]
    Bootstrap[Bootstrap引导器]
    Device[设备 ros-gateway]
  end
  subgraph platform [Platform]
    AdminAPI[admin-api]
    BizAPI[biz-api]
    TunnelProc[robot-tunnel]
  end
  WebAdmin -->|Bearer RBAC| AdminAPI
  BizApp -->|Bearer 商户权限| BizAPI
  BizApp -->|JWT加PoP WS| Device
  AdminAPI -->|X-Service-Identity| TunnelProc
  Bootstrap -->|install bootstrap/manifest/redeem| TunnelProc
  Device -->|mTLS 行帧 :9443| TunnelProc
```

## 1. 四层职责

| 层 | 进程/通道 | 调用方 | 用途 |
|---|---|---|---|
| **admin** | `admin-api` `/admin/v1/robots/...` | A 端运维 | 设备台账、密钥治理、版本灰度、受控监控与远程动作 |
| **biz** | `biz-api` `/biz/v1/robots/...` | B 端业务 | 签发/吊销 scoped token、能力只读；不做 ROS 数据面 |
| **tunnel** | `:9443` 行帧 + `/install/v1` | 设备网关 / Bootstrap 引导器 | 行帧登录/能力/JWKS/业务帧；install 引导清单/发版元数据/末环绑证 |
| **internal** | 探针口 `/internal/v1/...` | 集群内服务 | 行帧代理、会话/遥测、踢线；服务身份 allowlist |

## 2. Admin

原则：管理 JWT + A 端 RBAC；写操作审计；控制类禁止调用方传入 ROS 名。

### 2.1 台账面

| 方法 | 路径 | 权限 | 用途 |
|---|---|---|---|
| `GET` | `/admin/v1/robots/devices` | `robot:device:read` | 分页查询 |
| `POST` | `/admin/v1/robots/devices` | `robot:device:write` | 按型号段发号建台账；租户可选 |
| `GET` | `/admin/v1/robots/devices/{robot_id}` | `robot:device:read` | 详情（无证书/私钥本体） |
| `POST` | `/admin/v1/robots/devices/{robot_id}/status` | `robot:device:write` | 启停；停用时断开现有隧道 |
| `POST` | `/admin/v1/robots/devices/{robot_id}/install-links` | `robot:device:write` | 签发一次性安装 URL（目标态指向 `/install/v1/bootstrap`） |
| `GET` | `/admin/v1/robots/devices/{robot_id}/install-status` | `robot:device:read` | 聚合绑证 / 最近链接 / 引导进度（`IB-05`） |
| `GET/POST/DELETE` | `/admin/v1/robots/devices/{robot_id}/keys` | keys read/write | 验签公钥版本治理（非 mTLS 证书） |
| `GET` | `/admin/v1/robots/devices/{robot_id}/version` | `robot:device:read` | 单机版本台账 |
| `GET` | `/admin/v1/robots/versions` | `robot:device:read` | 台账分页 |
| `GET` | `/admin/v1/robots/versions/summary` | `robot:device:read` | profile × firmware 分布 |

#### 2.1.1 注册与 SN

- 16 位机器可读 SN；品牌 + 型号段 + YYWW + 流水 + 校验位（sn-provisioning）。
- 调用方提交已登记**型号段**；平台生成 `robot_id`。
- 型号目录：暂时内置 `Q21` 四足导盲 / `Q31` 四足展示 / `Q41` 四足消防
  （`GET /admin/v1/robots/models` 只读）；后续扩展为 A 端型号 CRUD，
  发号仍只允许目录内 `active` 型号。
- `tenant_id` 可选；未分配前禁止 B 端签发该机 token。
- 注册不绑证书指纹。

#### 2.1.2 启停与断连

`disabled` 时：持久化停用 → internal `session:disconnect` 踢线 → 拒绝后续 `tunnel_hello` 与 token 签发。响应含 `tunnel_disconnect`（`sent`/`offline`/`unconfigured`/`failed`）。

#### 2.1.3 安装通道

> 完整选型与阶段机见 [安装 Bootstrap 契约规划](../../plans/robotgateway/install-bootstrap-contract-plan.md)。  
> **纠偏**：不得假设机端已有 ros_gateway；一次性链接打开的是 Bootstrap Installer。

| 步骤 | 面 | 接口 | 说明 |
|---|---|---|---|
| 签发 | admin | `POST .../install-links` | 一次性 `install_url`（bootstrap）+ 可选 `stage0_command`（服务端组装的一键命令）；token 只出现在本响应 |
| Stage-0 获客 | 静态/`install.sh` | （无 install API） | 平台 `deploy/robot/install.sh`：只下载并 exec `ros-gateway-bootstrap`；见 [robot-stage0-install](../../guides/robot-stage0-install.md) |
| 引导清单 | tunnel install | `GET /install/v1/bootstrap` | 校验 token；返回 robot_id、期望阶段、manifest 摘要、TTL 剩余（`IB-03` 已接线） |
| 发版元数据 | tunnel install | `GET /install/v1/manifest` | version / artifact_url / sha256 / sig / min_version / force_update；默认外仓 URL，可镜像改写（`IB-03`） |
| 前置→写配置 | 机端引导器 | （本地） | 前置检查 → ros_gateway 探测 → 下载或强制更新 → 写配置与证书 → 连通性检查 |
| 进度 | tunnel install | `POST /install/v1/progress` | 阶段上报（`IB-05`）；引导中失败默认不废票；不落 token |
| 兑换（末环） | tunnel install | `POST /install/v1/redeem` | 安装 token 鉴权；绑指纹；成功后作废；禁止下发 JWT 签发私钥 |
| 上线 | 行帧 | `tunnel_hello`… | 绑证后再正式 mTLS 登录 |

### 2.2 控制面

| 方法 | 路径 | 权限 | 用途 |
|---|---|---|---|
| `GET` | `.../control/session` | `robot:control:read` | 在线/密钥/scopes/read_topics/routable |
| `GET/DELETE` | `.../control/telemetry` | `robot:control:read` | 白名单快照 + 短租约 |
| `GET` | `.../control/actions` | `robot:control:read` | 动态目录：RBAC ∩ scopes ∩ resourceCatalog ∩ manifest |
| `POST` | `.../control/actions` | 见动作表 | 封闭动作；`reason` + `Idempotency-Key` |
| `WS` | `.../control/stream` | `robot:control:motion` | ≤20Hz 速度流 → `/cmd_vel_limited`；断流自动零速 |

### 2.3 与 ros2-interface-contract 覆盖

承接面：`A-action` / `A-stream` / `A-telem` / `B-ws` / `Out`。

- 20Hz `cmd_vel` → **A-stream**（平台资源 `/cmd_vel_limited`）。
- Mission / `cur_goal` / `initialpose` / charge power / voice / 模式切换 → **A-action**。
- §4 订阅 → **A-telem**（须在设备 `read_topics`）。
- 点云 → **Out**。
- 急停仅 `safety.emergency_stop` / `safety.set_emergency_stop`；禁止任意 call_service。

#### 封闭动作目录（摘要）

完整枚举与 params 以 OpenAPI `RobotControlAction` 为准；映射资源必须进入 `resourceCatalog`。

| 分组 | action 示例 | scope |
|---|---|---|
| 运动 | `motion.stop`/`zero`/`cmd_vel_limited`/`set_manual_mode`/`speed_*`/`lease_*` | `motion.*` |
| 导航 | `navigation.pause/resume/cancel/mission_submit/set_cur_goal/move_web/...` | `nav.mission` |
| 回充 | `nav.charge_*` / `nav.charge_power_on|off` | `nav.charge` |
| 本体 | `body.stand/lie/connect/disconnect/confirm_safe_release` | `body.*` |
| 模式 | `body.general_mode` / `body.stair_enter` | **独立** `body.general_mode` / `body.stair_enter` |
| 告警/语音/急停 | `hmi.*` / `voice.*` / `safety.*` | 对应 scope |

不进目录：`body.skill`、蜂窝/Wi-Fi、`/auth/revoke`、未登记服务、点云。

## 3. Biz（一期）

| 方法 | 路径 | 用途 |
|---|---|---|
| `POST` | `/biz/v1/robots/token` | 签发短时 JWT |
| `POST` | `/biz/v1/robots/tokens/{jti}/revoke` | jti 吊销 |
| `GET` | `/biz/v1/robots/{robot_id}/capabilities` | 可申请 scope 建议集 |

不做平台侧 ROS 代理；B 端可直连设备 `/rosbridge`。

## 4. Tunnel 行帧

通道：`:9443` mTLS，一行一 JSON。字段与时序以 [backend-integration-requirements.md](./backend-integration-requirements.md) §6 与上游 ros-gateway 0.1.0 为准；本文件不复制第二份字段表。

生命周期：`tunnel_hello` → `tunnel_login_ack` → `capability_manifest`/`capability_ack` → `auth.keys` → 回执 → 业务帧；`auth.revoke_keys` 仅平台→设备；`ping`/`pong` 心跳。

## 5. Internal

服务身份 + allowlist。端点见 `api/openapi/internal-robotgateway.yaml`。目标新增：`POST .../session:disconnect`。

Install 面与 internal 分离：`api/openapi/robot-tunnel-install.yaml`。

## 6. 边界与禁止清单

1. admin ≠ internal：不透传任意 ROS 名；A-stream 只允许约定速度消息。
2. biz 一期 ≠ 数据面。
3. 三口分离：`:9443` / `/internal/v1` / `/install/v1`。
4. 写资源唯一真相：`internal/robotgateway/domain/capability.go` 的 `resourceCatalog`。
5. 只读以设备 manifest 为准。
6. 离线不排队控制命令；stream 断线必须零速。
7. 未 redeem 不得生产登录；无租户不得发 B 端 token。安装链接首跳为 bootstrap，redeem 仅为引导末环。
8. 停用必断连。
9. SN 不编码租户。

## 7. 对账与落地

- OpenAPI 与本文同步；行帧不另造总表。
- `resourceCatalog` ↔ admin `controlActionCatalog` 必须对账（见 `capability` 包测试与控制动作表）。
- 运行时未接线的目标端点在 OpenAPI description 中标明「目标态」；合入实现后删除该标注。
