# 安装 Bootstrap 契约规划与技术选型

> **状态**：`IB-01`～`IB-07` 已完成（v0.4，2026-12-04）；`IB-07` 为平台侧离线联调，真机下载/`tunnel_hello` 挂账  
> **定位**：纠正「已有 ros_gateway → 直接 redeem」的倒果为因叙事，把机端安装收成 Bootstrap 引导全流程，并锁定混合发版与后续实现边界  
> **效力**：目标态契约与选型对后续合入有约束力；实现任务须回写「七、状态跟踪」  
> **上游**：[四层接口目标态](../../design/robotgateway/platform-api-surfaces.md) §2.1.3、[隧道 install OpenAPI](../../../api/openapi/robot-tunnel-install.yaml)、[后端接入要求](../../design/robotgateway/backend-integration-requirements.md)  
> **关联**：[契约对齐规划](./contract-alignment-plan.md)、[Admin 监控控制台规划](./admin-control-console-plan.md)、[filestore ADR-0020](../../adr/0020-filestore-domain-and-direct-upload.md)  
> **不适用范围**：ros_gateway 引导器/主程序二进制本体（外仓）、完整 OTA 业务域、真机现场安装验收（见 `IB-07` 未覆盖）  
> **Stage-0**：平台仓 `deploy/robot/install.sh` 仅负责下载并 exec 引导器；手册见 [robot-stage0-install.md](../../guides/robot-stage0-install.md)  
> **已确认选型**：发版权威 **1C 混合**；契约先行后 `IB-03`～`IB-06` 已接线，`IB-07` 离线演练已归档

---

## 一、背景与差距

### 1.1 事实基线

| 项 | 现状 |
|---|---|
| Admin 签发 | `POST /admin/v1/robots/devices/{robot_id}/install-links` 已契约化；实现见 `internal/robotgateway/app/install.go` |
| Install 兑换 | 仅 `POST /install/v1/redeem`（token + robot_id + cert_fingerprint） |
| 指纹绑定时机 | 迁移 `000054`：注册允许指纹为空；redeem 后写入 |
| 生产登录门禁 | `TunnelAuthenticator` 按证书指纹反查；未绑证拒绝 |
| 文档叙事 | [platform-api-surfaces](../../design/robotgateway/platform-api-surfaces.md) 安装通道 = 签发 → redeem → tunnel_hello |

### 1.2 差距判定

| 编号 | 差距 | 影响 |
|---|---|---|
| `G-IB-01` | 一次性链接被当成「已有 gateway 直接兑证」入口 | 裸机/旧包现场无法走通；与常规安装流程冲突 |
| `G-IB-02` | 无 bootstrap / 发版清单 / 强制版本基线契约 | 引导器不知道下哪个包、是否必须更新 |
| `G-IB-03` | 无包完整性（摘要/签名）约定 | 下载链路可被篡改且平台侧无统一校验契约 |
| `G-IB-04` | 无引导阶段机与进度回传 schema | A 端无法区分「引导中 / 待更新 / 已绑证 / 失败」 |
| `G-IB-05` | 失败重签与「引导中不废票」语义未写清 | 运维不知何时重签、何时可重试 |

### 1.3 本期裁决（2C）

- **做**：规划文档、技术选型、设计面与 OpenAPI **目标态**草案（标明「目标态 / 未接线」）。  
- **不做**：业务代码、迁移、前端页面、Bootstrap 二进制、filestore 实际上传流水线。  
- **实现**按 §五 `IB-03+` 另启波次。

---

## 二、设计决策

| 编号 | 决策 | 理由 | 代价 |
|---|---|---|---|
| `DD-1` | 独立轻量 Bootstrap Installer；链接入口 `/install/v1/bootstrap` | 与 ros_gateway 解耦，裸机可先拉起引导器 | 多一个机端制品与下载面 |
| `DD-2` | 发版权威采用混合（1C）：manifest 由平台签发/转发；`artifact_url` 默认外仓/CDN，可用镜像基址改写到 filestore 预签名 | 外仓继续做发版权威；内网/隔离环境可镜像而不强迫本仓托管所有包体 | 需配置镜像基址与 URL 改写规则 |
| `DD-3` | manifest 含 `sha256` + Ed25519 签名（可与发版 `SHA256SUMS` 对齐）；验签失败阻断 | 与仓库发版校验习惯一致，防篡改 | 需管理引导器信任的公钥集 |
| `DD-4` | manifest 声明 `min_version` / `force_update`；低于基线必须更新后才允许 redeem | 避免旧包带病上线 | 现场强制更新窗口需运维预案 |
| `DD-5` | `POST /install/v1/progress` 阶段上报 + Admin `install-status`（`IB-05`/`IB-06` 已实现） | A 端可观测是刚需；契约先行后随实现波次落地 | 无进度仓储时上报返回不可用 |
| `DD-6` | 引导中失败默认不废票（TTL 内可重试）；过期或 redeem 成功后作废；Admin 可再次签发 | 符合现场反复排障 | 同设备可能并存多条未兑换链接，需按最新有效票使用 |
| `DD-7` | 引导器写本地客户端证书/私钥；平台 redeem 只收 fingerprint；install 面禁止下发 JWT 签发私钥 | 保持现有安全边界 | CSR/本地 CA 流程仍由机端/运维约定 |

