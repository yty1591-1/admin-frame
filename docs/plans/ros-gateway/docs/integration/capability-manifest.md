# 能力清单与平台授权

> **状态**：维护中。适用于平台后端和网关开发人员。第 3 节定义协议契约，第 9 节记录 P2 实施结果。
>
> 隧道登录后，设备上报可授权能力，平台返回授予的 Scope。网关仍按本地策略约束请求。相关说明见[机载网关架构](../architecture/ros2-rust-gateway-architecture.md)和[网关能力与调用流程](../guides/capabilities-and-flows.md)。

## 1. 背景：为什么要做这个

2026-11-29 用 Docker 实跑 `tests/platform_tunnel_mock.py --scenario smoke`，结论：

```
[platform-mock] → {"op":"subscribe","id":"platform-sub-1","topic":"/battery_state"}
[platform-mock] ← {"code":"deny_scope","msg":"scope required","op":"status"}
smoke FAIL
```

根因：隧道会话 `scopes` 恒为 `Scope::NONE`（`crates/gw-net/src/tunnel.rs:85-94`、`336`），
全仓库没有任何路径在登录后授予能力；而 `dispatch_frame` 用
`ctx.scopes ∩ role.max_scope()` 判定（`crates/gw-net/src/server.rs:673`），交集必空。

后果：`/control/mode`（仅隧道）运行时不可用，36 个 tunnel-only 服务不可达，
隧道实际只剩 hello / login / 心跳 / JWKS 下发。

## 2. 设计原则

| # | 原则 | 含义 |
| --- | --- | --- |
| D1 | 上报面 = 白名单 ∩ 在场 | 不是 ROS 图全量。相机、TF、`/diagnostics`、调试话题不可控，不进清单 |
| D2 | 上报 ≠ 授权 | ack 到达前保持零 scope；"声明即授权"是漏洞不是特性 |
| D3 | granted ⊆ 设备策略 | 设备对 ack 再裁剪一次，平台越权部分静默丢弃并审计 |
| D4 | 描述与强制分离 | manifest 只描述；`gw-policy` 仍是唯一强制点 |
| D5 | 可识别版本 | `revision` 标识清单内容，平台可据此去重、灰度、缓存 |
| D6 | 不放开执行闸门 | 模式、租约、代次、500 ms deadline 一律不变 |

一句话：**平台是唯一的外部授权来源，设备是唯一的执行仲裁点。**

## 3. 协议契约

### 3.1 时序

```
网关 → 平台   tunnel_hello {robot_id, firmware_version, ros_profile}
平台 → 网关   tunnel_login_ack {ok:true}
网关 → 平台   capability_manifest {revision, topics[], services[], extensions[]}
平台 → 网关   capability_ack {revision, granted[]}
网关          校验 revision + 裁剪 granted → ctx.scopes
网关 ←→ 平台  业务帧（subscribe / publish / call_service）
```

`capability_ack` 未到达前，隧道会话的 `scopes` 保持 `Scope::NONE`。
`capability_ack` 在 LAN 入口一律 `unsupported_op`（`classify_op` 不把两个新 op 列入 Allowed）。

### 3.2 上行 `capability_manifest`

```json
{"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588",
 "topics":[
   {"name":"/battery_state","type":"sensor_msgs/msg/BatteryState","dir":"read","scope":"state.subscribe","present":true}
 ],
 "services":[
   {"name":"/stand_up","type":"std_srvs/srv/Trigger","scope":"body.stand","entry":"tunnel","present":null}
 ],
 "extensions":[{"id":"motion","available":true},{"id":"nav","available":true}]}
```

| 字段 | 说明 |
| --- | --- |
| `schema` | 契约版本，当前 `1`；不兼容变更才递增 |
| `revision` | FNV-1a 摘要（对排序后的条目序列），`fnv1a:<16 hex>` |
| `topics[].dir` | `read`（只读订阅）/ `write`（客户端可发布） |
| `topics[].scope` | 所需能力位名，与 `Scope::from_name` 一致；未知值不上报 |
| `services[].entry` | `lan`（两端可用）/ `tunnel`（仅隧道） |
| `present` | `true` 在场 / `false` 明确缺失 / `null` 未探测 |

`present = null` 是**诚实缺省**：`RclRos` 的真图枚举需 ROS 环境下验证，本轮不假装知道。

### 3.3 下行 `capability_ack`

```json
{"op":"capability_ack","revision":"fnv1a:84ae266a5b320200","granted":["control.mode","body.stand"]}
```

处理规则：

