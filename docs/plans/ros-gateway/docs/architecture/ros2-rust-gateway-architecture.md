# 机器人机载网关（Rust + ros2_rust）：架构设计与开发建议

> **状态说明**：此文保留作为实现历史和组件设计参考。权限与接口范围已由[Gateway 开发契约](https://gitea.xiaosu.org.cn/xiaosu-robot/ros_gateway/src/branch/main/docs/architecture/gateway-development-contract.md)取代；与新契约冲突的旧 rosbridge 子集、Server capability-ack 限权及摘要遥测要求不再作为开发依据。

| 项 | 值 |
|---|---|
| 文档版本 | v2.2（v2.1 收窄；LAN 入口改为明文 `ws`，取消 relay 过渡） |
| 状态 | 历史设计参考；当前目标以 Gateway 开发契约为准。现实现状见[网关能力与调用流程](../guides/capabilities-and-flows.md)，阶段验证见[P0 验证记录](../milestones/p0-foundation.md)和 [P1 探针计划](../milestones/p1-spike.md) |
| 依据 | [远程控制与 OTA 平台设计](robot-control-platform-design.md) v1.5（下称“平台文档”）、[ros_web ROS 2 接口契约](https://gitea.xiaosu.org.cn/xiaosu-robot/ros_gateway/src/branch/main/docs/reference/ros-web/ros2-interface-contract.md) |
| 目标读者 | 平台后端、机载软件、安全、运维 |

> **本版是重写，不是修订。** 上一版把网关设计成“自有 REST/SSE 门面”；参考平台文档后重新定位：本项目的对外契约必须是平台已定的 **rosbridge v2.1.0 受限子集**（客户端、服务器、验收矩阵 G1–G10 全部按此写死），内部则用 `rclrs` **直连 ROS2，取消 9090 上的 `rosbridge_server` 进程**。旧版的 REST 路由、SSE 推送、自有租约语义全部作废，其中仍然有效的部分（双运行时桥、运动仲裁、零速兜底、QoS 自检）以新形式保留。

---

## 1. 重新定位：本项目在平台架构中的位置

### 1.1 模块归属

平台文档 §3.1 / §14.1 把机载侧拆成若干模块。本项目只实现其中一部分，且**合并**其中三个：

| 平台模块 | 本项目 | 说明 |
|---|---|---|
| 策略网关（§6） | ✅ **核心** | 唯一外部业务入口与权限判定点 |
| LAN 业务入口 `ws:8080`（§7.1） | ✅ | 明文 ws，在线/离线凭证，角色由上联状态决定 |
| 隧道代理（§3.1） | ✅ 建议同进程 | mTLS 出站、指数退避、心跳 ≤20 s |
| 仲裁节点（§8） | ✅ 进程内模块 | 租约与仲裁状态通过网关业务契约提供，不新增 ROS 图接口 |
| 机载运动适配器（§6.1、§8.4） | ✅ | 限速、租约、截止时间、QoS 注入 |
| 安全适配器 → MCU（§9.7） | ❌ 本轮不规划 | 见 §10；急停执行链路归安全侧 |
| OTA 控制面（§10.1） | ❌ 本轮不规划 | 见 §11；本轮不提供 Action 通道 |
| 遥测与状态（§12.4） | ✅ | 单订阅、多会话分发的 fan-out |
| `rosbridge_server` 127.0.0.1:9090（§14.1） | ❌ **由本项目替代** | ADR-1，见 §2 |
| 配网服务（§7.3） | ❌ | 本项目只按策略调用 `/network/wifi/configure` |
| 射频管理（§4） | ❌ | 但需要它提供上联状态（§14.3 开放问题） |
| WebRTC 端点（§11） | ❌ | 独立进程 |
| 终端 Agent（§14.3） | ❌ | 物理隔离，禁止并入 |
| 安全 MCU 固件（§9） | ❌ | 本轮不规划，见 §10 |

### 1.2 两个关键结论

**结论 A：对外协议是 rosbridge v2.1.0 的受限子集，不是自研 REST。**

平台文档 §1.4、§6.2、§12.5、附录 A 已经把 op 集合、白名单、QoS 注入、`id` 约定全部固定，验收项 G1–G10 也按 op 编写。因此网关必须能解析 `publish` / `subscribe` / `call_service` / `send_action_goal` 等信封（`send_action_goal` 本轮识别后返回 `unsupported_op`），并在网关内完成策略判定。**“受限子集”的含义**：只实现 §6.2 允许的 op，`fragment`、`png`、`cbor-raw`、`advertise*` 一律在解析层拒绝。

**结论 B：内部不用 rosbridge，用 `rclrs` 直连；9090 进程消失。** 本轮已定稿为“一步到位”，不设 relay 过渡期（ADR-2）。

平台文档要求 `rosbridge_server` 只听 `127.0.0.1`（I1、C2），本质是“协议无鉴权，所以只能本机”。如果网关自己就是唯一入口，这条约束由架构取代：**机器人上不存在任何 rosbridge 监听**，R7「所有外部接口无法访问 9090」从“验证项”变成“结构上不可能”。同时省掉一跳 WS 序列化，运动指令的时延与抖动更可控。

由此得到一条改写后的不变量：

> **I1′：机器人上只有一个外部业务入口进程；ROS2 图不向任何外部通道直接暴露；不存在 9090 监听。**

### 1.3 范围外

- 不做 ros_web 的 HTTP 代理、不做任何其他协议的兼容层（上一版这条约束继续有效）。
- 不做射频选路、配网流程、WebRTC、终端通道、MCU 固件、服务器侧逻辑。
- 不实现 rosbridge 的完整协议（参数服务以外的 op、`fragment`、`png`、CBOR 编码全部拒绝）。
- 不规划 OTA 节点与控制面；本轮不提供 Action 通道，`send_action_goal` / `cancel_action_goal` 返回 `unsupported_op`。
- 不规划安全 MCU 与急停执行链路（STO、看门狗、L0–L4）；相关请求统一返回 `unsupported_op` 或 `deny`。

### 1.4 核心不变量

承接平台文档 §3.1，并按本项目改写/补充：

| # | 不变量 | 违反后果 |
|---|---|---|
| I1′ | 唯一外部业务入口；无 9090 监听；ROS2 图不直接外露 | 等同无鉴权 |
| I2 | 所有外部请求（隧道与 LAN）过**同一份**策略执行器 | 两套规则不一致 → 提权 |
| I3 | 机器人侧零签发密钥，只有公钥 | 物理接触即可伪造凭证 |
| I4 | L2（减速）与 L3（锁存）分离，L3 不走 ROS 控制路径 | 抖动导致停机事故 |
| I5 | 离线会话不含任何写类能力 | 无监督破坏性操作 |
| I6 | 远程不得复位 L0/L1/L3 | 反安全模式 |
| I7 | 4G 常开只提供可达性，控制权由 A 端授权决定 | 把可达性当控制权 |
| I8 | 队列延迟计入指令有效期，deadline 只减不增 | 迟到指令被执行 |
| I9 | 禁止保持最后指令：超时即停，不自动续发 | 失控 |
| I10 | 控制代次单调递增，切换与重启使旧代次失效 | 旧指令复活 |
| I11 | 策略加载失败一律 fail-closed（拒绝建连），不允许“默认放开” | 静默提权 |
| I12 | 审计先落盘再生效（控制类操作），断网不丢 | 无法追责 |

---

## 2. 架构决策（ADR）

| # | 决策 | 备选 | 理由 |
|---|---|---|---|
| ADR-1 | **用 rclrs 替代 `rosbridge_server`**：外部仍是 rosbridge 子集，内部直连 DDS | 保留 9090 由网关代理 | 少一跳序列化；QoS/类型由网关固定，彻底消除“首个 advertise 决定 QoS”的绕过面（§6.3③）；9090 结构性不可达 |
| ADR-2 | **一步到位，不做 relay 过渡**：P1 起即用 rclrs，仓库里不存在 rosbridge 客户端实现 | 先 relay 后替换 | 结论 B 已定稿；relay 需要保留 9090 进程，与 I1′ 冲突，且会让 P1 验收对象与最终形态不一致；ros2_rust 风险由 P0 spike 与 C++ shim 兜底（§17） |
| ADR-3 | **外部只实现 rosbridge v2.1.0 子集** | 自研 REST | 平台客户端与验收矩阵已定；改协议等于重做客户端与测试 |
| ADR-4 | **双运行时 + 通道桥**：rclrs 独占一个 OS 线程 spin，tokio 跑 ws/策略/仲裁/审计 | 把 rclrs 塞进 tokio | rclrs executor 不是 tokio Future 驱动；隔离后边界只有 channel |
| ADR-5 | **仲裁在进程内**；租约与模式只经网关控制面暴露 | 独立仲裁节点进程 | 少一跳、单写者天然成立；ROS 图只使用设备已有的标准接口 |
| ADR-6 | **会话与凭证离线可验**：ES256 + `cnf.jkt` 持有证明 + `jti` 持久化 | 在线校验 | C6 要求 LAN 直连离线可验；机器人只存公钥（I3） |
| ADR-7 | **安全执行不在本项目**：STO、看门狗、锁存与复位由安全 MCU 与硬件承担；网关不实现执行链路，也不提供复位接口 | 网关自建急停通道 | 安全链路必须独立于业务软件；远程复位是反安全模式 |
| ADR-8 | **遥测单订阅 fan-out**：一个 ROS 订阅，按会话节流分发 | 每会话一个订阅 | rclrs 订阅数与会话数解耦，配额（16 订阅/会话）只在分发层实现 |
| ADR-9 | **审计本地环形缓冲 + 隧道异步补传** | 直写远端 | 断网不丢（I12） |
| ADR-10 | **LAN 入口只用明文 `ws`，不规划 TLS 与证书**：鉴权放在首帧 `op:"auth"` | WSS + 服务端证书/客户端证书 | 现场没有证书签发与轮换流程，WSS 会把部署问题变成阻塞项；LAN 按受控网络部署；凭证校验与传输解耦，将来要加密只加外层隧道，协议不变 |

---

## 3. 总体架构

### 3.1 部署视图

```mermaid
flowchart TB
  subgraph EXT["外部"]
    B["B 端 App / 上位机<br/>业务 LAN"]
    S["A 端边缘服务器"]
  end

  subgraph GW["机载网关进程（本项目）"]
    direction TB
    NET["gw-net<br/>LAN ws:8080 / 隧道 mTLS 出站"]
    PROTO["gw-proto<br/>rosbridge v2.1.0 子集"]
    SESS["gw-session<br/>凭证 / jti / 会话"]
    POL["gw-policy<br/>默认拒绝 + 配额"]
    ARB["gw-arbiter<br/>模式 / 租约 / 代次"]
    MOT["gw-motion<br/>限速 / deadline"]
    TEL["gw-telemetry<br/>fan-out"]
    AUD["gw-audit<br/>环形缓冲 + 补传"]
    ROS["gw-ros<br/>rclrs 适配"]
  end

  subgraph ROBOT["机器人其余进程"]
    EXEC["执行侧 cmd_mux<br/>复核 lease/generation/deadline"]
    NAV["导航 / 本体逻辑<br/>priority 1"]
  end

  B -->|"ws + voucher"| NET
  S <-->|"mTLS 长连接（出站）"| NET
  NET --> PROTO --> SESS --> POL
  POL --> ARB
  POL --> MOT
  POL --> TEL
  SESS --> AUD
  ARB <--> ROS
  MOT --> ROS
  TEL <--> ROS
  ROS -->|"ROS2 图"| EXEC
  NAV -->|"lease 申请（ROS2）"| ROS
```

### 3.2 三类请求路径

**A 端（服务器，经隧道）**：`call_service`/`subscribe` → 策略按 §12.5 `server_ros_mappings` 映射 → 适配器 → ROS2。服务器不需要额外授权（但 `network.*`、`control.mode.set`、`auth.revoke` 仍是服务器专属 scope）。

**B 端在线（LAN 或隧道）**：`publish /cmd_vel_limited` → 策略校验 scope+模式+租约 → 运动适配器 → 标准 `geometry_msgs/msg/Twist`（`/cmd_vel/manual`）；`subscribe` → 话题白名单 + 节流；`call_service` → 业务接口（`motion.acquire` 等）。

**B 端离线（`NO_UPLINK` 只读）**：只允许 `state.get`/`state.subscribe`/`state.unsubscribe`（§12.5），其余一律 `deny(mode_offline)`，即使凭证带写 scope（I5）。

**本地自治（priority 1）**：当前仅由网关内部 arbiter 管理；未定义供导航节点申请租约的 ROS 服务。接入外部自治节点需复用设备既有标准接口，不得新增自定义服务。

### 3.3 线程与任务

| 单元 | 类型 | 职责 | 约束 |
|---|---|---|---|
| `ros-thread` | 1 OS 线程 | Node 构造、发布/订阅、服务客户端、graph 查询 | 循环顺序：优先级命令 → 普通命令 → spin(≤10 ms) → tick；服务调用必须带超时 |
| `tokio-main` | 2–4 worker | ws 监听、会话任务、策略、审计、隧道 | 禁止 `block_on`、禁止持锁跨 `await` |
| `arbiter` | 1 task | 模式/租约/代次状态机，独占写 | 只做内存状态 |
| `motion-tick` | 1 task | 20 Hz 合并下发、deadline 检查 | 与 arbiter 通过消息交互 |
| `tunnel` | 1 task | mTLS 连接、退避重连、心跳、帧复用 | 心跳 ≤20 s（NAT 30 s） |
| `audit` | 1 task | 落盘、环形缓冲、上报 | 控制类先落盘 |

---

## 4. 模块与 crate 划分

```
ros_gateway/
├── Cargo.toml
├── rust-toolchain.toml            # 1.85+（rclrs 0.8 要求）
├── crates/
│   ├── gw-domain/                 # 角色/能力/错误码/状态机，无 ROS、无 axum
│   ├── gw-proto/                  # rosbridge v2.1.0 子集：帧、id、错误、schema
│   ├── gw-session/                # voucher 验签、jti、会话、时钟
│   ├── gw-policy/                 # 规则编译与判定、配额
│   ├── gw-arbiter/                # 模式、租约、代次
│   ├── gw-motion/                 # 限速、deadline、标准 Twist 运动适配
│   ├── gw-telemetry/              # fan-out、节流、配额
│   ├── gw-ros/                    # 唯一允许 use rclrs 的 crate
│   ├── gw-audit/                  # JSONL 环形缓冲 + 补传
│   ├── gw-net/                    # ws 服务端（明文）、mTLS 隧道客户端、首帧鉴权
│   └── gw-bin/                    # main、配置、启动顺序、信号
├── config/gateway.yaml            # 策略/配额/QoS/限值（与平台 §12.5 同构）
├── deploy/systemd/ros-gateway.service
├── deploy/docker/Dockerfile
└── tests/                         # mock 执行侧
```

| crate | 关键依赖 | 禁止 |
|---|---|---|
| gw-domain | `thiserror`、`serde` | ROS、tokio、网络 |
| gw-proto | `serde`、`serde_json` | 业务逻辑 |
| gw-session | `p256`/`ed25519-dalek`、`sha2`、`base64`、`rusqlite` | ROS |
| gw-policy | `serde_yaml`、`gw-domain` | 网络 |
| gw-arbiter | `tokio`、`gw-domain` | ROS 类型 |
| gw-ros | `rclrs = "=0.8.0"`、消息 crate | axum、策略 |
| gw-net | `tokio-tungstenite`、`tokio-rustls`、`rustls`（仅隧道客户端用到 TLS） | 策略判定 |

CI 守门：`cargo tree -p gw-domain | grep -E 'rclrs|rustls'` 必须为空。

---

## 5. 运行时与并发

### 5.1 桥接协议

```rust
pub enum RosCmd {
    Publish { topic: Topic, payload: Payload, reply: oneshot::Sender<Result<(), GwError>> },
    AddSubscription { session: SessionId, spec: SubSpec },
    RemoveSubscription { session: SessionId, handle: SubHandle },
    CallService { svc: SvcId, args: SvcArgs, timeout: Duration, reply: oneshot::Sender<Result<SvcReply, GwError>> },
    GraphQuery { query: GraphQuery, reply: oneshot::Sender<Result<GraphReply, GwError>> },
    Park { reply: oneshot::Sender<()> },   // 退出前补零速
}

pub enum PriorityCmd {
    ZeroBurst { frames: u8 },
}
```

- 普通命令通道 `mpsc::channel(64)`，`try_send` 失败返回 `busy`（对应 rosbridge 的 `status: error`），**绝不无限排队**（排队等于把时延变成不可控风险，直接违反 I8）。
- 遥测方向用 `watch`（状态类）与 `broadcast`（事件类）：前者只保留最新，后者慢会话丢帧并计配额。
- 每个跨线程请求带 `oneshot`，超时由调用侧控制（`tokio::time::timeout`）。

### 5.2 为什么不在 tokio 里 `await` rclrs

`rclrs::spin()` 阻塞，异步变体由它自己的 executor 驱动，不是 tokio Future。可行解只有：单线程桥（本设计）、guard condition 唤醒（rclrs 0.8 声称支持 wait set，P2 再验证）、独立进程 IPC（过度设计）。**v1 用单线程桥**，把“每命令 ≤10 ms 额外延迟”写进 SLA。

### 5.3 订阅 fan-out 与配额

```
ROS 订阅（1 个/话题） → broadcast<Arc<Msg>>（容量 16）
   → 每会话 task：节流（min_throttle_rate_ms=100）→ 编码 → ws 发送
   → 配额检查（512 kbps、单消息 256 KB）
   → 超限：丢最旧 + 告警（不阻塞其他会话）
```

- 会话数上限 `max_sessions`，新建频率 5/min（防枚举）。
- 单会话订阅 16 个，`unsubscribe` 只允许自己的 `id`（G6）。
- 出站不排队：慢客户端丢帧，绝不反压 ROS 线程。

### 5.4 定时与 deadline

| 定时器 | 周期 | 归属 |
|---|---|---|
| 运动合并下发 | 50 ms（20 Hz） | motion-tick |
| 客户端指令超期检查 | 50 ms | motion-tick（500 ms 窗口） |
| 租约过期检查 | 50 ms | arbiter |
| 隧道心跳 | 10–20 s | tunnel |
| 审计补传 | 5 s | audit |
| 上联状态复核 | 1 s | session（入口可用性、角色降级） |

所有截止时间用**单调时钟**（`Instant`）表示；`String`/JSON 里出现的绝对时间只用 `ts_ns`。

---

## 6. 外部契约：rosbridge v2.1.0 受限子集

### 6.1 op 矩阵（承接平台 §6.2）

| `op` | 服务器 | B 端在线 | B 端离线 | 本实现 |
|---|---|---|---|---|
| `auth` | 首帧一次 | 首帧一次 | 首帧一次 | 唯一扩展 op；成功后不再接受 |
| `subscribe` / `unsubscribe` | ✅ 白名单 | ✅ 白名单 | ✅ 白名单 | gw-telemetry + 归属校验 |
| `publish` | 仅运动适配器 | 仅运动适配器 | ❌ | gw-motion |
| `call_service` | 白名单映射 | 白名单业务映射 | ❌ | gw-policy → 适配器 |
| `send_action_goal` / `cancel_action_goal` | ❌ | ❌ | ❌ | 本轮无 Action 通道，返回 `unsupported_op` |
| `advertise`/`unadvertise` | ❌ | ❌ | ❌ | `status: error` |
| `advertise_service`/`advertise_action`/`action_feedback`/`action_result` | ❌ | ❌ | ❌ | 解析层直接拒绝 |
| `fragment` / `png` / `cbor-raw` | ❌ | ❌ | ❌ | 解析层直接拒绝（无 `topic` 字段，G1） |

### 6.2 连接与首帧鉴权

LAN 入口是明文 `ws://`（不规划 TLS 与证书，见 §14.1），没有 TLS 握手层可承载凭证，因此鉴权放在**建连后的首帧**。协议相对标准 rosbridge 只多一个 `op:"auth"`：

```
客户端 → ws://<robot>:8080/rosbridge（Upgrade: websocket，无额外头）
服务端 → {"op":"status","level":"error","msg":"auth_required","challenge":"<nonce>","code":"unauthenticated"}
客户端 → {"op":"auth","voucher":"<jwt>","sig":"<base64(sig over nonce)>"}
服务端 → {"op":"status","level":"info","msg":"authenticated"}   ← 之后才是正常 rosbridge 帧
```

- 认证前只接受 `auth`：其他 op 一律回 `code:"unauthenticated"` 并计审计；认证前不得建立任何订阅（防止未认证数据泄漏）。
- 认证超时 5 s、最多 3 次；失败断开（`4001` 未认证、`4003` 策略拒绝、`4008` 配额/限流）。
- 角色不由客户端指定：隧道入口 = `server`；LAN 入口 = `b_online`（`WIFI_UPLINK`）或 `b_offline`（`NO_UPLINK`）；`CELL_UPLINK` 下 LAN 监听关闭。
- `id` 命名沿用平台 §6.6：`{tenant}:{session}:{seq}`，网关校验前缀归属（G6）。
- 错误统一为 `{"op":"status","id":...,"level":"error","msg":"deny:policy","code":"..."}`；`code` 用稳定枚举（`unauthenticated`、`deny_scope`、`mode_locked`、`lease_invalid`、`quota`、`unsupported_op`、`not_found`、`timeout`）。
- 单帧上限：B 端 256 KB（超出即拒绝并计审计），服务器 1 MB；解析超时 1 s。
- 明文 ws 不提供传输加密：LAN 按受控网络（隔离 VLAN/交换机）部署；需要加密时在外层加隧道，本协议不变。

### 6.3 业务接口 → ROS2 映射

| 接口（§12.5） | 入口 | 内部动作 | ROS2 目标 |
|---|---|---|---|
| `state.get` | server / b_online / b_offline | 读快照 | 订阅缓存（battery/joints/diagnostics/control_mode） |
| `state.subscribe` / `state.unsubscribe` | 同上 | 订阅白名单话题 | 同 §12.4 |
| `motion.acquire` | server / b_online | 申请租约 | 进程内 arbiter |
| `motion.command` | server / b_online | 校验、限速、deadline/watchdog | `/cmd_vel/manual`（`geometry_msgs/msg/Twist`）；租约与 deadline 仅由网关内部强制 |
| `network.cellular.set` | server | 服务调用 | `/network/cellular_policy/set` |
| `network.wifi.configure` | server | 服务调用 | `/network/wifi/configure` |
| `auth.revoke` | server | 会话管理 | 进程内 + `/auth/revoke` 审计 |
| `control.mode.set` | server | 模式切换 | 进程内 arbiter（状态不再通过自定义 ROS topic 发布） |

参数校验在网关内完成（G3）：数值有限、速度上限来自车型配置，**车型配置缺失直接拒绝运动**（§12.5）；字符串长度、枚举值、时间范围逐项校验。

### 6.4 三个绕过面的落点

| 绕过面 | 本实现的处理 |
|---|---|
| `fragment` 无 `topic` | 解析层拒绝，不进入策略（G1） |
| 同名服务/动作被顶替 | 禁止 `advertise_service`/`advertise_action`（G2）；服务清单编译期固定 |
| `publish` 隐式建话题并定 QoS | 网关**不转发**客户端的 `type`/`qos`/`latch`/`queue_size`；话题名做白名单改名（外部 `/cmd_vel_limited` → `/cmd_vel/manual`）；QoS 由网关固定（G3） |
| `cbor-raw` 泄露原始字节 | 编码白名单只有 `json`（G4） |

### 6.5 QoS 注入（承接平台 §6.4）

| 话题分类 | history | depth | reliability | durability |
|---|---|---|---|---|
| 遥控指令 | keep_last | 1 | best_effort | volatile |
| 遥测 | keep_last | 10 | reliable | volatile |
| 状态/配置 | keep_last | 1 | reliable | transient_local |

因为**所有 publisher 都由网关创建**，平台 §6.3③ 的“首个 advertise 决定 QoS”问题在结构上消失——这是 ADR-1 的直接收益。

---

## 7. 凭证与会话

### 7.1 校验顺序（承接平台 §5.4）

1. 算法白名单（`ES256`，可选 `EdDSA`）、`iss`、`kid` → 取公钥验签。
2. `aud == 本机 SN`；`nbf <= now < exp`（需可信时间，见 §7.4）。
3. `cnf.jkt` 持有证明：对首帧 `auth_required.challenge` 验签，并核对 JWK thumbprint（RFC 7638）。
4. **原子**检查并持久化 `jti`（SQLite `UNIQUE`），同时预留会话名额；同一凭证并发最多成功一次（V4）。
5. 有效 scope = 凭证 scope ∩ 入口允许范围 ∩ 模式允许范围；会话截止 = `min(exp, now + smax)`，随后映射到单调时钟。

### 7.2 角色降级

| 上联状态 | LAN 入口 | 角色 | 允许的接口 |
|---|---|---|---|
| `WIFI_UPLINK` | 开放 | `b_online` | §12.5 中 b_online 行 |
| `CELL_UPLINK` | **关闭** | 仅经隧道 | 默认只读；控制须 A 端授权（§5.8） |
| `NO_UPLINK` | 开放（业务 LAN 可达） | `b_offline` | 仅 `state.*` |

上联状态变化（离开 `WIFI_UPLINK`）→ 立即终止在线 LAN 会话并撤销其租约（平台 §5.5）；恢复后客户端重新认证。

### 7.3 撤销 <2 s 的实现

```
隧道收到 /auth/revoke（或服务器下发）
  → session_registry.cancel(session_id)
  → 该会话 task 的 CancellationToken 触发
  → 关闭 ws 连接、取消订阅、回收租约、写审计
```

关键：会话 task 必须**每个发送循环都检查取消令牌**；编码与发送之间不得有不可中断的长阻塞（单帧编码 <5 ms）。

### 7.4 时钟鲁棒

- 可信时间来源：`systemd-timesyncd`/`chrony` 同步标志（`/run/systemd/timesync/synchronized` 或 `timedatectl show`）。
- 无同步、检测到回拨、可信时间丢失 → **拒绝新建 LAN 会话**、终止离线会话、告警（V7/V8）。
- 建立会话时把截止点映射为单调时钟；向前校正可提前到期，向后校正保留原截止点。
- 重启后重新校验绝对有效期，保留仍在有效期内的 `jti`。

### 7.5 密钥管理

`kid → 公钥` 映射内置，保留当前 + 下一把；轮换走“新公钥包”推送（随软件更新包或独立配置包下发）；root key 指纹固化在固件/TPM。私钥永不出现在机器人侧（I3）。

---

## 8. 仲裁

### 8.1 模式状态机（承接平台 §8.2）

```mermaid
stateDiagram-v2
    [*] --> LOCAL_ONLY
    LOCAL_ONLY --> SHARED: 服务器授权 / 隧道就绪
    SHARED --> SERVER_ONLY: 服务器抢占，执行侧确认撤销
    SERVER_ONLY --> SHARED: 服务器释放 + 租约交接
    SHARED --> LOCAL_ONLY: 控制源丢失，按配置停车降级
    SHARED --> SAFE_STOP: 停车降级 / 仲裁异常
    SERVER_ONLY --> SAFE_STOP: 控制源丢失 / 仲裁异常
    LOCAL_ONLY --> SAFE_STOP: 无授权源且会话结束
    SAFE_STOP --> LOCAL_ONLY: 本地一次性 token
```

### 8.2 租约与代次

```rust
struct Lease {
    lease_id: LeaseId,
    generation: Generation,     // 模式切换、抢占、重启后 +1
    source: Source,             // server | b_online | local_auto
    priority: u8,               // 100 / 50 / 1
    session: SessionId,
    ttl: Duration,              // 映射到单调时钟
    issued_at: Instant,
}
```

- 签发即在网关内部更新租约；不向 ROS 图发布自定义租约消息。执行安全由网关 watchdog 与设备侧独立 watchdog 共同承担。
- 撤销/抢占/模式切换：先 `generation += 1`，再广播撤销，再确认执行侧停稳，才允许新租约（平台 §8.4）。
- 重启使代次失效：进程启动时 `generation = 0` 强制清空，且启动后 3 s 内不接受任何运动（等待执行侧重新对齐状态）。

### 8.3 抢占时序（承接平台 §13.4）

```
S → G: control.mode.set(SERVER_ONLY)
G: 策略校验（server role + scope）
G: 拒绝所有非服务器运动请求（后续 motion.command → deny:mode_locked）
G: arbiter.revoke(旧租约) + generation += 1
G → 执行侧: 零速 geometry_msgs/msg/Twist；网关撤销内部租约
执行侧 → G: 停稳确认通过已有标准状态接口或设备反馈获取
G → S: 模式生效
```

**必须实现的一条**：`deny` 的返回要带稳定 `code`，客户端据此区分“模式锁”和“租约失效”。

### 8.4 本地自治接入

- 当前租约仅由网关 arbiter 内部管理；没有自定义 ROS 租约服务。
- 自治节点接入时，使用机器人既有标准控制接口并由网关独占写入，避免同一运动通道双写。
- `LOCAL_ONLY`、`SHARED`、`SERVER_ONLY` 的优先级规则由 arbiter 管理；具体执行侧接口遵循设备原生契约。

### 8.5 冲突检测（平台 §8.5）

同一 `generation` 出现两个有效持有者 → 立即撤销全部租约、受控停车、告警。用 `debug_assert` + 运行期检查双保险。

---

## 9. 运动适配器

### 9.1 链路

```
外部 publish /cmd_vel_limited (Twist)
  → gw-policy：scope(publish:cmd_vel_slow) + 模式 + 租约 + 会话归属
  → gw-motion：参数/限速/序列号/deadline 校验
  → gw-ros：publish /cmd_vel/manual (geometry_msgs/msg/Twist)
  → 执行侧 cmd_mux：按设备侧 watchdog/控制权约束消费 Twist（消息不承载租约或 deadline）
```

### 9.2 校验链（顺序固定，任一失败即拒并审计）

| 步 | 检查 | 失败码 |
|---|---|---|
| 1 | 话题名在白名单内 | `deny_scope` |
| 2 | 会话有 `publish:cmd_vel_slow` 且模式允许 | `deny_scope` / `mode_locked` |
| 3 | 会话持有 `control` 租约（源码/代次匹配） | `lease_invalid` |
| 4 | `sequence` 严格递增（每会话单调） | `stale_command` |
| 5 | 数值有限且 `|v| ≤ vmax`、`|ω| ≤ ωmax`（配置缺失 → 拒） | `bad_arg` |
| 6 | 封装 `deadline = now + 500 ms`（初始标定值） | — |

### 9.3 下发节奏与超期

- 合并到 20 Hz 下发：同一 50 ms 窗口只发最后一条，**不补发历史指令**。
- 客户端 ≥2 Hz 续发才保持运动；超过 500 ms 无新指令 → 立即发零速 `geometry_msgs/msg/Twist`，并置状态 `Stopping`。
- 租约 `ttl_ms` 到期（默认 3000 ms）→ 网关内部撤销租约并停车。
- 结束运动时补 3 帧零速（50 ms 间隔），然后才回到 `Idle`。

### 9.4 禁止保持最后指令（I9）

适配器**不做**“每 50 ms 重发缓存的速度”这种实现——那等于无限延长客户端指令寿命。缓存里只存“最近一次有效指令”，超过 500 ms 即视为无效并停车。这一条必须写在代码注释里，并在单测里覆盖。

---

## 10. 安全：本轮边界

- 安全 MCU、STO、看门狗、L0/L1/L2/L4 以及急停的锁存与复位，全部由安全侧与硬件负责；**本项目不规划、不实现**，也不设计 UDP 报文、重传与回执。
- 网关不提供任何急停断言或复位接口：`safety.estop.assert` 本轮不对外提供；复位类请求一律 `deny` 并审计（E6 因此天然满足）。
- 网关不做“自动恢复运行”：进程重启后一律从 `LOCAL_ONLY` + 零速开始，重新获取租约。
- 急停状态若后续由安全模块提供（话题或独立通道），网关只消费它做运动互锁，**不参与判定、不参与锁存**。
- 待与安全团队冻结三件事：① 锁存/复位的接口归属 ② 急停状态以什么形式送达网关 ③ 断言通路是否允许经过网关。

### 10.1 为什么这样切

网关是业务软件，与 ROS 线程、tokio 任务共享同一故障域；把急停执行链路放进来，等于让“可能被遥控流量打满 CPU 的进程”承担安全职责。平台 §9.2 的分层本就要求 L0–L2 与业务软件无关，本轮把 L3 也推迟到接口冻结后再接入，边界更干净。

---

## 11. OTA：本轮不规划

- 不设计 OTA 节点，不实现 Action 客户端；`send_action_goal` / `cancel_action_goal` 一律返回 `unsupported_op`。
- 对外不暴露 `ota.query` / `ota.apply` / `ota.cancel`；`/ota/progress` 不发布；验收项 O1–O6 顺延。
- 接入条件（三项齐备后单独立项）：① OTA 节点接口冻结（Action 与服务签名）② 版本与回滚边界 ③ 与维护/停机的互锁规则。

---

## 12. ROS2 直连层（rclrs）

### 12.1 标准 ROS 2 接口约束

本项目的 ROS 图只使用发行版提供的标准消息与服务包（如 `geometry_msgs`、`std_msgs`、`sensor_msgs`、`nav_msgs`、`std_srvs`）；不得创建或依赖自定义 `.msg` / `.srv` / `.action`。

运动出口统一为 `/cmd_vel/manual` 的 `geometry_msgs/msg/Twist`。租约、代次、权限和指令 deadline 属于网关安全状态，在网关内校验并驱动 watchdog，不序列化到 ROS 消息。执行侧仍须配置独立看门狗；标准 Twist 本身不携带超时字段。

租约和模式状态仅保留在网关内部及其 WS 业务契约中，不创建伪装成标准类型的 ROS 状态 topic。网络配置与鉴权撤销也由网关/平台控制面处理，不映射为自定义 ROS 服务。

### 12.2 接口清单

| 方向 | 接口 | 类型 | QoS |
|---|---|---|---|
| 订阅 | `/battery_state` | `sensor_msgs/BatteryState` | reliable, keep_last 10 |
| 订阅 | `/joint_states` | `sensor_msgs/JointState` | reliable, keep_last 10 |
| 订阅 | `/diagnostics` | `diagnostic_msgs/DiagnosticArray` | reliable, keep_last 10 |
| 发布 | `/cmd_vel/manual` | `geometry_msgs/msg/Twist` | best_effort, keep_last 1 |
| 服务（真机代理） | `/stand_up`、`/lie_down`、`/stop` 等 | `std_srvs/srv/Trigger` | 默认 |
| 服务（真机代理） | `/cmd_vel/set_manual_mode` 等布尔开关 | `std_srvs/srv/SetBool` | 默认 |
| 服务（本机提供） | `/control/lease/acquire`、`/control/lease/release` | 网关 WS/内部 arbiter 契约，不是 ROS 自定义服务 | 不适用 |
| 服务（兼容） | `rosapi/*` 最小集 | — | 见 §12.4 |

### 12.3 QoS 与类型漂移

- 启动自检：对网关创建/依赖的标准 ROS 接口做 graph 查询，核对类型与 QoS；**不匹配则启动失败并打印具体接口**（fail fast）。
- 所有 topic 名与类型集中声明在 `interfaces.rs`，仅登记 ROS 发行版标准消息/服务类型，编译期检查，禁止散落字符串或自建类型。

### 12.4 替代 `rosapi`

平台 §1.4 说“参数与图查询走 `call_service` 调 `rosapi`”。既然 9090 消失，网关**自己实现**最小 `rosapi` 兼容服务（`/rosapi/topics`、`/rosapi/topics_and_raw_types`、`/rosapi/nodes`、`/rosapi/services`、`/rosapi/get_param`），底层用 rclrs graph 查询与参数 API。只实现白名单客户端会用到的子集，未实现的返回 `not_found`。

### 12.5 构建

`rclrs` 链接 `librcl`，ABI 与发行版绑定：在机器人同款基础镜像里用 colcon 构建（`libclang-dev` + `colcon-cargo` + `colcon-ros-cargo`），`rust-toolchain.toml` 固定 1.85+，`rclrs = "=0.8.0"` 精确锁版本（0.6→0.8 之间 API 与 feature 有破坏性变化）。

---

## 13. 配额、限流与审计

### 13.1 配额（承接平台 §6.5）

| 维度 | 默认 | 超限 |
|---|---|---|
| 单会话订阅数 | 16 | 拒绝 + 告警 |
| 新建会话/分钟 | 5 | 拒绝 |
| 单会话出站带宽 | 512 kbps | 丢最旧 + 告警 |
| 最小 `throttle_rate` | 100 ms | 强制提升 |
| 单消息（B 端） | 256 KB | 拒绝 |
| 会话总数 | `max_sessions` | 拒绝 |
| 控制指令频率 | 50 条/s/会话 | 丢弃 + 计审计 |

### 13.2 审计

- 每条允许与拒绝都记录：`ts`、`role`、`tenant`、`session_id`、`jti`、`op`、`resource`、`decision`、`reason`、`mode`、`generation`。
- 控制类操作**先落盘再返回**（I12）；本地环形缓冲（建议 64 MB）+ 隧道异步补传。
- 审计不可被客户端影响：写入独立 task，不与会话共享缓冲区。

---

## 14. 部署与暴露面

### 14.1 端口（对齐平台 §14.1/§14.2）

| 方向 | 端口 | 来源/目标 | 启用条件 |
|---|---|---|---|
| IN | TCP 8080（ws，明文） | 业务 LAN | `WIFI_UPLINK` 或 `NO_UPLINK` |
| IN | 无 | 9090 | **不存在** |
| OUT | TCP 443 | 服务器隧道 | 依上联策略 |
| IN | 全部 | 其他 | 默认 DROP |

- 8080 可配置为任意高位端口；非 root 运行即可，**不需要 `CAP_NET_BIND_SERVICE`**。
- LAN 入口不规划证书：不签发服务端证书、不做客户端证书、不做 TLS 终止；鉴权靠 §6.2 的首帧 `auth`。
- 隧道仍是 mTLS 出站，复用平台下发的设备证书；该证书由平台体系管理，不在本项目内签发/轮换。
- 镜像与 systemd 里**不再包含 `rosbridge_server`**：上线前要确认部署清单、ros_web 启动参数中没有拉起 9090 的项；只要有一个进程监听 9090，I1′ 就被破坏。
- 上联从 `WIFI_UPLINK` 切到 `CELL_UPLINK` 时**关闭 LAN 监听**（平台 §14.2），不是只做鉴权拒绝。

### 14.2 启动顺序

```
1. 加载策略与车型配置（失败 → 退出，I11）
2. 初始化 rclrs Node、创建固定 QoS 的 pub/sub/service
3. 发布零速 3 帧、撤销全部租约、generation=0
4. 等待关键话题首帧（≤3 s）→ 否则 readyz 不通过
5. 启动隧道（mTLS）→ 上线后上报状态
6. 打开 LAN 监听（仅当上联状态允许）
```

启动即 ready 是常见事故源：第 3、4 步必须先完成。

### 14.3 systemd 要点

```ini
[Service]
ExecStart=/opt/ros-gateway/bin/ros-gateway --config /etc/ros-gateway/gateway.yaml
Restart=always
RestartSec=2
Environment=ROS_DOMAIN_ID=42
Environment=RMW_IMPLEMENTATION=rmw_cyclonedds_cpp
```

`SIGTERM`：停收新命令 → 补零速 → 撤销租约 → 关闭监听 → 落盘审计 → 退出。

---

## 15. 验收映射

| 平台验收 | 网关侧对应 | 归属 |
|---|---|---|
| G1 `fragment` 拒绝 | 解析层用例 + 端到端 | 本项目 |
| G2 禁止注册服务/动作 | 解析层用例 | 本项目 |
| G3 参数与 QoS 由服务端固定 | 策略/适配器单测 + 抓包 | 本项目 |
| G4 拒绝 `cbor-raw` | 解析层用例 | 本项目 |
| G5 资源越权 | 策略表驱动测试（全组合） | 本项目 |
| G6 交互归属 | 双会话交叉用例 | 本项目 |
| G7 配额 | 压测 + 断言 | 本项目 |
| G8 审计完整性 | 断网/恢复补传用例 | 本项目 |
| G9 隧道与 LAN 判定一致 | 同一策略双入口跑同一用例集 | 本项目（I2） |
| G10 撤销竞态 | 撤销瞬间灌写请求 | 本项目 |
| A1 抢占交接 | mock 执行侧验证“先停稳再签新租约” | 本项目 + 执行侧 |
| A2 断链/租约/指令过期 | 单车实测停车距离 | 执行侧为主 |
| A3 模式降级 | 联调用例 | 本项目 |
| A4 延迟指令 | 旧代次指令注入，验证无输出 | 本项目 + 执行侧 |
| E1/E2/E3 硬急停与 L2 | 硬件测试 | 安全侧 |
| E4–E8 急停链路与压力 | 本轮不规划，待安全模块接口冻结后验收 | 安全 / MCU |
| E6 远程复位拒绝 | 用例：任何入口复位均 deny | 本项目 |
| V1–V14 凭证 | 单测向量 + 端到端 | 本项目 |
| R7 9090 不可达 | 端口扫描断言 | 本项目（结构性） |
| W1/W6/W10/W12 入口与会话 | 端到端 | 本项目 |
| O1–O6 OTA | 本轮不规划，顺延 | — |
| M1/M2 视频 | 不在本项目 | — |

---

## 16. 测试策略

| 层次 | 做法 | 覆盖 |
|---|---|---|
| 单测 | 策略真值表（角色×scope×模式×资源）、凭证向量（含 `alg:none`、错 SN、重放）、HMAC 向量、状态机穷举 | G1–G6、V1–V9 |
| 协议一致性 | 用官方 rosbridge 客户端 + 预置 `auth` 帧发标准帧，校验网关子集行为；非法帧 fuzz | G1–G4 |
| 集成 | mock 执行侧（基于现有标准状态接口回报停稳） | A1–A4 |
| 时间 | 注入假时钟：回拨、跳变、无同步 | V7/V8 |
| 混沌 | 断隧道、慢客户端、publisher 消失 | 配额、审计、陈旧检测 |
| 性能 | 1000 msg/s 遥测、16 订阅 × 100 会话、单帧 256 KB | 配额与延迟 |
| 实机 | 停车距离、抢占交接 | A2、A4 |

必测“死亡路径”：

1. 运动中 `kill -9` 网关 → 执行侧靠 500 ms deadline 停车（证明网关不是唯一防线）。
2. 撤销与 `publish` 同时到达 → 结果只能是“拒绝”或“撤销后无副作用”，不能是“已发出”（G10）。
3. 模式切换中旧代次指令晚到 → 执行侧零输出（A4）。

---

## 17. 风险与回退

| 风险 | 影响 | 缓解 |
|---|---|---|
| 后续接入 OTA/急停时需要 Action 与 UDP 通道 | 未来功能阻塞 | 本轮外；接入前单独验证（已从 P0 Gate 移出） |
| 标准 ROS 类型、QoS 或图拓扑与真机不符 | ROS 适配不可用 | 启动 graph/type/QoS 自检；只允许标准接口映射 |
| `rclrs` 无稳定性保证 | 升级破坏 | 锁 `=0.8.0`；`gw-ros` 单点隔离；季度评估 |
| JWT/PoP 库能力不足（ES256 裸验签、JWK thumbprint） | 会话层返工 | 用 `p256` + `sha2` 自实现 thumbprint，只依赖成熟 crate |
| 时钟不可信导致 LAN 入口频繁关闭 | 现场不可用 | 部署强制 NTP；启动检查并在 diagnostics 显示 |
| 撤销 <2 s 达不到 | 验收 V10 失败 | 会话 task 可取消设计 + 压测；隧道优先级队列 |
| 上联状态接口缺失（射频管理未提供） | 入口/角色判定无依据 | 与射频团队约定 ROS2 话题/服务（开放问题 1） |
| 构建链重（colcon + bindgen + libclang） | CI 慢 | 固化镜像 + 缓存 |
| 与执行侧对 deadline 的时钟基准不一致 | 误停车/误执行 | 统一用 `CLOCK_MONOTONIC`，联调时对表 |

**回退路径（按代价排序）**：

1. 退回 C++ shim：~300 行 rclcpp 暴露 C ABI，Rust 侧 `bindgen`，契约与策略层不变。
2. 若 rclrs 完全不可用：整体改用 rclcpp 实现，策略/会话层仍可复用（需重写约 1/3 代码）。

注意：**不再保留 relay 退路**（那会重新引入 9090 进程，与 I1′ 和本轮结论 B 冲突）。

---

## 18. 里程碑

| 阶段 | 内容 | 出口 |
|---|---|---|
| P0 能力验证（2 周） | 标准 ROS 接口下的 rclrs 集成、ws 首帧鉴权、ES256+PoP、策略表 | 4 项 Gate 全绿，否则重新评估 ROS 适配方案 |
| P1 只读网关（3 周） | 会话/凭证/策略/审计 + `state.*` + 配额 + 隧道 + LAN | V1–V14（除写类）、G1–G10 的可测部分、R7 |
| P2 仲裁与运动（3 周） | 模式/租约/代次 + 运动适配器 + 执行侧联调 | A1–A4、G9/G10 |
| P3 生产化（2 周） | 实机验收、混沌、压测、部署 | 72 h 稳定 + 本次范围内验收 |

约 10 人周（1 名熟悉 Rust 的工程师），不含执行侧与安全侧的联调时间。

---

## 附录 A：目录骨架

```
crates/gw-ros/src/
├── lib.rs           # RosBridge::spawn() -> (RosHandle, RosCmd, PriorityCmd)
├── node.rs          # Node/QoS/启动顺序（先零速、先撤租约）
├── interfaces.rs    # 全部接口名 + 类型（单点）
├── publisher.rs     # 标准 geometry_msgs/Twist 发布器
├── subscriber.rs    # 遥测 → watch/broadcast
├── service.rs       # 标准 std_srvs Trigger / SetBool 调用
├── graph.rs         # 类型/QoS/publisher 查询 + rosapi 兼容
└── error.rs         # RclrsError → GwError
```

## 附录 B：关键类型

```rust
pub enum Role { Server, BOnline, BOffline }

pub struct Session {
    pub id: SessionId,
    pub role: Role,
    pub tenant: TenantId,
    pub jti: String,
    pub scopes: BitSet,          // 编译期能力枚举
    pub deadline: Instant,       // min(exp, smax)，单调时钟
    pub cancel: CancellationToken,
}

pub enum Decision { Allow, Deny(&'static str) }

pub struct MotionCmd {
    pub lease: LeaseId,
    pub generation: Generation,
    pub sequence: u64,
    pub velocity: (f64, f64),
    pub deadline: Instant,       // now + 500 ms
}
```

## 附录 C：rosbridge 子集实现清单

- [ ] 帧解析：`op` 白名单、单帧大小、超时、`id` 归属
- [ ] `subscribe` / `unsubscribe`：话题白名单、节流、配额、归属
- [ ] `publish`：仅 `/cmd_vel_limited`，剥离 `type/qos/latch/queue_size`，改名
- [ ] `call_service`：业务服务名 → 接口映射、参数校验、超时
- [ ] `send_action_goal` / `cancel_action_goal`：本轮统一返回 `unsupported_op`
- [ ] 拒绝：`advertise*`、`action_feedback/result`、`fragment`、`png`、`cbor-raw`、`set_status_level`
- [ ] `status` 帧与稳定错误码
- [ ] 首帧鉴权：`auth_required` → `auth(voucher+sig)` → `authenticated`；角色由入口决定
- [ ] 隧道与 LAN 共用同一执行器（I2）

## 附录 D：开发规范

- [ ] 除 `gw-ros` 外禁止 `use rclrs`（CI grep）
- [ ] 策略 fail-closed；加载校验失败即退出
- [ ] 所有跨线程调用带超时，生产路径无 `unwrap()`
- [ ] 每个 deadline 用单调时钟；任何队列延迟计入有效期
- [ ] 运动类操作审计先落盘再返回
- [ ] 新接口先加 `interfaces.rs` + 策略表 + 单测，再写实现
- [ ] 任何新增运动路径都要回答：“deadline 到点时谁让它停？”
- [ ] 任何新增外部 op 都要回答：“它会不会绕过 `advertise` 禁令？”