### 2.1 选型对比与否决

| 议题 | 候选 | 结论 |
|---|---|---|
| 包体托管 | 本仓强制 filestore / 纯外仓 / **混合** | **混合（1C）** |
| 链接首跳 | 直接 redeem / **bootstrap 清单** | **bootstrap** |
| 完整性 | 仅 HTTPS / 仅 sha256 / **sha256+Ed25519** | **摘要+签名** |
| 进度 | 无 / 契约预留 / **实现（IB-05）** | **已实现（DD-5）** |
| 安装前提 | 必须已有 ros_gateway | **否决**——由引导器按需安装/更新 |
| 浏览器直连 `:9443` | 允许 | **否决**——三口分离不变 |
| 一期上完整 OTA 域 | 与安装合并 | **否决**——安装引导 ≠ 运行期 OTA |

镜像改写配置键（暂定，实现波次再钉进配置中心）：`robot.install.artifact_mirror_base`（环境变量示意 `ROBOT_INSTALL_ARTIFACT_MIRROR_BASE`）。未配置时原样返回外仓 `artifact_url`。

---

## 三、目标态流程

```mermaid
flowchart TD
  AdminIssue[Admin签发install链接] --> OpenLink[机端打开一次性URL]
  OpenLink --> Bootstrap[GET_install_v1_bootstrap]
  Bootstrap --> Preflight[前置检查]
  Preflight -->|不通过| Block[阻断并给出修复项]
  Preflight -->|通过| Probe[ros_gateway探测]
  Probe -->|不存在| Fetch[下载最新发版包]
  Probe -->|低于基线或force_update| Update[校验签名后强制更新]
  Probe -->|版本合格| Write[写配置与证书]
  Fetch --> Write
  Update --> Write
  Write --> Reach[连通性检查]
  Reach -->|失败| Reach
  Reach -->|通过| Redeem[POST_install_v1_redeem]
  Redeem --> Hello[tunnel_hello正式上线]
```

### 3.1 阶段枚举（progress schema）

| stage | 含义 | 废票？ |
|---|---|---|
| `preflight` | 架构/OS/磁盘/权限/时钟/网络出口 | 否 |
| `probe` | 是否安装、当前版本、是否强制更新 | 否 |
| `fetch` | 下载或更新包并校验摘要/签名 | 否 |
| `write` | 写入 tunnel 端点、robot_id、本地证书材料 | 否 |
| `reach` | DNS/TLS 到 install 与 `:9443` | 否 |
| `redeem` | 提交指纹；成功后 token 作废 | 成功则是 |
| `failed` | 不可恢复失败（可选附 reason） | 否（可重试或重签） |

---

## 四、目标态 API 草案

> 下列路径写入 [robot-tunnel-install.yaml](../../../api/openapi/robot-tunnel-install.yaml)；`IB-03`～`IB-05` 后平台侧已接线。

### 4.1 Tunnel install 面（安装 token 鉴权）

| 方法 | 路径 | 状态 | 说明 |
|---|---|---|---|
| `GET` | `/install/v1/bootstrap` | **已实现** | 校验 token；返回 robot_id、期望阶段、manifest 摘要、TTL 剩余 |
| `GET` | `/install/v1/manifest` | **已实现** | 按 arch/os 过滤的发版元数据；可对 `artifact_url` 做镜像改写 |
| `POST` | `/install/v1/progress` | **已实现** | 阶段上报；不延长 token TTL；审计不含 token 原文 |
| `POST` | `/install/v1/redeem` | **已有（末环）** | 版本门禁通过后绑证；成功作废链接 |

**Manifest 关键字段**：`version`、`artifact_url`、`sha256`、`sig`（Ed25519）、`min_version`、`force_update`、`arch`、`os`。

### 4.2 Admin 面（RBAC）

| 方法 | 路径 | 状态 | 说明 |
|---|---|---|---|
| `POST` | `/admin/v1/robots/devices/{robot_id}/install-links` | **已实现** | 返回 URL 指向 `/install/v1/bootstrap?token=…` |
| `GET` | `/admin/v1/robots/devices/{robot_id}/install-status` | **已实现** | 聚合绑证、最近链接与最近 progress（无 token） |

