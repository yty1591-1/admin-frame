# P0：骨架与可验证闭环

> **状态**：历史记录。供维护者追溯 P0 的交付范围、验收和交接决策。

P0 的目标不是"功能齐全"，而是**把安全契约跑成可回归的代码**：LAN 上只有一个合法的
rosbridge 子集入口，未鉴权不能订阅/发布，外部运动必须持租约、带代次、受 deadline 约束，
任何断开都补零速。对应架构文档 v2.2 的 §6（协议）、§8（仲裁）、§18（里程碑 P0）。

## Gate

| Gate | 内容 | 验证方式 | 状态 |
| --- | --- | --- | --- |
| B1 | ws:8080 能起；握手后未鉴权只接受 `auth`；3 次失败关 4001 | `gw-net::server` 单测 + `tests/mock_executor.py` | Linux 容器全绿 |
| B2 | 默认拒绝：白名单外订阅/发布/服务返回对应 `deny_*`，扩展 op 返回 `unsupported_op` | `gw-policy` 单测、`gw-bin::handler` 单测 | Linux 容器全绿 |
| B3 | 运动链路：无租约/旧代次 → `lease_invalid`；非 SHARED/SERVER_ONLY → `mode_locked`；限幅 + 500 ms deadline + watchdog | `handler` 单测、`gw-motion` 单测 | Linux 容器全绿 |
| B4 | 关闭连接/释放租约补零速；审计有记录 | `handler::close_publishes_zero_and_drops_subscriptions` | Linux 容器全绿 |

P0 出口判据（架构文档 §18）：B1–B4 全绿 → 进入 P1（rclrs 直连 + 真实验签器 + 遥测推送）。
否则回退 [机载网关架构](../architecture/ros2-rust-gateway-architecture.md) §17 的 C++ shim 方案。

## 已验证（Linux 容器 / Rust 1.85 toolchain）

- `cargo test --workspace --locked`、`cargo clippy ... -D warnings`：通过。
- `tests/mock_executor.py --start-server … --config config/dev.json`：14 项全 PASS。
- `… --config config/gateway.json --allow-local-only`：LOCAL_ONLY 拒绝矩阵 PASS。
- 配置字段拼写/类型校验、JSONL 审计输出、独立 motion watchdog、会话绝对超时已落地。

**仍未验证**：真实 ROS 2 / `rclrs`、真实验签器、硬件执行器失效停机时延。
本机 Windows 无 MSVC `link.exe`，链接与联调走 Linux 容器；colcon/rclrs 需 ROS 2 Jazzy。

## 代码地图

| 关注点 | 入口 |
| --- | --- |
| 角色/能力位/模式/拒绝码 | `crates/gw-domain/src/lib.rs` |
| rosbridge 帧解析与 status 帧 | `crates/gw-proto/src/{frame,json}.rs` |
| 凭证解析、PoP、jti、验签 trait | `crates/gw-session/src/{jwt.rs,token.rs,challenge.rs,jti.rs}` |
| 白名单/入口/模式/配额 | `crates/gw-policy/src/lib.rs` |
| 模式状态机 + 租约代次 | `crates/gw-arbiter/src/lib.rs` |
| 限幅/整形/deadline/零速计划 | `crates/gw-motion/src/lib.rs` |
| 订阅节流表 | `crates/gw-telemetry/src/lib.rs` |
| 审计（单行 JSON） | `crates/gw-audit/src/lib.rs` |
| ROS 适配边界 | `crates/gw-ros/src/lib.rs`（`RosBridge` trait） |
| ws 握手/帧/首帧鉴权/会话循环 | `crates/gw-net/src/{ws.rs,sha1.rs,server.rs}` |
| 业务组合（策略→仲裁→OS 发布→审计） | `crates/gw-bin/src/handler.rs` |
| 配置与启动 | `crates/gw-bin/src/{config.rs,main.rs}` |

依赖方向单向：`gw-bin → {gw-net, gw-policy, gw-arbiter, gw-motion, gw-telemetry, gw-audit, gw-ros} → gw-domain`；
`gw-net` 不依赖业务 crate，`SessionHandler` 由 `gw-bin` 注入。

## P0 明确不做

- 无 relay、无 rosbridge_server（9090 不存在）、无 ROS 1 兼容；
- 无 OTA / Action 通道（`send_action_goal` 统一 `unsupported_op`）；
- 无安全 MCU、STO、远程急停、复位接口（[机载网关架构](../architecture/ros2-rust-gateway-architecture.md) §10）；
- 无隧道（mTLS 出站由平台模块承担）、无 WebRTC、无点云/图像转发；
- 遥测已接 `telemetry-tick`（快照 → publish 帧 → 会话出站）；ROS 侧回调写入快照仍由 `RclRos`/Mock 提供。

## P1 交接

**先做标准接口探针**（详见 [P1 探针计划](p1-spike.md)）：在 Jazzy/Humble 上用标准 `geometry_msgs/Twist` 和 `sensor_msgs/BatteryState` 验证 `rclrs` 最小 `RosBridge`。

探针通过后：

1. `gw-ros` / `gw-bin`：`RclRos` 与 `--features rclrs --ros` 已接线；启动 graph/QoS 自检已落（见 `RclRos::verify_spike_graph`）。
2. `gw-session`：`JwtVerifier`（ES256/EdDSA + `cnf.jkt` PoP）已落地；配置 `jwks_path` 启用，未配置仍 `DenyAllVerifier`。
3. 遥测推送：`SessionOutbox` + `telemetry-tick`：`Fanout::ready` → 序列化 → 出站；成功才 `mark_sent`。
4. `gw-net`：tokio 多线程 accept + 每连接 task（自研 WS 帧）；`tokio-tungstenite` 可选替换仍待做。
5. 隧道：`tunnel_bind` 本地明文语义入口；`tunnel` 出站 mTLS + 下行 JSON 经同一 `dispatch_frame`/`SessionHandler`（I2）；出站遥测 outbox 已挂接。

## Linux 环境验收命令

```bash
cargo build --workspace
cargo test --workspace
cargo run --bin ros-gateway -- --config config/dev.json --dev-mock &
python3 tests/mock_executor.py        # 期望 12 项全 PASS
cargo run --bin ros-gateway -- --config config/gateway.json --check-config
```

ROS 2 侧（P1）：

```bash
# 标准接口 smoke 包（无需仓库自定义 rosidl 消息包）
colcon build --packages-select rcl_smoke
```
