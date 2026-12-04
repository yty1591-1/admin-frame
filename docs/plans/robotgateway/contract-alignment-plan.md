# 机器人网关 0.1.0 契约对齐开发规划

> **状态**：执行中（v1.0，2026-12-01）；基线 `e48a893`（`v1.5.0-21`）
> **定位**：把上游 `ros-gateway` 0.1.0 契约（平台侧收口见 [后端接入要求](../../design/robotgateway/backend-integration-requirements.md)）与本仓库 `internal/robotgateway`、`cmd/robot-tunnel` 之间的契约差距，拆成按序可执行、可验收、可回滚的任务包
> **效力**：任务范围与验收标准对合入有约束力；关闭须回写「六、状态跟踪」并附命令与输出
> **上游任务**：[剩余工作规划](../remaining-work-plan.md) `RW-10`～`RW-17`（本文件是它们的落地版，编号映射见 §4.0）
> **相关决策**：[ADR-0021](../../adr/0021-robot-tunnel-internal-control-api.md)（内部通道形态）、[ADR-0022](../../adr/0022-robot-telemetry-snapshot.md)（遥测落地）
> **不适用范围**：设备侧 Rust 网关实现（不在本仓库）、`ENT-25` ABAC、Registry/SN/CA 服务本体（`RW-37`）
> **执行方式**：`GA-*` 按序推进，控制面（GA-02～GA-08）全部完成后才进入数据面（GA-09）

---

## 一、背景与判定

### 1.1 事实基线

| 项 | 取值 |
|---|---|
| 上游契约 | `ros-gateway` 0.1.0（外仓运维/集成文档）；本仓收口见 `docs/design/robotgateway/` |
| 本仓库隧道实现 | `internal/robotgateway/transport/tunnel/server.go`，215 行，单文件会话循环 |
| 本仓库设备身份 | `internal/robotgateway/app/tunnel.go`（mTLS + 证书指纹绑定） |
| 本仓库密钥预置 | `internal/robotgateway/app/provision.go`（`auth.keys` → 等 `auth.keys.ack` → 激活） |
| 装配 | `cmd/robot-tunnel` 独立进程；Helm `workloads.tunnel`；迁移 `000042`/`000043` |
| 验证现状 | `go build` 与 `go test ./internal/robotgateway/...` 全绿；e2e 8 条 |

### 1.2 差距判定（代码证据）

会话循环只识别两个入站 op（`server.go:163`、`server.go:169`），其余入站帧被静默丢弃：

| 编号 | 差距 | 契约依据 | 代码证据 | 生产影响 |
|---|---|---|---|---|
| `G-01` | `tunnel_hello` 不解析 `firmware_version` / `ros_profile` / `ros_distro` | §6.2 | 全仓库 0 处引用；`frame` 结构体只有 3 字段（`server.go:106`） | 无法建灰度矩阵，双版本设备不可区分 |
| `G-02` | 无 `capability_manifest` / `capability_ack` | §5.4、§6.4、§6.5 | 全仓库无该 op | 设备零权限，业务帧全 `deny_scope` |
| `G-03` | 不回应 `ping` | §6.8、§8.2 | 无 ping/pong 分支 | 遥测延迟被拉到整个心跳周期，观测上像"设备掉线" |
| `G-04` | `auth.keys` 只认 `auth.keys.ack` | §6.6 | `server.go:163` 严格比对 `Op == "auth.keys.ack"` | 0.1.0 只回 `status`，密钥永不激活（fail-closed 下等于永久零权限） |
| `G-05` | `auth.revoke_keys` 方向反了 | §6.7 | `server.go:169-175` 按设备→平台处理并回 ack | 设备可主动吊销平台信任密钥；真正的平台侧紧急吊销无入口 |
| `G-06` | 契约 18 条用例无落地 | §13.1 | 现有 e2e 8 条，均围绕旧草案 | 改动无回归网，契约漂移不可见 |
| `G-07` | 文档双份基线 | §14 | `docs/design/robotgateway/backend-integration-requirements.md` 仍是旧示例（`SN-ROBOT-001`，无版本字段） | 下一位实现者照旧示例编码 |
| `G-08` | 数据面四类业务帧与遥测分发缺失 | §7、§8 | 无 `subscribe`/`publish`/`call_service`/遥测分支 | 即使授权打通也"控不了、看不到" |

### 1.3 `RW-10` 的结论（本规划的前置裁决）

`RW-10` 要求先确认现场固件版本再动代码。本仓库无法自行取得设备侧 `tunnel_hello` 首帧（无设备、无现场通道），因此按以下方式消解该前置，而不是把它挂成阻塞：

- **裁决**：服务端同时兼容两种回执（`auth.keys.ack` 与 `status`）与"有/无 manifest"两种设备。旧固件走原路径，新固件走 0.1.0 路径，由 `firmware_version` 是否可解析区分，不做硬拒绝。
- **依据**：契约 §14 明确"新增可选字段是兼容变更"；`capability_ack` 静默、`granted:[]` 等价吊销，两套语义可并存。
- **验证方式**：真机联调时以 `tunnel_hello` 原文与 `robotgateway_tunnel_hello_total{firmware_known}` 指标核对，结论回填本节。
- **不做**：不以"固件版本未知"为由拒绝登录（会把旧设备整体踢下线，且无法灰度）。