### 4.3 硬边界（不变）

1. 三口分离：`:9443` / `/internal/v1` / `/install/v1`。  
2. redeem / bootstrap / manifest **不**下发 JWT 签发私钥或业务控制能力。  
3. 未 redeem 绑证不得生产 `tunnel_hello`。  
4. 无租户不得发 B 端 token。  
5. 浏览器不直连设备口行帧。

---

## 五、任务全景

| 顺序 | 任务 | 依赖 | 本期 | 验收形态 |
|---|---|---|---|---|
| 1 | `IB-01` 立项与本规划登记 | 无 | **是** | 本文 + `docs/plans/README.md` 入口 |
| 2 | `IB-02` OpenAPI 目标态与 `platform-api-surfaces` 同步 | `IB-01` | **是** | install YAML 含 bootstrap/manifest/progress；§2.1.3 全流程 |
| 3 | `IB-03` bootstrap/manifest 服务实现 + 镜像改写 | `IB-02` | **已完成** | 单测：外仓 URL / 镜像改写 / 验签字段齐全 |
| 4 | `IB-04` redeem 与引导门禁（实现侧校验策略） | `IB-03` | **已完成** | 未达 min_version / force_update 未达标拒绝 redeem |
| 5 | `IB-05` progress 持久化 + Admin install-status | `IB-03` | **已完成** | 阶段回传可查；审计不含 token 原文 |
| 6 | `IB-06` A 端安装态 UI | `IB-05` | **已完成** | 详情页「安装引导」页签：签发一次展示 + 进度态 |
| 7 | `IB-07` 联调：裸机 bootstrap → 下载 → 绑证 → hello | `IB-03`～`IB-05` | **离线已完成** | 演练记录；真机挂账见记录「未覆盖」 |

---

## 六、非目标与风险

**非目标**

- Bootstrap / ros_gateway 源码与发版流水线（外仓）。  
- 运行期灰度 OTA、差分包、远程回滚业务域。  
- 经 install 面分发业务 JWT 或控制能力。  
- Bootstrap / ros_gateway 外仓发版流水线与真机现场验收（`IB-07` 挂账项）。

**风险**

| 风险 | 缓解 |
|---|---|
| 外仓 URL 在隔离网络不可达 | 混合镜像（DD-2） |
| 引导器信任根轮换 | manifest 多签或公钥集版本字段（实现波次补） |
| 同设备多未兑换链接 | 运维使用最新签发；后续可加「作废未兑换」Admin 动作 |
| 离线联调被当成真机已通 | 演练记录强制写「未覆盖」；`--live` 显式拒绝自动假装成功 |

---

## 七、状态跟踪

| 任务 | 状态 | 证据 |
|---|---|---|
| `IB-01` 本规划 | 已完成 | `docs/plans/robotgateway/install-bootstrap-contract-plan.md` |
| `IB-02` 契约/设计同步 | 已完成 | `api/openapi/robot-tunnel-install.yaml`、`docs/design/robotgateway/platform-api-surfaces.md` §2.1.3、`docs/plans/README.md`、`backend-integration-requirements.md` §10 |
| `IB-03` bootstrap/manifest + 镜像改写 | 已完成 | `app/install.go`、`transport/install`、`ROBOT_INSTALL_ARTIFACT_*` / `ROBOT_INSTALL_ARTIFACT_MIRROR_BASE`；单测外仓/镜像/arch |
| `IB-04` redeem 版本门禁 | 已完成 | `RedeemInput.GatewayVersion`；低于 `min_version` 或未达 force 目录版本 → 403 |
| `IB-05` progress + install-status | 已完成 | 迁移 `000057`；`POST /install/v1/progress`；`GET .../install-status`；单测 |
| `IB-06` A 端安装态 UI | 已完成 | `device-detail` 安装引导页签 + 签发 Modal 一次展示 |
| `IB-07` 联调演练 | 离线完成 / 真机挂账 | `scripts/ops/robot-install-bootstrap-drill.sh`；`docs/incident/drills/2026-12-04-install-bootstrap.md`；`TestInstallBootstrapDrillPath` |

---

## 八、回滚

- `IB-01`/`IB-02` 文档：还原对应 Markdown/OpenAPI 即可。  
- `IB-03`/`IB-04`：还原 `InstallService` / install HTTP 面与 runtime 装配。未配置制品环境变量时 manifest 返回 404，redeem 无版本门禁。  
- `IB-05`：执行 `000057` down；还原 progress 仓储与 Admin install-status。  
- `IB-06`：还原 web-admin 设备详情安装页签与相关 API/文案。  
- `IB-07`：删除演练脚本/记录/产物即可；不影响运行时行为。
