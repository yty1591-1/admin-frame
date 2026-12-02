# ros_gateway：能力、交互流程与调用方式

> **状态**：维护中。适用于网关联调和二次开发。
>
> [机载网关架构](../architecture/ros2-rust-gateway-architecture.md) · [文档中心](../README.md)

## 1. 项目是什么

机载 **策略网关**：客户端连的是本进程（`ros-gateway`），在网关内完成鉴权、策略、租约与运动整形，再直连 ROS 2（`MockRos` 或 `RclRos`）。

**关于「rosbridge」一词（易混，请先读这段）**

| 说法 | 本项目含义 |
| --- | --- |
| rosbridge **协议子集** | 沿用 rosbridge v2 风格的 JSON 帧（`op`/`topic`/`msg`…），但只实现白名单 op；由 **`gw-proto` + `gw-net` 自研解析**，不是嵌一套官方库当中间层 |
| URL 路径 `/rosbridge` | 仅是 WebSocket 握手路径名，兼容旧客户端习惯；**不是**去连外部服务 |
| `rosbridge_server`（常见 9090） | **不部署、不依赖、不转发**；本仓库明确禁止再拉起 9090 |

数据路径是：`客户端 → ros-gateway → RosBridge(rclrs/Mock)`，中间 **没有** rosbridge_server 进程。

| 角色 | 入口 | 典型能力 |
| --- | --- | --- |
| B 端在线（`b_online`） | LAN 明文 `ws://…:8080/rosbridge`（本网关） | 读状态、申领租约、发受限运动 |
| A 端 / 平台（`server`） | 出站 mTLS 隧道（或本地 `tunnel_bind` 明文语义口） | 改模式、网络配置、撤销、以及与 LAN **同一套**策略判定（I2） |

当前阶段：**P0 安全契约已绿**；**P1 探针（rclrs / B6 / C2–C3 / mTLS 骨架）已通**。Mock 联调 ≠ 真机安全验收。

---

## 2. 已具备能力

### 2.1 协议与会话

- LAN WebSocket：自研帧编解码 + tokio 多连接（**非** `rosbridge_suite` / `rosbridge_server`）
- 帧形态兼容 rosbridge 子集 JSON；策略与安全语义由本网关强制，不依赖上游中间件
- 首帧鉴权（唯一扩展 op：`auth`）；超时 / 次数限制；未鉴权禁止业务
- 允许 op：`subscribe` / `unsubscribe` / `publish` / `call_service`
- 明确拒绝：`advertise*`、`fragment`、`png`、`cbor-raw`、Action 相关 → `unsupported_op`
- 会话出站：`SessionOutbox` + `telemetry-tick` 推送订阅话题

### 2.2 安全与策略

- 话题 / 服务白名单，默认拒绝
- 角色 × 入口 × scope × 仲裁模式联合判定
- 服务端专属能力（改模式、蜂窝/Wi‑Fi、撤销）**仅隧道入口**
- JWT scope 按资源逐项强制，生效权限为 token scopes 与角色上限、入口、模式、白名单的交集；未知服务/话题拒绝
- `JwtVerifier`（ES256/EdDSA + `cnf.jkt` PoP）；JWKS 缺省使用拒绝验证器，可通过 `wait_for_tunnel_keys` 在平台 mTLS 登录后热装公钥；开发可用 `MockVerifier`（`--dev-mock`）
- 平台持有签发私钥并直接向客户端签发 scoped token；机器人不签发 token，隧道只供给 JWKS/撤销材料
- JSONL 审计；独立 motion watchdog；断开 / 释放租约有限零速（3 帧）

### 2.3 运动控制

- 客户端可写：`/cmd_vel_limited`；两个 ROS profile 均将限速后的指令发布为标准 `geometry_msgs/msg/Twist` 到 `/cmd_vel/manual`。RK3588 另可写 `/navigation/mission/request`、`/navigation/move/web`、`/initialpose`

- 必须持租约 + `generation`；租约 TTL 5 s；指令 deadline 500 ms
- 限幅 / 加速度整形；固定发布频率（配置 `publish_hz`）

### 2.4 ROS 适配

| 后端 | 启用方式 | 说明 |
| --- | --- | --- |
| `MockRos` | 默认 | 进程内模拟，无 DDS |
| `RclRos` | `--features jazzy` 或 `humble`（互斥；`rclrs`≡jazzy）+ `ros_backend=rclrs` 或 `--ros` | 可选 `ros_distro` / `ros_profile`（`spike`\|`rk3588`）；所有 profile 的运动出口均为 `/cmd_vel/manual` (`geometry_msgs/msg/Twist`)；启动 graph/QoS 自检 |

