# ADR-0021：机器人隧道内部控制通道采用 `/internal/v1` HTTP + 服务身份允许清单

- 状态：Accepted（2026-12-01）
- 日期：2026-12-01
- 决策人：架构组 / 机器人网关组
- 关联：[契约对齐规划](../plans/robotgateway/contract-alignment-plan.md)（`GA-11` / `GA-06b` / `GA-09`）、[ROS 网关文档包](../plans/ros-gateway/README.md)、[后端接入要求](../design/robotgateway/backend-integration-requirements.md)、[ADR-0002](0002-use-modular-monolith-multi-cmd.md)（多 cmd 进程拆分）、[ADR-0016](0016-config-service-pull-model.md) / [ADR-0017](0017-config-center-install-state.md)（内部 API 先例）

## 背景

### 1. 进程边界已固定

`cmd/` 下六个进程（`admin-api`、`biz-api`、`c-api`、`config-api`、`worker`、`robot-tunnel`）按 [ADR-0002](0002-use-modular-monolith-multi-cmd.md) 拆分，设备隧道独占 `robot-tunnel`（`deploy/helm` 中为独立 workload，设备口 `:9443` 有独立 NetworkPolicy，只放行设备网段）。

### 2. 隧道进程目前没有「被调用」的能力

`cmd/robot-tunnel` 只有两类入站：

| 入口 | 协议 | 用途 | 现状 |
|---|---|---|---|
| `:9443` | 设备 mTLS + 行帧 | 设备 ↔ 平台 | 已实现（登录/授权/密钥/心跳） |
| 探针 HTTP | 明文 `/metrics`、`/healthz`、`/readyz` | 运维 | 只读 |

因此 `GA-06b`（管理面触发紧急吊销下发）与 `GA-09`（订阅/发布/调用服务/遥测读取）**没有入口**。这不是「少写几个 handler」的问题：隧道会话状态（连接、密钥就绪、授权、订阅）全部在隧道进程内存里，其它进程无法通过数据库或共享内存安全地改写它——旁路直改会造成「库说已吊销、设备仍在用旧密钥」的状态分裂。

### 3. 仓库已有内部 API 约定

`config-api` 的 `/internal/v1/*` 已确立一套形态，可直接复用而不是重新发明：

- 独立契约文档 `api/openapi/internal.yaml`（`servers` 指向集群内地址，描述明确「仅集群内可达，不承载管理面」）；
- 应用层身份 `X-Service-Identity`（或证书 SAN 末段），配合允许清单环境变量 `CONFIG_API_NAMESPACE_ALLOWLIST`；
- **非本地环境未配置允许清单即拒绝**（fail-closed），本地/测试/开发环境未配置则放行；
- 集群侧用 NetworkPolicy 收口可达来源，进程内不重复做 mTLS。

## 备选方案

### 方案 A：内部 HTTP API（复用 `/internal/v1` 约定，采纳）

在 `robot-tunnel` 现有 HTTP 服务上新增 `/internal/v1/robots/...` 路由，鉴权沿用服务身份 + 允许清单，网络策略限制调用方。

- 正面：零新增组件；复用既有鉴权模式、契约体系与门禁；同步调用与设备 `status` 语义天然对齐（一问一答、按 `id` 关联）；排障路径与 `config-api` 一致，运维不需要第二套心智。
- 负面：同步调用有超时上限；需要新增一份内部契约与一条允许清单配置；多副本下需会话亲和。

### 方案 B：gRPC

- 正面：强类型、流式、性能更好；订阅类能力可做成 server-stream。
- 负面：引入 protobuf 工具链与代码生成，与仓库现有「openapi 单一契约 + `make openapi` 三端校验」的体系并行成两套；现有 6 个进程没有一个用 gRPC，为一处调用引入新栈不划算；流式需求当前不存在（遥测按快照读取，见 [ADR-0022](0022-robot-telemetry-snapshot.md)）。

### 方案 C：消息队列（NATS / Kafka）

