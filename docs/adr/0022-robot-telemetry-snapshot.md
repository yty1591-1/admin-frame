# ADR-0022：机器人遥测落地采用「进程内最新值快照 + TelemetrySink 扩展点」

- 状态：Accepted（2026-12-01）
- 日期：2026-12-01
- 决策人：架构组 / 机器人网关组
- 关联：[ADR-0021](0021-robot-tunnel-internal-control-api.md)（读取通道）、[契约对齐规划](../plans/robotgateway/contract-alignment-plan.md)（`GA-09` / `GA-10`）、[隧道协议 §8](../plans/ros-gateway/docs/integration/tunnel-protocol.md)（遥测下行）、[能力清单 §10](../plans/ros-gateway/docs/integration/capability-manifest.md)（「假可用」教训）

## 背景

### 1. 设备侧的投递节奏决定了延迟下限

契约 §8.2 明确：设备 50 ms 采样、每会话 16 槽出站队列，真正写往 TLS 的时机只有「心跳 `ping` 写出时」与「处理完任意一行入站帧之后」。因此**遥测延迟上限 ≈ 一个 `heartbeat_ms`（默认 15 s）**，平台回 `pong` 会把延迟压到一次往返。这个特性意味着：平台侧把遥测做成「实时流」在物理上做不到，最多做到「一次往返内」。

### 2. 平台侧没有任何遥测消费者

`internal/robotgateway` 目前只有控制面：登录、授权、密钥、心跳。入站 `publish`（遥测）会被当作未知 op 丢弃（`server.go` 的分派表里没有该分支）。控制台要展示「当前电量 / 站立状态 / 充电状态」时无数据可取。

### 3. 没有现成的集中存储可复用

- Redis 在本仓库只出现在配置中心的连通性探测（`internal/configcenter/app/infra_probe.go`）与安装向导的密钥项，**没有通用缓存客户端**，引入即等于新增一个中间件依赖与运维面。
- PostgreSQL 是事务库，用表承载 20+ 话题 × 多设备的秒级样本，写入放大与保留策略都需要容量模型（`ENT-22`）与报表立项（`ENT-24`），当前两者均未触发。
- 部署清单里没有任何消息队列，`replicas` 全为 1。

### 4. 当前需求形态

| 需求 | 是否需要历史 |
|---|---|
| 控制台展示「这台机器人现在电量多少、是否站立、是否被手柄接管」 | 否，只要最新值 |
| 排障时看「最后一次上报是什么、多久之前」 | 否，只要最新值 + 龄期 |
| 电量/温度的 1 小时趋势曲线、跨设备聚合报表 | 是 |
| 事件回溯与告警规则 | 是 |

前两条是当前唯一有明确使用方的需求；后两条没有立项，也没有使用方。

## 备选方案

### 方案 A：进程内最新值快照 + `TelemetrySink` 扩展点（采纳）

隧道分派层收到遥测后调用 `TelemetrySink.Publish`；默认实现 `TelemetryCache` 在进程内按 `(robot_id, topic)` 保留最新一条与接收时刻，容量上限内做最久未更新淘汰。读取走 [ADR-0021](0021-robot-tunnel-internal-control-api.md) 的内部 API。

- 正面：零新组件；无新中间件运维面；与「最新值」需求精确匹配；Sink 接口为后续集中存储留好接缝，将来换实现不改分派层；内存占用可控且可测。
- 负面：无历史，进程重启即丢；多副本下读取可能落到没有该会话的副本。

### 方案 B：Redis 保存最新值

- 正面：跨副本可读；重启不丢；TTL 天然表达「过期即视为未知」。
- 负面：仓库没有通用 Redis 客户端，需要新增依赖与连接池、故障降级路径；Redis 不可用时的行为要重新定义（拒绝上报？丢遥测？）；在 `replicas=1` 的现状下，它解决的问题还不存在。**当前代价大于收益**，但它是「需要历史/跨副本」时的首选（见后续未决 1）。

### 方案 C：PostgreSQL 时序表

- 正面：与现有持久化栈一致；可直接 SQL 聚合。
- 负面：写放大严重（每设备每话题每秒一条，几十台设备就到万级 TPS 的插入），需要分区、保留策略、写入批处理与独立的连接池预算；把事务库当时序库用会污染主库的延迟指标。只在「需要历史且量级小」时成立，且必须配容量模型。

### 方案 D：消息队列 + 消费者落湖

- 正面：天然解耦、可多消费者、可回放。
- 负面：引入新中间件（部署、ACL、监控、容量）；消费者与存储仍要另做；当前没有分析侧使用方，做了也没有人读。属于 `ENT-24` 立项后的形态，不是现在。

## 决策

采纳**方案 A**，并确定以下 6 条。

### 1. 分派层只依赖接口，默认实现是进程内快照

```go
// TelemetrySink 接收设备遥测；隧道分派层只依赖该接口。
type TelemetrySink interface {
    // Publish 记录一条遥测；实现必须自行决定丢弃策略并计数。
    Publish(robotID, topic string, payload json.RawMessage, receivedAt time.Time)
}
```

默认实现 `TelemetryCache`：

- 键为 `(robot_id, topic)`，值为最新 `payload` 与 `receivedAt`；
- 每设备话题上限 `robotgateway.telemetry.cache_topics_per_robot`（默认 **64**，覆盖 `rk3588` profile 的 22 个只读话题并留余量）；
- 超限时淘汰**最久未更新**的条目（不是最久未访问：控制台偶尔点开看一眼不应影响淘汰顺序）；
- 不保留历史、不做聚合、不做单位换算（`{"data": ...}` 包装与 `age_ms` 语义以契约为准）。