### 2.5 隧道

| 形态 | 配置 | 行为 |
| --- | --- | --- |
| 本地明文语义入口 | `tunnel_bind` | 第二路 WS，`Entry::Tunnel` + `Role::Server` |
| 平台出站 mTLS | `tunnel.{endpoint,cert_path,key_path,ca_path,…}` | 网关主动登录平台；登录后上报 `capability_manifest`，平台回 `capability_ack` 授予 scopes（未 ack 前零能力）；可接收 `auth.keys` JWKS 热更新 |

完整帧定义、会话时序、心跳重连与错误码见[隧道通道协议 · 平台端接入](../integration/tunnel-protocol.md)。

---

## 3. 交互流程

### 3.1 总览

```mermaid
flowchart LR
  B["B 端客户端"] -->|明文 WS /rosbridge| LAN["gw-net LAN"]
  P["平台 / A 端"] -->|mTLS JSON 行| TUN["gw-net tunnel"]
  LAN --> H["SessionHandler<br/>策略·仲裁·运动"]
  TUN --> H
  H --> ROS["RosBridge<br/>MockRos / RclRos"]
  ROS --> DDS["ROS 2 DDS"]
```

### 3.2 LAN：鉴权 → 租约 → 运动 → 断开补零

```mermaid
sequenceDiagram
  participant C as 客户端
  participant G as ros-gateway
  participant R as RosBridge

  C->>G: HTTP Upgrade /rosbridge
  G->>C: auth_required + challenge
  C->>G: auth(voucher, PoP sig)
  G->>C: authenticated(role, scopes)

  C->>G: call_service /control/lease/acquire
  G->>C: ok + generation

  loop 持租约期间
    C->>G: publish /cmd_vel_limited + generation
    G->>R: publish_motion(整形后)
    R-->>G: ok
    G->>C: status ok
  end

  C-->>G: 断开 / lease release
  G->>R: publish_zero（有限 3 帧）
```

要点：

1. 认证前只接受 `auth`；失败累计 → 关连接 `4001`。
2. `LOCAL_ONLY` / `SAFE_STOP` 下外部运动 → `mode_locked`。
3. 缺代次或代次过期 → `lease_invalid`。
4. deadline / 租约过期由 watchdog 停机并补零。

### 3.3 平台隧道：mTLS → 下行业务帧

```mermaid
sequenceDiagram
  participant G as ros-gateway
  participant P as 平台(或 mock)

  G->>P: TCP + mTLS（设备证书）
  G->>P: tunnel_hello(robot_id, firmware_version, ros_profile)
  P->>G: tunnel_login_ack(ok=true, uplink=online)
  P->>G: auth.keys(JWKS)
  G->>P: capability_manifest(revision, topics[], services[], extensions[])
  P->>G: capability_ack(revision, granted[])
  Note over G: 装载 scopes（∩ 角色上限）；未 ack 前零能力
  Note over P: 平台签发细粒度 token 并直接交付 WS 客户端
  Note over G: JWKS 装载前 DenyAll
  loop 心跳
    G->>P: ping
    P->>G: pong
  end
  P->>G: call_service / subscribe / …
  G->>G: process_tunnel_line → dispatch_frame
  G->>P: status 行
  Note over G,P: 会话视为 Entry::Tunnel + Role::Server
```

### 3.4 ROS 侧（RclRos）

- 出站：整形后的运动 → `/cmd_vel/manual` (`geometry_msgs/msg/Twist`, BestEffort)
- 入站：`/battery_state` → 快照 → 遥测 fan-out
- 启动：本端类型硬校验；QoS 仅拒硬冲突（部分 RMW graph 回报 UNKNOWN）

---

## 4. 协议速查（调用方）

### 4.1 连接

```
ws://<host>:8080/rosbridge
```

路径里的 `rosbridge` 只是本网关的 HTTP Upgrade 路径；对端进程是 `ros-gateway`，端口为配置里的 `bind`（常见 8080），**不是** 9090 上的 `rosbridge_server`。

`dev.json` 默认 `127.0.0.1:8080`；`gateway.json` 默认 `0.0.0.0:8080`。

### 4.2 鉴权

服务端下发：