- 正面：解耦、天然多订阅者、可缓冲设备离线期间的下发意图。
- 负面：引入新中间件与运维面（部署、监控、ACL、容量），当前部署清单里没有；请求-响应语义要自己用 correlation id 重造一遍；`GA-09` 一期的调用量是「控制台点一下、业务发一帧」，用 MQ 属过度设计。**下发意图不应缓冲**——设备离线时应该立刻失败，而不是排队等它上线后执行一条过期的运动指令。

### 方案 D：撤销进程拆分，隧道并入 `biz-api`

- 正面：进程内直接调用，无通道成本。
- 负面：隧道需要设备 CA、服务端证书与 `:9443` 暴露面，并入 `biz-api` 会把设备入口与业务入口合并，扩大公网/半公网暴露面；`biz-api` 的水平扩容会连带复制设备监听与 CA 配置；违反「设备入口独立收口」的既有结论。

## 决策

采纳**方案 A**，并确定以下 9 条。

### 1. 路径与端口：`/internal/v1/robots/...`，与设备口彻底分离

- 内部 API 挂在 `robot-tunnel` 现有 HTTP 服务（探针端口），不新增监听端口。
- `:9443` **只跑设备隧道行帧**，永不承载 HTTP 调用。两条边界分离的理由：设备口面向设备网段、要过 mTLS 客户端证书校验；内部口面向集群内平台服务、走服务身份。混在一条监听上会让「设备证书」与「服务身份」两种身份模型互相污染。

### 2. 鉴权：服务身份 + 允许清单，非本地环境 fail-closed

- 身份来源：`X-Service-Identity` 请求头；若经 mesh/ingress 终止并注入证书 SAN，则取 SAN 末段（与 `config-api` 的 `namespace_auth.go` 同语义）。
- 允许清单：环境变量 `ROBOT_TUNNEL_INTERNAL_ALLOWLIST`，格式 `admin-api:*;biz-api:*`（`*` 表示任意路径段，后续可按端点细分）。
- 环境规则：`local` / `dev` / `test` 未配置则放行（本机冒烟）；`staging` / `prod` 未配置一律拒绝。理由：漏配的后果必须是「调不通」，不能是「谁都能调」。
- 进程内不做 TLS：与 `config-api` 一致，mTLS 由集群侧（ingress / mesh）承担，进程只认身份头。**这条是部署前提，必须写进部署清单**：没有 mesh 的裸集群需要自行在 ingress 上终止并注入身份头，否则等于明文信任任意来源。

### 3. 端点（一期，仅覆盖 `GA-06b` 与 `GA-09` 所需）

| 方法 | 路径 | 用途 | 对应任务 |
|---|---|---|---|
| `POST` | `/internal/v1/robots/{robot_id}/keys:revoke` | 下发 `auth.revoke_keys` 并置会话密钥未就绪 | `GA-06b` |
| `POST` | `/internal/v1/robots/{robot_id}/keys:provision` | 重新下发 `auth.keys`（恢复路径） | `GA-06b` |
| `POST` | `/internal/v1/robots/{robot_id}/subscriptions` | 订阅只读话题（`topic`、`throttle_ms`） | `GA-09` |
| `DELETE` | `/internal/v1/robots/{robot_id}/subscriptions?topic=` | 退订（话题名含 `/`，走查询参数） | `GA-09` |
| `POST` | `/internal/v1/robots/{robot_id}/publish` | 发布到写话题（`topic`、`msg`） | `GA-09` |
| `POST` | `/internal/v1/robots/{robot_id}/services:call` | 调用服务（`service`、`args` 走请求体） | `GA-09` |
| `GET` | `/internal/v1/robots/{robot_id}/session` | 会话/密钥/授权/版本台账快照 | 运维与前置快速失败 |
| `GET` | `/internal/v1/robots/{robot_id}/telemetry` | 遥测最新值快照（见 [ADR-0022](0022-robot-telemetry-snapshot.md)） | `GA-09` |

用 `:verb` 后缀（`keys:revoke`、`services:call`）而不是 `POST /keys/revoke`：动作类端点避免与资源层级混淆，且便于后续按前缀做允许清单细分。