1. `revision` 与本地不一致 → 拒绝装载并回 `status{code:"internal",msg:"revision mismatch"}`，平台需重新读取清单。
2. `granted` 中未知 scope 名 → 忽略该条并打一条告警日志（审计通道在 `gw-bin`，隧道层暂不写审计流）。
3. 装载值 = `granted_scopes ∩ Role::Server.max_scope()`；真正的白名单/模式判定仍在
   `Policy::check_*`，无需在此重复。
4. ack 可重复到达（重连后平台重发），每次覆盖；空 `granted` 等价于吊销。

## 4. 代码落点

| 层 | 位置 | 职责 |
| --- | --- | --- |
| 类型 | `gw-domain/src/capability.rs` | `CapabilityManifest` / `TopicCapability` / `ServiceCapability` / `revision()`，无外部依赖 |
| 序列化 | `gw-proto/src/frame.rs` | `capability_manifest()`、`parse_capability_ack()`、op 常量 |
| 采集 | `gw-ros/src/types.rs` | `RosBridge::present_interfaces()` / `profile()`，默认空实现（= 未探测） |
| 组装 | `gw-bin/src/capability.rs` | `build(policy, ros)`：白名单 ∩ **已实现转发** ∩ 类型/在场，推导 scope 与入口 |
| 接入 | `gw-bin/src/handler.rs` | `SessionHandler::capabilities()`：持锁查表，无 I/O |
| 传输 | `gw-net/src/tunnel.rs` | 登录后发清单；处理 ack；装载 scopes |
| 联调 | `tests/platform_tunnel_mock.py` | 读清单 → 发 ack → 断言业务帧通过 |

依赖方向不变：`gw-net` 不依赖 `gw-ros`，清单经 `SessionHandler` trait 传递。

## 5. 任务清单

| ID | 任务 | 出口判据 | 状态 |
| --- | --- | --- | --- |
| T1 | `gw-domain` 能力类型 + revision 摘要 | 单测：排序稳定、增删条目摘要变化 | ✅ 完成 |
| T2 | `gw-proto` 帧生成与 ack 解析 | 单测：manifest 可序列化、ack 解析容忍未知字段 | ✅ 完成 |
| T3 | `gw-ros` 接口事实（类型/在场） | `MockRos` 按 profile 声明全部在场；`RclRos`/`CliRos` 返回空 → `present=null` | ✅ 完成 |
| T4 | `gw-bin` 组装（policy ∩ ros） | 单测：非白名单条目被剔除；scope 名正确 | ✅ 完成 |
| T5 | `gw-net` 上行清单 + ack 装载 | 单测：未 ack 零能力、越权 granted 被裁剪、revision 不符拒绝 | ✅ 完成 |
| T6 | 联调脚本升级 | `--scenario smoke` 读清单并发 ack | ✅ 完成 |
| T7 | 验收 | Docker 内 `smoke` PASS；`cargo clippy -- -D warnings` 全绿 | ✅ 完成 |

## 6. 出口判据

全满足才算完成：

1. `platform_tunnel_mock.py --scenario smoke` 由 **FAIL(deny_scope)** 变为 **PASS**。
2. 未收到 ack 时隧道业务帧仍为 `deny_scope`（有单测锁定，防止回退成"上报即授权"）。
3. ack 中携带白名单外的能力（如 `auth.revoke` 由 LAN 会话尝试）不产生实际放行。
4. `cargo check --workspace --all-targets` 通过，且不引入新的 clippy warning。

## 7. 本轮不做

- **图变更推送**：ROS 图动态变化需要 diff 上报，本轮只做会话建立时的一次清点。
- **真机图枚举**：`RclRos` 的 `present` 先给 `null`；`get_topic_names_and_types()` 在 rclrs 0.8 的可用性需在 ROS 环境验证。
- **分页**：清单当前规模（rk3588 profile 约 21 话题 + 43 服务）远小于 1 MiB 帧上限，不分页。
- **放开模式/租约**：`LOCAL_ONLY` 上电默认、租约 TTL、500 ms deadline 一律不变（D6）。
- **平台侧实现**：仅提供契约与 mock，真实平台排在下一轮。

## 8. 风险

| 风险 | 影响 | 处置 |
| --- | --- | --- |
| 平台不认识两个新 op | 可能直接断开或忽略 | 忽略时隧道维持现状（零权限），不产生新失败模式；断开则退避重连 |
| ack 重放/伪造 | 伪造 ack 可提权 | ack 只在 mTLS 通道内接受，与 hello 共用证书身份；LAN 入口直接拒绝 |
| 清单过大 | 超 1 MiB 帧上限 | 当前规模 < 8 KB；超限时本轮直接截断并置 `truncated:true`（待实现分页） |
| `present` 语义被误用 | 平台以为 `null` = 不可用 | 文档明确：`null` 表示未探测，不可作为禁用依据 |