---

## 二、设计决策

| 编号 | 决策 | 理由 | 代价 |
|---|---|---|---|
| `DD-1` | 双版本兼容：回执两路都激活，manifest 缺失按零权限处理 | 现场固件版本不可核实（§1.3），硬切会全量失联 | 需幂等激活与"零权限"可观测性 |
| `DD-2` | 控制面（身份/授权/心跳/密钥）先于数据面（业务帧/遥测） | 控制面是数据面的前置闸门；数据面依赖授权结果，顺序颠倒会写出无授权的旁路 | 数据面延后一个阶段（`GA-09`） |
| `DD-3` | 新增 `internal/robotgateway/protocol` 包承载帧编解码与校验，纯函数、无 IO | 会话循环只做调度；帧格式可单测，避免 215 行循环继续膨胀 | 多一个包与一层转换 |
| `DD-4` | 授权裁剪 = 清单候选 ∩ 已知 scope 目录 ∩ 策略白名单 − 策略拒绝名单；结果为空则 ack `granted:[]` | 契约要求"按租户/工单裁剪"，工单系统未接入；先用显式策略对象承载裁剪逻辑，接入时只换实现 | 默认策略等价"全量候选"，需在文档标注默认假设 |
| `DD-5` | 单帧超过 1 MiB 直接断链，不做帧边界重同步 | `bufio.Reader` 无法在超限后可靠丢弃剩余字节，继续读会把残余数据当新帧解析 | 与契约 §7.7"会话继续"存在偏差，登记为已知偏差 |
| `DD-6` | 固件台账先落内存（`DeviceFirmwareLedger`）+ 指标，持久化留待 `GA-10` | 台账服务于灰度决策，当前无跨重启需求；先让数据可见 | 进程重启丢历史，需在运维文档标注 |

---

## 三、任务全景

| 顺序 | 任务 | 对应 `RW` | 依赖 | 验收形态 |
|---|---|---|---|---|
| 1 | `GA-01` 立项与计划登记 | — | 无 | 本文档 + `docs/plans/README.md` 入口 |
| 2 | `GA-02` `tunnel_hello` 字段与版本台账 | `RW-11` | 无 | 单测 3 例 + 台账记录 |
| 3 | `GA-03` `capability_manifest` / `capability_ack` | `RW-12` | `GA-02` | 单测 + e2e：清单→ack→授权落库 |
| 4 | `GA-04` `ping` / `pong` | `RW-13` | 无 | e2e：心跳往返，会话存活 |
| 5 | `GA-05` `auth.keys` 回执兼容 | `RW-14` | 无 | e2e：`status` 与 `ack` 两路均激活，幂等 |
| 6 | `GA-06` `auth.revoke_keys` 方向纠正 | `RW-15` | 无 | e2e：平台下发清空信任；入站帧不再吊销 |
| 7 | `GA-07` 契约用例补齐 | `RW-16` | `GA-02`～`GA-06` | 控制面用例全绿，覆盖表登记 |
| 8 | `GA-08` 文档基线同步 | `RW-17` | `GA-02`～`GA-07` | `check-doclinks` 绿，scope 双向对账 |
| 9 | `GA-09` 数据面业务帧与遥测 | `RW-16` 剩余 | `GA-03`、`GA-07` | 待启动（见 §4.9） |
| 10 | `GA-10` 台账持久化与灰度矩阵 | `RW-37` 前置 | `GA-09` | 触发式 |
| 11 | `GA-11` 隧道控制通道 ADR | `RW-37` 前置 | 无 | `GA-06b`、`GA-09` 的共同前置 |
| 12 | `GA-12` 会话注册表与亲和路由 | `GA-11` 未决 1 | `ADR-0023` | 单测 + e2e：命中/未命中/过期/写失败四态 |
| 13 | `GA-13` 多副本部署与演练 | `GA-12` | `GA-12` | `replicas>1` 渲染 + 缩容/滚动演练记录 |

---

## 四、任务分解

### 4.0 编号映射

`RW-11`→`GA-02`、`RW-12`→`GA-03`、`RW-13`→`GA-04`、`RW-14`→`GA-05`、`RW-15`→`GA-06`、`RW-16`→`GA-07`（控制面部分）+`GA-09`（数据面部分）、`RW-17`→`GA-08`。`RW-10` 由 §1.3 裁决关闭。

### GA-01 立项与计划登记

- **落点**：本文件；`docs/plans/README.md`「机器人网关」段增加入口；`remaining-work-plan.md` §八 标注 `RW-10` 已裁决。
- **验收**：`bash scripts/ci/check-doclinks.sh docs` 通过。

### GA-02 `tunnel_hello` 字段与版本台账

- **目标**：登录即拿到设备版本矩阵，且**缺失/非法字段不阻断登录**。
- **落点**：
  - `internal/robotgateway/protocol/hello.go`：`ParseHello` 解析 `firmware_version`（三段式）、`ros_profile`（`spike`/`rk3588`）、可选 `ros_distro`；用指针字段区分"缺失"与"空串"。
  - `internal/robotgateway/app/ledger.go`：`DeviceFirmwareLedger` 记录最近一次上报与问题清单。
  - `internal/robotgateway/transport/tunnel/server.go`：登录成功后写台账并打日志。