**落地修正（2026-12-01 实现时确定）**：ROS 话题名与服务名都以 `/` 开头，

- `DELETE /subscriptions/{topic}` 会被路径解析拆成多段，改为 `?topic=` 查询参数；
- `POST /services/{name}:call` 同理，改为 `services:call` + 请求体 `service` 字段。

两处偏差不改变语义，只改变参数承载位置，已在 `api/openapi/internal-robotgateway.yaml` 中固化。

### 4. 幂等与超时

- 写操作接受 `Idempotency-Key`：同键在 5 分钟窗口内返回首次结果，**不重复下发帧**。键的存储只在进程内存（随副本重启失效），理由：重复下发的代价是设备侧多一次 `deny_scope`/重复动作，而幂等窗口短于任何人工重试节奏，落库收益不抵成本。
- 等待设备 `status` 的上限 **5 s**（契约 §10 的重试窗口内），超时返回 `50400` 并附 `request_id`。
- **超时不等于未执行**：帧可能已写入设备。因此超时后调用方不得自动重发运动类指令，只能按 `request_id` 查询会话状态或人工确认。这条要写进调用方实现约定。

### 5. 错误映射（内部 API → `apperr`）

| 场景 | HTTP / 业务码 | 调用方处置 |
|---|---|---|
| 设备无在线会话或密钥未就绪 | `409` / `40900` | 查 `GET /session`，不要重试 |
| 授权不含所需能力位（平台侧判定或设备 `deny_scope`） | `403` / `40300` | 停手，走授权申请 |
| 资源不在设备清单或平台映射（`not_found`） | `404` / `40400` | 查 `capability_manifest` 落库结果，不猜名字 |
| 模式/租约冲突（`mode_locked` / `lease_invalid`） | `409` / `40900` | 按契约 §10 重取租约，不循环重试 |
| 配额超限（`quota`） | `429` / `42900` | 收敛订阅数 |
| 设备应答超时（实现取 `503`） | `503` / `50300` | 见决策 4，不自动重发；文案含 `result unknown` |
| 隧道内部错误 | `500` / `50000` | 告警 |

### 5.1 错误码落地口径（2026-12-01 实现时确定）

本节最初写入的 `40901`～`40904` / `50400` 在实际落地时改为复用既有标准码，理由：

1. 新增 4 个数字码要同时改 `internal/shared/apperr`（目录 + 语义映射）与 `pkg/httpx.HTTPStatusFromBizCode`（HTTP 状态），而后者的 `default` 分支会把未登记码映射成 `400`——漏改一处就把「权限不足」报成「请求参数错误」，是跨全部通道的风险。
2. 既有码已经能表达同样的语义分流：`40300` 权限不足、`40400` 资源不存在、`40900` 状态冲突、`42900` 配额、`50300` 依赖不可用。调用方需要的区分（停手 / 改名字 / 重取租约 / 收敛订阅 / 结果未知）一个不少。
3. 设备失败码本身仍随响应文案返回（`publish rejected by device: mode_locked`），排障不缺信息。

**取舍**：`40900` 同时覆盖「会话不可用」与「模式/租约冲突」，调用方若需要区分，先查 `GET /session`——两者的处置本来就不同（前者换设备，后者重取租约），一次会话查询即可分流。

### 6. 网络策略

`deploy/helm` 的 `robot-tunnel` 现有策略只覆盖 `:9443`（设备 CIDR）。本 ADR 要求**新增**一条针对 HTTP 端口的入站规则，来源限定为 `admin-api` / `biz-api` 的 Pod 标签，与设备口规则并存但互不继承。缺这条策略时，HTTP 端口会落进「默认拒绝」的兜底策略里——表现为调不通，而不是裸奔，方向正确。

### 7. 契约与门禁

- 新增 `api/openapi/internal-robotgateway.yaml`，与 `internal.yaml` 平级（不并入：两个进程、两套版本号、两种失败域，合并会让任一方的破坏性变更牵连另一方）。
- 纳入 `make openapi` 校验；新增 `scripts/ci/check-robotgateway-internal.sh`：端点存在 / 允许清单有单测 / 错误码映射有单测 / NetworkPolicy 已登记，四条硬检查。