```json
{"op":"status","level":"error","msg":"auth_required","challenge":"<nonce>","code":"unauthenticated"}
```

客户端回复（开发 Mock）：

```json
{"op":"auth","voucher":"<alg=mock 的 JWT>","sig":"<base64url(mock-pop:<challenge>)>"}
```

生产：`jwks_path` 指向 JWKS；凭证需 ES256/EdDSA，PoP 绑定 `cnf.jkt`。

### 4.3 白名单

**可订阅（默认 `spike` profile）**

| 话题 | 说明 |
| --- | --- |
| `/battery_state` | 唯一已实现转发的只读话题 |

> 白名单只列**已实现转发**的名字：`/joint_states`、`/diagnostics` 目前没有订阅，
> 订阅会返回 `not_found`，而不是"成功但永远没有数据"。
> `rk3588` profile 的订阅面见 [RK3588 网关映射](../reference/rk3588-gateway-mapping.md#遥测对外可订阅)。

**可发布（客户端）**

| 话题 | 备注 |
| --- | --- |
| `/cmd_vel_limited` | 需 `linear.x` / `angular.z`；generation 由网关租约状态管理 |

**可 call_service**

| 服务 | 所需能力 | 入口限制 |
| --- | --- | --- |
| `/control/lease/acquire` | `motion.acquire` | 运动模式约束 |
| `/control/lease/release` | `motion.acquire` | 同上 |
| `/cmd_vel/zero` | `motion.command` | 有限补零 |
| `/control/mode` | `control.mode` | **仅隧道** |
| `/network/cellular_policy/set` | `network.cellular` | **仅隧道** |
| `/network/wifi/configure` | `network.wifi` | **仅隧道** |
| `/auth/revoke` | `auth.revoke` | **仅隧道**（业务实现可仍为 unsupported） |

### 4.4 运动发布示例

```json
{
  "op": "publish",
  "id": "p1",
  "topic": "/cmd_vel_limited",
  "msg": {
    "linear": {"x": 0.1},
    "angular": {"z": 0.0}
  }
}
```

### 4.5 常见拒绝码

| code | 含义 |
| --- | --- |
| `unauthenticated` | 未鉴权 / 凭证失败 |
| `deny_scope` | 能力或入口不够 |
| `not_found` | 非白名单资源 |
| `lease_invalid` | 无租约 / 代次错误 |
| `mode_locked` | 当前模式禁止该写入 |
| `interlock` | 设备物理状态不允许（如充电中禁止外部运动） |
| `unsupported_op` | 协议子集外 op |

断开码：`4001` 鉴权失败，`4003` 会话过期，`4007` UTF-8，`4008` 协议违规。

---

## 5. 配置与 CLI

### 5.1 二进制

```text
ros-gateway [选项]

  --config <path>         默认 config/gateway.json
  --check-config          只校验并打印摘要
  --dev-mock              MockVerifier（alg=mock）
  --dev-voucher           打印开发凭证约定
  --ros / --ros-backend   mock|rclrs
  --tunnel-bind <addr>    明文隧道语义入口；空串关闭
```

### 5.2 主要配置字段

| 字段 | 作用 |
| --- | --- |
| `robot_id` | 凭证 `aud` |
| `bind` | LAN 监听 |
| `role` / `mode` | 默认角色与仲裁模式 |
| `limits.*` | 会话数、订阅数、节流、publish_hz |
| `auth.*` | 鉴权次数/超时/会话上限/时钟偏移 |
| `dev_mock` | 是否允许 Mock 验签 |
| `jwks_path` | 真实验签 JWKS |
| `ros_backend` / `ros_node` | ROS 后端与节点名 |
| `ros_distro` / `ros_profile` | 发行版校验；`spike` 或 `rk3588` 接口画像 |
| `tunnel_bind` | 本地 Tunnel WS |
| `tunnel` | 出站 mTLS（`endpoint`/`cert_path`/`key_path`/`ca_path`/`heartbeat_ms`/`server_name`） |

### 5.3 预制配置

| 文件 | 用途 |
| --- | --- |
| `config/dev.json` | 本机联调：SHARED + Mock + 可选 `tunnel_bind` |
| `config/gateway.json` | 生产默认：LOCAL_ONLY、无 mock |
| `config/p1-rclrs.json` | Jazzy 下 C2/C3：SHARED + `ros_backend=rclrs` + `ros_distro=jazzy` |
| `config/p1-rclrs-humble.json` | Humble 真机：`ros_distro=humble` + `ros_profile=rk3588` |
| [RK3588 网关映射](../reference/rk3588-gateway-mapping.md) | 真机话题/服务映射与冲突策略 |
| `config/p1-tunnel-mock.json` | 对接 `platform_tunnel_mock.py` |

---

## 6. 推荐调用路径

### 6.1 纯协议联调（无 ROS）

```bash
# Linux / 容器（本机 Windows 通常缺 MSVC link.exe）
cargo run -p gw-bin -- --config config/dev.json --dev-mock

# 另开终端
python tests/mock_executor.py
# 或自动拉起网关：
python tests/mock_executor.py --start-server target/debug/ros-gateway --config config/dev.json
```

### 6.2 发行版容器：RclRos 对打（B6 / C2–C3；默认 Jazzy，Humble 设 `ROS_DISTRO=humble`）

```bash
docker volume create ros-gateway-p1-ws

# 首次热工作区（ros2_rust + 标准接口）
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable ros:jazzy-ros-base bash scripts/run_p1_spike_phase_b.sh

# B6：smoke ↔ ros2 topic echo/pub
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable -e ROS_DOMAIN_ID=42 \
  ros:jazzy-ros-base bash scripts/run_p1_b6_pair.sh

# C2/C3：网关 WS 鉴权租约 → DDS 可见运动/零速
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable -e ROS_DOMAIN_ID=42 \
  ros:jazzy-ros-base bash scripts/run_p1_c2_c3.sh
```

说明：ROS 运动出口为标准 `geometry_msgs/msg/Twist`；租约和 deadline 由网关内部管理，不编码进消息。

### 6.3 平台 mTLS 模拟联调

```bash
python tests/platform_tunnel_mock.py gen-certs --out .spike-out/tunnel-certs
python tests/platform_tunnel_mock.py serve --certs .spike-out/tunnel-certs --scenario smoke --once

# 另开终端
cargo run -p gw-bin -- --config config/p1-tunnel-mock.json --dev-mock
```

- `smoke`：hello → 订阅 `/battery_state` → `/control/mode` → `SHARED`
- `interactive`：REPL 发送 JSON 行（快捷命令 `mode` / `ping` / `quit`）

Docker Desktop 上网关若在容器内跑、mock 在宿主机，请把 `tunnel.endpoint` 改成 `host.docker.internal:9443`。

### 6.4 配置检查与测试

```bash
cargo run -p gw-bin -- --config config/gateway.json --check-config
cargo test --workspace --locked          # 默认无 jazzy/humble
```

---

## 7. 运行时组件

| 线程 / 任务 | 职责 |
| --- | --- |
| `gw-net` tokio | LAN（及可选 `tunnel_bind`）accept + 会话 |
| `tunnel-outbound` | mTLS 出站、心跳、下行 dispatch |
| `motion-watchdog` | 10 ms：deadline / 租约 / 有限补零 |
| `telemetry-tick` | 50 ms：快照 → 出站 publish 帧 |
| `gw-ros-spin`（RclRos） | 短超时 spin，驱动电池订阅 |

审计事件以 JSON 行打到标准输出（如 `lease` / `motion` / `mode` / `disconnect` / `deny`）。

---

## 8. 明确不做（当前边界）

- 无 9090 / relay / ROS 1
- 无 Action / OTA / WebRTC / 点云图像转发
- 无安全 MCU、STO、远程急停执行器
- LAN **无** TLS（ADR-10）；加密只在外层隧道
- 证书由平台体系签发；本仓库只消费 PEM，不负责轮换
- Mock / 探针通过 **不能** 代替硬件失效停机验收

---

## 9. 相关入口

| 文档 / 工具 | 内容 |
| --- | --- |
| [仓库首页](../../README.md) | 构建入口与安全约束 |
| [后端接入要求](../integration/backend-integration-requirements.md) | 网关鉴权、协议和联调验收 |
| [P1 探针计划](../milestones/p1-spike.md) | ROS 2 验证方法与脚本 |
| `tests/mock_executor.py` | LAN 协议联调 |
| `tests/p1_c2_c3_client.py` | C2/C3 WS 客户端 |
| `tests/platform_tunnel_mock.py` | 平台 mTLS 模拟 |
| `scripts/run_p1_*.sh` | 发行版 Docker 一键探针（`ROS_DISTRO=jazzy|humble`） |