- **验收**：单测三例——缺字段仅记录、非法 semver 仅记录、未知 profile 仅记录，三者均 `ok:true` 登录成功。

### GA-03 `capability_manifest` / `capability_ack`

- **目标**：设备上报清单后平台按策略裁剪并回 ack；未 ack 的设备保持零权限。
- **落点**：
  - `protocol/manifest.go`：解析 `schema`/`revision`/`profile`/`topics`/`services`/`extensions`；`CandidateScopes` 汇总条目声明的 scope（`+` 连接，`-` 表示无需能力）。
  - `app/capability.go`：`CapabilityPolicy`（`GrantedScopes`）+ `ScopePolicy`（白名单/拒绝名单）+ `CapabilityNegotiator`（校验 revision、裁剪、写会话状态）。
  - `transport/tunnel/server.go`：收到清单 → 裁剪 → 回 `capability_ack`（**静默，不等回执**）。
- **验收**：
  1. 清单 → ack → 会话状态记录 `granted` 与 `revision`；
  2. 裁剪结果为空 → ack `granted:[]` 且会话标记零权限；
  3. 清单未出现的 scope 不出现在 ack；
  4. `schema` 不支持 → 不回 ack，回 `status{code:"unsupported_op"}`，会话继续。

### GA-04 `ping` / `pong`

- **目标**：入站 `ping` 必回 `pong`，回填 `ts_ms`。
- **落点**：`protocol/frame.go` 的 `PongFrame`；`server.go` 分派分支；`observability` 增加心跳计数。
- **验收**：e2e 连续 10 个心跳周期无断连；`pong.ts_ms` 与 `ping.ts_ms` 一致（原样回填）。

### GA-05 `auth.keys` 回执兼容

- **目标**：`status{level:info}` 与 `auth.keys.ack` 两路都能激活，且重复回执幂等。
- **落点**：`server.go` 的 `status` 分支识别密钥回执（未激活时）；`MarkProvisioned` 幂等（重复调用不重复激活、不报错）。
- **验收**：e2e 三例——只回 `status` 能激活、只回 `ack` 能激活、两路都回不重复激活；无回执超时保持未激活（fail-closed）。

### GA-06 `auth.revoke_keys` 方向纠正

- **目标**：吊销由平台发起；设备发来的同名字帧不再被当作授权吊销。
- **落点**：
  - `server.go`：删除入站吊销分支，改为回 `status{level:error,code:"unsupported_op",msg:"auth.revoke_keys is platform-initiated"}` 并告警，**不改密钥状态**。
  - `tunnel.Server.RevokeKeys(ctx, robotID)`：向在线会话下发 `auth.revoke_keys` 并把会话密钥状态置为未就绪。
  - `tunnel.Server.ProvisionKeys(ctx, robotID)`：重新下发 `auth.keys`（恢复路径）。
- **验收**：e2e——入站吊销帧不触发 `RevokeAll`；平台下发后会话 `KeysReady=false`；重新下发 `auth.keys` 后恢复。
- **`GA-06b`（已完成）**：`admin-api` 与 `robot-tunnel` 分属不同进程，下发通道按 ADR-0021 落成——隧道侧 `internal/robotgateway/transport/internalapi` 提供 `keys:revoke` / `keys:provision` / `session` 三个只读或动作端点，鉴权为服务身份允许清单；`admin-api` 侧 `cmd/internal/robottunnelclient` 从 `ROBOT_TUNNEL_INTERNAL_URL` / `ROBOT_TUNNEL_SERVICE_IDENTITY` 装配，未配置时降级为「只落库」并在响应 `tunnel_dispatch` 标记 `unconfigured`；chart 已在 `workloads.tunnel.enabled=true` 时向 admin 注入该 URL 与身份、向 tunnel 注入允许清单（`helm template` 双场景校验）。

### GA-07 契约用例补齐（控制面）

- **目标**：把 §13.1 中可在控制面验证的用例落成 e2e 表。
- **落点**：`internal/robotgateway/transport/tunnel/tunnel_e2e_test.go` 增补；`protocol` 与 `app` 层单测。
- **验收**：控制面用例全绿，覆盖表写入 §6；其中至少 3 条在旧实现上会失败（无 ack 零权限、`status` 回执不激活、`ping` 无回应），以证明用例有效。

### GA-08 文档基线同步

- **落点**：`docs/design/robotgateway/backend-integration-requirements.md` 换成 0.1.0 基线：`tunnel_hello` 示例补 `firmware_version`/`ros_profile`，新增 manifest 章节，回执语义改为"`status` 为准、`ack` 兼容"；scope 表与 `internal/robotgateway/domain/capability.go` 双向对账。
- **验收**：`bash scripts/ci/check-doclinks.sh docs` 绿；`grep -R "SN-ROBOT-001" docs/design/robotgateway` 无残留；scope 名单一一对应。