## 9. 实施记录（2026-11-29）

落地过程中发现并修正了三处与初稿不一致的地方，均已体现在代码与本文档正文中：

| # | 初稿写法 | 实际实现 | 原因 |
| --- | --- | --- | --- |
| 1 | 只读话题用 `topic_scope()` 取能力位 | 固定 `Scope::STATE_SUB` | `topic_scope()` 只描述**可写**话题，用它会把 `/battery_state` 等只读话题整体滤掉（smoke 首轮即暴露） |
| 2 | 服务入口用 `tunnel_only_service()` 判断 | `Policy::entry_allows(Lan, scope)` | `tunnel_only_service` 不含 `/control/mode`（它靠 scope 位拦截），清单会误标 `lan`；改为直接问策略，避免第三份名单 |
| 3 | 白名单全部服务都上报 | 剔除无 scope 映射的服务 | `/cmd_vel/set_manual_mode` 只能由 `RclRos::on_lease_changed` 内部调用，对外恒 `deny_scope`，上报会误导平台 |

另外两处小偏差：

- `revision` 用 64 位 FNV-1a，输出 `fnv1a:<16 hex>`（初稿示例写了 8 位）。
- 未知 `granted` 项记录到隧道日志而非审计流：审计缓冲在 `gw-bin`，`gw-net` 无审计通道；不引入跨层依赖的前提下先打日志。

### 验收证据

```
$ docker run ... cargo clippy --locked --workspace --all-targets -- -D warnings
（无输出，全绿）

$ cargo test --locked --workspace
21 个 test binary 全部 ok（0 failed）

$ bash .spike-out/tunnel-smoke.sh
[platform-mock] ← {"op":"capability_manifest","revision":"fnv1a:863fd1123e7b5d3d","schema":1,...}
[platform-mock] → {"op":"capability_ack","revision":"fnv1a:863fd1123e7b5d3d","granted":[...7 项...]}
[platform-mock] smoke：subscribe /battery_state ok
[platform-mock] smoke PASS：subscribe + /control/mode → SHARED
== 平台 mock 退出码: 0 ==
```

对照改造前（同一脚本、同一镜像）：`smoke FAIL：subscribe 未通过 {code: deny_scope}`。

## 10. 追加：清单只上报「已实现转发」的话题

落地第 9 节后复核发现：白名单里有 8 个只读话题（`/zsibot/odom`、`/zsibot/imu`、
`/joint_states`、`/global_path`、`/cur_goal`、`/ultrasonic/a22`、`/state`、`/events`）
**从未建立 ROS 订阅**，`encode_telemetry` 只返回一帧 `{"available":true}` 然后静默。
这属于"假可用"：客户端订阅成功却永远没有数据，比明确拒绝更容易误导排障。

处理：

1. 上述 8 个话题移出 `PolicyConfig::rk3588()` 与 `interfaces::RK3588_READ_TOPICS`，
   订阅返回 `not_found`；`encode_telemetry` 的占位分支整体删除。
2. `spike` profile 的 `/joint_states`、`/diagnostics` 属同类问题，一并移出。
3. 新增 `interfaces::implemented_topics(profile)`，`capability::build()` 与之求交：
   即便将来白名单再次超前于实现，清单也不会把未实现的话题报给平台。
4. 新增不变量测试 `every_whitelisted_read_topic_is_actually_forwarded`：
   白名单里出现未实现转发的话题时测试直接失败，不靠人记得。

同时补上 3 个安全相关话题的真实订阅与推送：

| 话题 | 类型 | 为什么重要 |
| --- | --- | --- |
| `/cmd_vel/manual_mode` | `std_msgs/msg/Bool` | 判断本体是否被手柄接管 |
| `/navigation/charge/status` | `std_msgs/msg/String` | 回充流程中不应下发运动 |
| `/alarm_docking/state` | `std_msgs/msg/Bool` | 告警/停靠物理开关是否按下 |

**待实现（P3）**：上述 8 个话题的建议优先级为
`/ultrasonic/a22`（避障） ≈ `/zsibot/odom`（位姿） > `/zsibot/imu` > `/joint_states`
> `/cur_goal`、`/global_path`（大数组，需限频或只报摘要） > `/state`、`/events`（语义待明确）。
每补一个，同步加入 `implemented_topics` 与白名单，清单会自动恢复上报。