### 8. 会话状态仍只属于隧道进程

管理面**不得**通过数据库改写会话状态（`KeysReady`、`GrantedScopes`、订阅表）。所有变更必须经本通道进入隧道进程。这是本 ADR 的核心约束：一旦允许旁路直改，`robot-tunnel` 的内存状态与库就会分叉，而设备只认内存状态。

### 9. 明确不做

- 不做 gRPC / MQ（方案 B / C 的负面成立）。
- 不把设备口复用为内部调用口（决策 1）。
- 不在本 ADR 决定多副本路由（见后续未决 1），一期按 `replicas=1` 交付。
- 不把「遥测历史查询」放进内部 API（见 [ADR-0022](0022-robot-telemetry-snapshot.md)）。

## 后果

### 正面

- `GA-06b` 与 `GA-09` 有了明确落点，不再是「等一条不存在的通道」。
- 零新增组件：复用现有 HTTP 服务、身份头、允许清单模式、openapi 门禁与 NetworkPolicy 体系。
- 同步语义与设备 `status` 天然对齐：一次调用对应一次可观测的应答或超时，不需要另造 correlation 机制。
- 错误码映射明确，调用方能区分「重试有用」与「重试有害」。

### 负面

- 设备离线时调用方最多等 5 s。缓解手段是调用前先 `GET /session` 快速失败，但这多一次往返；是否默认前置由调用方按场景决定。
- 需要新增一份内部契约、一个允许清单环境变量、一条 NetworkPolicy。漏配表现是 403 或调不通，不是静默降级。
- 会话状态在进程内存，跨副本调用必然失败（`40900`）。当前 `replicas=1` 不暴露；一旦扩容，必须先解决亲和路由（后续未决 1），否则表现为「随机调不通」。
- 幂等键只在内存，副本重启后同一键会重复下发。对运动类指令这仍是「可能重复执行」的风险，因此运动类调用方应自带 generation 校验（契约已要求），不能只依赖幂等键。

### 守卫

- `make openapi`：内部契约与实现同步。
- `scripts/ci/check-robotgateway-internal.sh`：端点 / 允许清单单测 / 错误码映射单测 / NetworkPolicy 登记。
- `check-layering`：`transport` 不得 import `platform`；内部 handler 只依赖 `app`。
- 单测：允许清单在 `staging` 未配置时返回 403；`local` 未配置放行；身份头缺失返回 403；幂等键重复不重复下发（用 mock 设备断言帧计数）。

## 后续未决（不阻断 `GA-06b` / `GA-09` 一期）

1. **多副本会话亲和**：设备连到哪个副本由负载均衡决定，平台调用需按 `robot_id` 落到同一副本。候选方案：一致性哈希 LB、会话注册表外置（Redis/etcd）、调用方遍历副本重试。三者代价差异大，且与会话注册表是否需要持久化强相关，另立 ADR。触发条件：`robot-tunnel` 需要水平扩容（`replicas > 1`）。
2. **内部契约是否收敛**：若后续第三个进程也需要内部 API，评估把 `internal.yaml` 与 `internal-robotgateway.yaml` 合并为一个多 `servers` 文档；当前拆开更清晰。
3. **调用方客户端形态**：`admin-api` 与 `biz-api` 各自手写 HTTP client，还是抽 `pkg/robottunnelclient`。按 `GA-06b` / `GA-09` 实际复用度决定，避免为两个调用点先造一层抽象。
4. **身份头的可信来源**：本 ADR 依赖集群侧注入身份头。若目标环境没有 mesh/ingress 注入能力，需要改为应用层签名（HMAC + 时间戳）或引入内部 mTLS，届时另立 ADR。
5. **`40900` 是否拆成独立码**：若出现「调用方必须自动区分会话不可用与模式冲突」的真实场景（例如控制台要自动重取租约），再评估新增数字码并同步 `pkg/httpx` 与语义映射；当前按 §5.1 用会话查询分流。