### GA-09 数据面业务帧与遥测（已完成）

- **范围**：`subscribe`/`unsubscribe`/`publish`/`call_service` 四类出站帧 + `status` 关联 + 入站 `publish` 遥测分发；scope 闸门按 §7.1 判定链；超时按 ADR-0021 决策 4。
- **落地**：
  - `protocol`：四类出站帧渲染（`msg`/`args` 强制 JSON 对象）、入站遥测解析（带 `id` 的 `publish` 不当遥测）。
  - `app`：`TelemetrySink`/`TelemetryReader` + `TelemetryCache`（最新值、64 话题/设备、按最久未更新淘汰、淘汰回调计数）；`DeviceRejectError`/`ErrDeviceTimeout`/`ErrScopeDenied`/`ErrResourceNotFound` 下沉到 app 层，避免两个 transport 互相依赖。
  - `transport/tunnel`：`pending` 请求表按 `id` 关联应答、5 s 超时、迟到应答只记日志；订阅登记与会话同生共死；遥测丢弃按 `unsubscribed`/`no_session`/`cache_evicted`/`malformed` 分类计数。
  - `internalapi`：新增 `subscriptions`（POST/DELETE）、`publish`、`services:call`、`telemetry` 五个端点；设备失败码映射见 ADR-0021 §5.1。
  - `robottunnelclient`：对应五个方法 + `APIError`（`errors.Is` 可匹配离线/越权/找不到/配额/超时哨兵）。
- **验收**（已达）：mock 设备完成"订阅 → 收遥测 → 下发运动帧 → 收 `status`"闭环；`deny_scope`/`not_found`/`mode_locked` 三类码分别映射到 40300/40400/40900；超时返回 50300 且不补发帧（e2e 断言超时后无第二帧）。
- **边界**：运动仲裁（租约 `generation`、模式切换的幂等性）在设备侧实现，平台只负责透传与失败码分流；平台侧不缓存运动状态，也不重发超时帧。

### GA-10 台账持久化与灰度矩阵（已完成）

- **范围**：把 `GA-02` 的进程内台账落到库，并提供灰度决策用的只读查询与分布。
- **落地**：
  - **独立表而非增列**：新增 `robot_gateway_device_ledger`（迁移 `000046`）。理由：设备行由管理面在注册时创建、版本由隧道在登录时写入，合成一张表会让每次管理面写设备都承担「别把版本列覆盖成 NULL」的隐性约束；独立表也便于后续加保留策略而不动身份表。
  - **写穿而非替换**：`DeviceFirmwareLedger.Record` 先写内存（读路径不依赖库延迟），再 `Upsert` 落库；**库写失败只返回错误给调用方记日志，不回滚内存、不阻断登录**（台账是观测数据，不是鉴权前置）。
  - **Upsert 单语句**：`INSERT ... ON DUPLICATE KEY UPDATE`，避免「先查再写」在并发登录下丢失更新。
  - **只读接口**（复用 `robot:device:read`）：`GET /admin/v1/robots/devices/{robot_id}/version`、`GET /admin/v1/robots/versions`（可按 `ros_profile`/`firmware_version` 过滤）、`GET /admin/v1/robots/versions/summary`（profile × 版本分布）。未装配台账仓储时不注册这三条路由，避免指向 nil 依赖。
  - **分布指标** `robotgateway_tunnel_ledger_devices{profile,firmware}`：只反映**本进程**内存台账（重启从零开始），help 文案已写明「不是集群分布」；集群分布以管理面 `summary` 为准。
- **验收**（已达）：迁移门禁 `check-migrations` 通过；仓储内存/持久化各 5 条用例（含 `ON DUPLICATE KEY UPDATE`、`GROUP BY`、空结果映射 404）；写穿失败仍保留内存有单测；e2e 断言登录后台账仓储可查到 `0.1.0 / rk3588 / humble`；管理面 7 条用例（含未装配时路由 404）。
- **边界**：只保留最新一次上报，无历史（历史由日志承担）；设备停用后保留最后状态供排障；多副本下指标只反映本副本。

### GA-11 隧道控制通道 ADR（`GA-06b` / `GA-09` 的共同前置）

- **问题**：`admin-api`、`biz-api` 与 `robot-tunnel` 是独立进程。凡是「平台 → 设备」的动作（紧急吊销下发、订阅、发布、调用服务），都需要一条进程间通道；仓库目前没有这条通道，也没有既定形态。
- **为何不能跳过**：控制面（`GA-02`～`GA-08`）的价值由设备侧主动驱动（设备发 hello/manifest/ping，平台被动响应），无调用方也能生效；数据面相反，没有调用方就永远不产生流量，先写只会得到无人调用的代码面。
- **要做的事**：出一篇 ADR 决定通道形态（内部 HTTP API + 服务间鉴权 / gRPC / 消息队列），明确鉴权主体、幂等键、超时与错误映射，并给出 `robot-tunnel` 侧的接口草案。
- **产出**（2026-12-01 完成）：[ADR-0021](../../adr/0021-robot-tunnel-internal-control-api.md) 定形态（`/internal/v1` HTTP + 服务身份允许清单 + 幂等键 + 超时/错误映射），[ADR-0022](../../adr/0022-robot-telemetry-snapshot.md) 定遥测落地（进程内快照 + `TelemetrySink`，不做集中存储）。
- **验收**：两篇 ADR 已合入；`GA-06b` 与 `GA-09` 各自在 ADR-0021 的端点表中指名落点；本文「六、状态跟踪」已回写。
- **解锁后的顺序**：`GA-06b`（吊销/恢复 HTTP 接线，改动小、风险低、先止血）→ `GA-09`（数据面四类帧 + 遥测快照）。
- **未决（不影响开工）**：身份头注入前提、调用方客户端形态见 ADR-0021 后续未决 2、3；**多副本会话亲和**已另立 [ADR-0023](../../adr/0023-robot-tunnel-session-affinity.md) 并拆成 `GA-12` / `GA-13`。