### 2. `age_ms` 是「投递龄期」，与设备侧 `age_ms` 不同源

设备侧 `age_ms`（`/zsibot/speed_level` 等）表示**样本龄期**（数据本身多旧）；平台侧返回的 `age_ms` 表示**投递龄期**（平台多久之前收到这条）。两者语义不同，响应字段名必须区分：平台侧用 `received_age_ms`，避免调用方把投递延迟误读成采样延迟。这是契约文档里最容易混淆的一处，必须写进内部 API 的字段说明。

### 3. 读取只走内部 API，且只保证本副本

`GET /internal/v1/robots/{robot_id}/telemetry?topics=` 返回本副本快照。若本副本没有该设备的会话，返回 `40900` 并在 `details` 中标记 `replica_miss=true`，**不返回空数组**——空数组会被调用方误读成「设备没有这些话题」，而真实原因是「问错了副本」。

### 4. 不做历史、回放、聚合、告警

这些能力在 `ENT-24`（CDC/数仓/报表）或告警立项时，以 `TelemetrySink` 的**第二个实现**接入（多播到 Redis / MQ），隧道分派层不改。明确拒绝在本 ADR 内扩展，理由：没有使用方、没有容量模型、没有保留策略，先做等于先欠三笔技术债。

### 5. 任何丢弃都必须计数，禁止静默丢

指标：

| 指标 | 含义 |
|---|---|
| `robotgateway_tunnel_telemetry_total{topic}` | 收到的遥测条数 |
| `robotgateway_tunnel_telemetry_dropped_total{reason}` | 丢弃条数，`reason` ∈ `unsubscribed` / `no_session` / `cache_evicted` / `malformed` |

强制理由来自一次真实事故：设备侧 `capability_manifest` 曾把 8 个「从未建立订阅」的话题报为可用，客户端订阅成功但永远没有数据（见[能力清单 §10](../plans/ros-gateway/docs/integration/capability-manifest.md)）。平台侧如果对「订阅了但没数据」不做区分，会重演同一类问题——所以 `unsubscribed` 与 `no_session` 必须是两个不同的 `reason`，且都能被告警取到。

### 6. 订阅关系由隧道进程维护，与授权解耦

- 订阅成功的前提：会话在线、密钥就绪、`state.subscribe` 能力位存在、话题在该设备清单的 `dir=read` 集合内（清单来自 `capability_manifest`，已在 `GA-03` 落库到会话）。
- 撤权（`capability_ack` 下发 `granted:[]`）**不会**自动停推——契约 §8.4 明确设备不在推送路径复核 scope。因此平台侧的撤权流程必须包含「撤授权 + 逐个 `unsubscribe`」，或直接断开重连。这条要写进 `GA-09` 的验收用例，不能只改授权就认为停推了。

## 后果

### 正面

- 控制台「看当前状态」与排障「看最近值 + 多久之前」立刻可用，不需要任何新中间件。
- `TelemetrySink` 是唯一扩展点：将来接 Redis / MQ / 时序库只换实现，隧道分派层与内部 API 契约不动。
- 丢弃可观测，能区分「没订阅」「没会话」「被淘汰」「帧畸形」，避免「假可用」重演。
- 容量可算：64 话题 × 单条 payload × 设备数，是可控的内存预算，不需要容量模型前置。

### 负面

- **无历史**：进程重启后最新值全部丢失；趋势、回溯、报表都做不到。这是明确边界，不是遗漏。
- **多副本读可能落空**：`replicas=1` 时不暴露；扩容后必须先解决会话亲和（[ADR-0021](0021-robot-tunnel-internal-control-api.md) 后续未决 1），否则表现为「有时能读到、有时 40900」。
- **内存上限即数据丢失点**：超限淘汰会丢最新值，只能靠 `cache_evicted` 指标暴露；设备话题数接近 64 时需要调大配置或改存储。
- **`age_ms` 双口径**容易误读，必须靠字段命名（`received_age_ms`）与前端文案兜住。

### 守卫

- 单测：容量淘汰顺序（最久未更新优先）、`replica_miss` 返回码、`unsubscribed` 与 `no_session` 分别计数、撤权后未 unsubscribe 仍会继续收到推送（复现契约 §8.4 的行为，作为「撤权流程必须带 unsubscribe」的回归）。
- `scripts/ci/check-robotgateway-internal.sh` 覆盖内部 API 端点；指标名纳入 `observability` 单测。
- `GA-09` 验收要求 mock 设备完成「订阅 → 收遥测 → 快照可读」闭环，避免只写不验。

## 后续未决

1. **需要历史趋势时选哪个**：优先评估方案 B（Redis，TTL + 最新值）而不是方案 C（PG 时序）。触发条件：控制台出现「最近 N 分钟曲线」需求，且 `ENT-22` 给出容量测算。届时以 `TelemetrySink` 第二个实现接入，不修改本 ADR 的接口。
2. **遥测入湖 / 报表**：走 `ENT-24` 的批处理路径（方案 D），不在本 ADR 决定。
3. **订阅关系的持久化**：当前订阅随会话消失（设备重连后平台需重新订阅，契约 §5.5）。若出现「平台重启后要自动恢复订阅」的需求，需要把订阅意图持久化并在登录后重放，届时另立 ADR。
4. **运动类遥测的采样率**：`/cmd_vel/manual_mode`、`/navigation/charge/status` 这类安全相关话题是否需要高于默认 `throttle_ms` 的频率，取决于真机联调实测，不在本 ADR 拍板。