### GA-12 会话注册表与亲和路由

- **依据**：[ADR-0023](../../adr/0023-robot-tunnel-session-affinity.md)；逐条任务、动手前裁决与验收矩阵见[GA-12/GA-13 任务清单](./ga12-ga13-task-list.md)。
- **范围**：迁移 `000047` 建 `robot_gateway_tunnel_session`；领域与仓储（MySQL + 内存）；登录写入、心跳续期、断开删除（带连接令牌防迟到删除）；`robottunnelclient` 两跳路由与 DNS→IP 回退；开关 `ROBOT_TUNNEL_AFFINITY`；四类指标。
- **落地**：
  - 迁移 `000047`：`robot_id` 主键、`pod_name`/`pod_ip`/`generation`/`expires_at`，`expires_at` 与 `pod_name` 建索引。**不存** `keys_ready`、能力位、订阅——这些随会话消失，库旁路会让内存与库分叉。
  - 仓储：`Upsert` / `Renew`（条件更新，不 upsert）/ `InsertIfAbsent`（仅补缺）/ `Delete` / `Lookup` / `SweepExpired`（`<=` 边界 + `expires_at, robot_id` 稳定排序 + 批量上限）。内存与 MySQL 行为一致；MySQL 只忽略 1062，不吞其他错误。
  - `app.SessionAffinity`：`Register` 在本地锁内完成仓储写与本地状态；写失败**保留令牌**且不设 `lastRenew`，下个心跳走 `InsertIfAbsent` 安全补缺；一旦确认别副本已持有，永久关闭本连接的补缺资格（不抢回）；`RenewGeneration` 只对原令牌生效；`Unregister` 先在同锁摘除本连接、再条件删库，删除失败也不允许死连接复活。
  - `transport/tunnel`：`track()` 在同一把 `s.mu` 内完成连接替换、本地状态初始化与 `Register`，保证内存当前连接与注册表当前记录是同一次登记；`untrack()` 只在仍是当前连接时清理；断开用脱离取消的上下文删除，避免 ctx 已取消导致记录要等 TTL。
  - 内部 API：新增 `GET /internal/v1/robots/{id}/route`（集群视图，未命中/过期 `40900`、仓储故障 `50300`），`GET .../session` 保持本副本视图（`40400`）并增 `pod`/`routable`；响应统一回带 `X-Robot-Tunnel-Replica`。
  - 客户端：`endpoints()` 返回候选地址，**只在 httptrace 判定「未取得连接 + 未写出请求 + 非超时/取消 + DNS 或 dial 错误」时回退**；已发送后的断连/截断/超时返回 `RequestError{ResultUnknown}`（`ErrOutcomeUnknown`）且不重发；每逻辑写请求独立随机幂等键、回退沿用同键；禁 redirect、禁 Transport 复用与 `GetBody` 自动重放；`/route` 返回的 pod / IP / 端口做合法性校验。
- **验收**（已达）：注册表三层（内存 / MySQL / 应用）普通测试全绿；新副本接管后旧连接的续期与删除都不再改记录；初始登记失败后下个心跳补缺、且不抢别副本；同 pod 旧连接的心跳与注销不影响新连接；过期边界与清理排序一致；`/route` 命中/未命中/过期/仓储故障四态分别映射 `hit`/`miss`/`stale`/`error` 且码为 200/409/409/503；pod 不可达返回 `40900` 文案含 `affinity_unreachable`；写失败仍完成登录并计数。
- **未完成**：`go test -race` 在本机（Windows）编译后启动即 `0xc0000139`（加载器缺入口点），**未取得竞态检测证据**，不能声称 race 通过。
- **回滚**：开关置 `off` 后客户端退回 Service 地址，表保留不读。

### GA-13 多副本部署与演练

- **范围**：chart 放开 `workloads.tunnel.replicas>1`（`autoscaling` 仍关闭，按连接数人工扩容）；`cronjob-robot-session-sweep.yaml` 有界清理过期记录；缩容与滚动更新演练脚本；扩容不均衡的运维说明。
- **落地**：
  - chart 统一开关 `robotTunnelAffinity.mode`（两端注入），tunnel 侧注入 `POD_NAME`/`POD_IP`（downward API），admin 侧注入 `ROBOT_TUNNEL_HEADLESS_HOST`/`_INTERNAL_PORT`。
  - **拒绝渲染**的组合：`replicas>1` 但亲和 `off`、启用 HPA、非 StatefulSet、缺内部 Service、非 MySQL（注册表需共享存储）、内层 `tunnel.enabled=false`、非法端口、`env` 重复覆盖受管变量。
  - 单副本默认不生成 tunnel PDB（`minAvailable` 在单副本下会阻塞节点排水）；多副本显式开启才渲染。
  - 过期清理：`cmd/worker -robot-session-sweep` 一次性有界模式（固定截止时刻、批大小/批数/超时上限、非 MySQL 拒绝），由 CronJob 定时触发并复用 worker 的镜像与配置引导。
  - 演练：`scripts/ops/robot-tunnel-drill.sh` 默认 `--offline`（只渲染 1/2/3 副本与 10 类非法组合，不碰集群）；`--live` 必须显式给 `--execute --context --namespace` 与具体 StatefulSet，先校验 headless 与亲和开关，只动指定资源并查 rollout。
- **验收**（本地已达）：`helm lint` 通过；`helm template` 在 dev/kind/staging/prod 四套 values 下均渲染成功（含 `--api-versions monitoring.coreos.com/v1`）；1/2/3 副本与全部反例匹配预期；`robotSessionSweep.enabled=true` 渲染出 CronJob、`workloads.tunnel.pdb.enabled=true` 渲染出 PDB；`bash -n` 与 `--offline` 退出 0；`go test ./cmd/worker` 通过。
- **口径修正**：原先写的「`helm template` 在 `replicas=2` 下渲染出两个 Pod 与 headless 记录」**不成立**——模板只输出 `replicas: 2` 的 StatefulSet 对象，Pod 与 DNS 记录由集群控制器产生，本地渲染看不到。真实副本数与 DNS 只能在集群里核对。
- **未执行（须单独验收）**：真实集群扩缩容 / 滚动更新 / 设备断连后退避重连耗时 / 延时分位数 p50-p95。演练脚本与 runbook 已注明这些数据未采集，不得以本地渲染替代。
- **前置**：`GA-12` 全绿。**不做**：drain 工具与跨集群路由（ADR-0023 后续未决 3、4）。
- **任务拆解**：见[GA-12/GA-13 任务清单](./ga12-ga13-task-list.md) `T10`～`T13`。

---

## 五、门禁与验收命令

| 场景 | 命令 |
|---|---|
| 编译 | `go build ./internal/robotgateway/... ./cmd/robot-tunnel/...` |
| 单测 | `go test ./internal/robotgateway/...` |
| 契约 e2e | `go test ./internal/robotgateway/transport/tunnel/ -run Tunnel -v` |
| 文档链接 | `bash scripts/ci/check-doclinks.sh docs` |
| 静态检查 | `golangci-lint run ./internal/robotgateway/...` |

Windows 开发机若无 `bash`/Docker，以 WSL 或 CI 结果为准；不得以"本机跑不了"作为关闭依据。

---

## 六、状态跟踪

> 证据基线：2026-12-01。`go test ./internal/robotgateway/... -count=1` 12 个包全部 `ok`（新增 `protocol` 包 21 条单测）；`go build ./...` 通过；`golangci-lint run ./internal/robotgateway/...` 输出 `0 issues`；`bash scripts/ci/check-doclinks.sh docs` 输出「180 个文件，1462 条相对链接，OK」。

| ID | 任务 | 状态 | 证据 |
|---|---|---|---|
| `GA-01` | 立项与计划登记 | 已完成 | 本文件；`docs/plans/README.md` 已加入口；doclinks 通过 |
| `GA-02` | hello 字段与版本台账 | 已完成 | `protocol/hello.go`（`ParseHello`/`ParseSemver`/`KnownProfile`）、`app/ledger.go`（`DeviceFirmwareLedger`）、`server.go` 登录段；单测 `TestParseHello*` 4 条 + e2e `TestTunnelRecordsHelloFirmwareMatrix`、`TestTunnelAcceptsLegacyHelloWithIssues` |
| `GA-03` | manifest / ack | 已完成 | `protocol/manifest.go`、`app/capability.go`（`ScopePolicy`/`CapabilityNegotiator`）；e2e `TestTunnelManifestGrantsAndAcks`、`TestTunnelWithoutManifestHasZeroScope`、`TestTunnelRejectsUnsupportedManifestSchema`；单测 11 条 |
| `GA-04` | ping / pong | 已完成 | `protocol.EncodePong` + 分派分支；e2e `TestTunnelAnswersPing`（10 个周期）、`TestTunnelLoginAckIsCompactFirstLine` |
| `GA-05` | auth.keys 回执兼容 | 已完成 | `server.go` `handleStatus`/`handleKeysAck` + `keysActivated` CAS；e2e `TestTunnelActivatesOnStatusReceipt`、`TestTunnelActivationIsIdempotent`、`TestTunnelProvisionsKeysAndActivatesOnAck` |
| `GA-06` | revoke 方向纠正 | 已完成（隧道层） | `Server.RevokeKeys`/`ProvisionKeys`、`KeySetProvisioner.RevokeTrust`、入站帧改为 `unsupported_op`；e2e `TestTunnelIgnoresInboundRevokeKeys`、`TestTunnelPlatformRevokeAndRecover`、`TestTunnelRevokeOfflineDeviceReportsUnavailable`；HTTP 接线见 `GA-06b` |
| `GA-07` | 契约用例（控制面） | 已完成（12/18） | e2e 22 条全绿，覆盖表见下；`GA-09` 承接剩余 6 条 |
| `GA-08` | 文档基线同步 | 已完成 | `docs/design/robotgateway/backend-integration-requirements.md` §6 重写为 0.1.0 基线；`SN-ROBOT-001` 残留 0 处；17 个 scope 与 `domain/capability.go` 双向对账一致；doclinks 通过 |
| `GA-09` | 数据面业务帧与遥测 | 已完成 | e2e 8 条（订阅/退订/发布/服务调用/超时/丢弃分类/快照）+ internalapi 10 条 + client 8 条；设备失败码映射 40300/40400/42900/40900/50300；契约 7 path / 8 operation |
| `GA-10` | 台账持久化与灰度矩阵 | 已完成 | 迁移 `000046` + 台账仓储（内存/MySQL）+ 写穿 + 3 个只读接口 + 分布指标；仓储 10 条、管理面 7 条、e2e 1 条用例 |
| `GA-06b` | `admin-api` → `robot-tunnel` 吊销通道 | 已完成 | 隧道侧 `transport/internalapi`（18 条单测）+ `cmd/internal/robottunnelclient`（6 条）+ 管理面下发 4 条；契约 `api/openapi/internal-robotgateway.yaml`；`DELETE .../keys` 响应新增 `tunnel_dispatch`（sent/offline/unconfigured/failed）并写入审计 |
| `GA-11` | 隧道控制通道 ADR | 已完成（未决 1 已转 `GA-12`） | ADR-0021（内部 HTTP 通道）+ ADR-0022（遥测快照）+ ADR-0023（多副本会话亲和）；`GA-06b` / `GA-09` 前置解除 |
| `GA-12` | 会话注册表与亲和路由 | 已完成 | 迁移 `000047` + 三层仓储（条件续期/仅补缺）+ `track()` 锁内一致性 + `/route` 视图 + 客户端两跳与「未发送才回退」；网关 13 包测试全绿；`race` 因本机加载器 `0xc0000139` 未取得证据 |
| `GA-13` | 多副本部署与演练 | 代码与离线验证完成，真实集群未演练 | chart 拒绝脆弱组合 + CronJob 有界清理 + `scripts/ops/robot-tunnel-drill.sh`（offline/live）+ runbook；`helm lint`/四套 values 渲染/1-3 副本与反例/`bash -n` 全过；真实扩缩容与 p50/p95 **未采集** |

### 契约用例覆盖表（`GA-07` 回填）

| §13.1 用例 | 覆盖层 | 用例 | 状态 |
|---|---|---|---|
| 1 证书 SN 与 robot_id 不一致 | e2e | `TestTunnelRejectsMismatchedRobotID` | 已覆盖 |
| 2 登录帧非紧凑写法 | e2e | `TestTunnelLoginAckIsCompactFirstLine` | 已覆盖（输出侧断言） |
| 3 3 s 内不回登录 ack 零权限 | 应用层 | `TestTunnelWithoutManifestHasZeroScope`（零权限判据同源） | 已覆盖（平台恒回 ack，取零权限一侧） |
| 4 不回 capability_ack → `deny_scope` | 应用层 | `TestTunnelWithoutManifestHasZeroScope` + `TestHasScopeBeforeNegotiationIsFalse` | 已覆盖 |
| 5 ack revision 不一致 | 应用层 | `TestNegotiateEchoesLatestRevision`（断言回显最新摘要） | 已覆盖（设备侧拒绝行为归设备） |
| 6 ack 含未知 scope | 应用层 | `TestNegotiateDropsUnknownScopes` | 已覆盖 |
| 7 重发 `granted:[]` 等价吊销 | 应用层 | `TestNegotiateEmptyCandidatesRevokes`、`TestRevokeClearsGrantedScopes` | 已覆盖 |
| 8 超 1 MiB | e2e | `TestTunnelRejectsOversizedFrame` | 已覆盖（偏差 `DD-5`：直接断链） |
| 9 顶层数组 JSON | e2e | `TestTunnelTopLevelArrayIsMalformed` | 已覆盖 |
| 10 未知 op → `unsupported_op` | e2e | `TestTunnelUnknownOpKeepsSession` | 已覆盖 |
| 11 心跳往返 | e2e | `TestTunnelAnswersPing` | 已覆盖 |
| 12 重连后重走 hello→ack | e2e | `TestTunnelReconnectRedoesHandshake` | 已覆盖 |
| 13～15 运动/租约/模式 | 数据面 | `TestTunnelPublishFlowAndDeviceRejection`（`mode_locked` 透传） | 平台侧通路已覆盖；租约仲裁在设备侧 |
| 16 遥测推送与延迟 | 数据面 | `TestTunnelSubscribeAndTelemetry`、`TestTunnelTelemetryDropReasons` | 推送与分类已覆盖；延迟随 `heartbeat_ms` 变化属设备侧行为，未验证 |
| 17～18 `/control/mode` 与 `publish` 参数错误 | 数据面 | `TestTunnelPublishFlowAndDeviceRejection`、`protocol` 帧校验单测 | 链路已覆盖；`mode` 取值校验在设备侧 |

> 用例有效性说明：12 条已覆盖用例中，`TestTunnelWithoutManifestHasZeroScope`、`TestTunnelAnswersPing`、`TestTunnelActivatesOnStatusReceipt`、`TestTunnelIgnoresInboundRevokeKeys` 四条所针对的分支在改造前**不存在**（`server.go` 旧会话循环只有 `auth.keys.ack` 与 `auth.revoke_keys` 两个分支，见 §1.2 的行号证据），因此它们在旧实现上必然失败；未做「回滚代码重跑」的动态验证，此处以静态分支缺失为证。

## 七、风险登记

| ID | 风险 | 影响 | 处置 |
|---|---|---|---|
| `R1` | 现场固件仍是旧版，manifest 永不出现 | 授权恒为空，业务全拒 | 台账按 `firmware_known=false` 计数并告警；旧版走"无 manifest 时按 profile 白名单给最小集"的兜底需单独评审，不在本轮做 |
| `R2` | 授权裁剪默认策略等价全量候选 | 越权风险被延后到工单系统接入 | 策略对象显式化；`granted` 落会话状态并输出审计日志 |
| `R3` | 超限帧断链与契约 §7.7 不一致 | 设备侧若发超限帧会被反复断开 | 已登记偏差 `DD-5`；设备侧应保证单帧 < 1 MiB |
| `R4` | `admin-api` 无法触发隧道侧吊销（`GA-06b`） | 紧急吊销只能库侧生效，设备仍信任旧密钥 | 通道形态已定（ADR-0021），`GA-06b` 是纯接线工作；期间运维以断开设备连接 + `Server.ProvisionKeys` 重新下发止损（当前需进程内调用） |
| `R5` | 数据面延后导致"连得上但控不了"持续存在 | 业务价值未兑现 | 控制面与数据面均已完成；多副本亲和代码已落地（`GA-12`），扩容前只需完成 `GA-13` 的真实集群演练 |

---

## 八、变更记录

| 日期 | 版本 | 变更 | 依据 |
|---|---|---|---|
| 2026-12-01 | v1.0 | 新建；把 `RW-10`～`RW-17` 落成 `GA-01`～`GA-10` 按序任务，含 `RW-10` 裁决与 `DD-1`～`DD-6` | 契约差距扫描（§1.2）、[剩余工作规划](../remaining-work-plan.md) |
| 2026-12-01 | v1.1 | `GA-11` 关闭：ADR-0021 定内部通道、ADR-0022 定遥测落地；`GA-06b` / `GA-09` 前置解除并回写状态与风险 | [ADR-0021](../../adr/0021-robot-tunnel-internal-control-api.md)、[ADR-0022](../../adr/0022-robot-telemetry-snapshot.md) |
| 2026-12-01 | v1.2 | `GA-06b` 关闭：隧道内部 API + 管理面客户端落地，吊销从「只落库」变为「库侧 + 设备下发」，响应与审计记录下发结果 | 本文件 §4 GA-06、`api/openapi/internal-robotgateway.yaml` |
| 2026-12-01 | v1.3 | `GA-09` 关闭：四类业务帧 + 遥测快照落地；错误码复用既有标准码（ADR-0021 §5.1）；契约扩到 7 path / 8 operation | ADR-0021（含 5.1）、ADR-0022、`internal/robotgateway/transport/tunnel/business.go` |
| 2026-12-01 | v1.4 | `GA-10` 关闭：台账独立表 + 写穿 + 只读接口 + 本副本分布指标；明确「不回滚内存、不阻断登录」 | 迁移 `000046`、`api/openapi/paths/admin/robotgateway.yaml` |
| 2026-12-01 | v1.5 | `GA-11` 未决 1 关闭：ADR-0023 定多副本会话亲和（外置注册表 + Pod 直连），拆出 `GA-12`/`GA-13`；chart 补内部接口 env 注入 | [ADR-0023](../../adr/0023-robot-tunnel-session-affinity.md) |
| 2026-12-01 | v1.6 | `GA-12`/`GA-13` 展开为 `T1`～`T13`；补 5 条动手前裁决（`/route` 与 `/session` 分视图、`generation` 改随机 token、headless 显式注入、写常开读受开关、Pod 身份取 downward API） | [GA-12/GA-13 任务清单](./ga12-ga13-task-list.md) |
| 2026-12-01 | v1.7 | `GA-12` 关闭；`GA-13` 代码与离线验证关闭、真实集群演练挂账。实现级修正 4 处：续期须携带连接令牌（否则旧连接续活新记录）、客户端回退条件改为「未发送」可判定、admin 缺 headless 由降级改为 fail-closed、删除未使用的缓存字段；并修正「helm template 能渲染出 Pod 与 DNS」这一错误验收口径 | 本文件 §4 `GA-12`/`GA-13`、任务清单 |
