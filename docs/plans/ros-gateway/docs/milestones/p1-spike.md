# P1 探针：标准 ROS 2 接口 + `rclrs` 最小闭环

> **状态**：里程碑验证计划。适用于执行 ROS 2 集成验证的开发和测试人员。

本探针验证 `rclrs` 在 Jazzy/Humble 下使用发行版标准接口的集成能力。项目禁止创建或依赖自定义 ROS `.msg` / `.srv` / `.action`。

相关设计见[机载网关架构](../architecture/ros2-rust-gateway-architecture.md)第 12、17、18 节。历史结果见[P1 探针报告](p1-spike-report.md)。

## 出口判据

全满足才算通过：

1. `rcl_smoke` 仅依赖发行版标准包，发布零速 `/cmd_vel/manual` (`geometry_msgs/msg/Twist`) 并订阅 `/battery_state` (`sensor_msgs/msg/BatteryState`)。
2. `gw-ros` 在 `--features jazzy` 或 `humble` 下可在对应发行版工作区内编译（`rclrs` 别名 ≡ jazzy）。
3. 启动时对本端 Twist publisher 做类型/QoS 自检；电池 publisher 若已出现则校验类型/QoS，不存在时告警并允许后续上线。
4. 默认 workspace（无 ROS、无 `rclrs` feature）`cargo test --workspace --locked` 仍全绿。

## 失败判据（任一即停）

- 发行版标准 ROS 接口与 `rclrs` 的集成不可用或 ABI 不兼容。
- 目标镜像/CPU 上 `rclrs = "=0.8.0"` ABI 链不通。
- 控制链路额外延迟明显无法接受（记录实测，对照架构 §5.2 的量级预期）。

## 任务清单

### Phase A — ROS 发行版环境

| ID | 任务 | 状态 |
| --- | --- | --- |
| A1 | Jazzy 探针镜像 / 本机容器：`deploy/docker/Dockerfile.ros` | 骨架已落；已实测 `ros:jazzy-ros-base` |
| A2 | 使用 ROS 发行版自带标准消息包，不创建本地接口包 | 当前规范 |
| A4 | 锁定工具链记录：Rust 1.85、`rclrs=0.8.0`、目标 arch | **修正**：Jazzy 探针需 **rustc stable≥1.100**（1.85 被依赖拒绝）；`rclrs=0.8.0` + amd64 已确认 |

### Phase B — `gw-ros` 最小闭环

| ID | 任务 | 状态 |
| --- | --- | --- |
| B1 | `gw-ros` feature `jazzy`/`humble`（互斥；`rclrs`≡jazzy）；默认仍 `MockRos` | **已落** |
| B2 | `interfaces.rs`：话题/服务名、类型字符串、QoS 意图 | 已落 |
| B3 | `rcl/`：`RclRos` 占位 → 真实 publish/subscribe/spin | **通过**（`RclRos` + `examples/rcl_bridge_smoke`） |
| B4 | 独立 spin 线程 + 快照互斥（探针可简） | **通过**（`gw-ros-spin` 线程 + `Mutex` 快照） |
| B5 | graph/QoS 自检（Twist + battery） | **已落**：按 QosIntent 建 pub/sub；graph 校验本端类型/QoS；battery 远端有则校类型/兼容 QoS |
| B6 | `ros2 topic echo/pub` 对打验收命令 | 标准 Twist 版待重跑（`scripts/run_p1_b6_pair.sh`） |

### Phase C — 挂上网关（推荐）

| ID | 任务 | 状态 |
| --- | --- | --- |
| C1 | `gw-bin` 配置/`--ros` 选用 `RclRos` | **已落**（`ros_backend` + `--ros`；需 `--features jazzy|humble`；可选 `ros_distro`） |
| C2 | 鉴权→租约→publish 后 DDS 上可见标准 `Twist` | 需按当前接口重跑验证 |
| C3 | 断开后 ROS 侧可见有限零速 Twist | 需按当前接口重跑验证 |
| C4 | 更新[探针报告](p1-spike-report.md) 并决策 P1 下一项 | 历史结论已记录；标准接口版结果待更新 |

## 探针不做

真实验签、tokio 全量改造、隧道、完整遥测 fan-out、rosapi 全集、各 crate 大规模目录美化。

## 建议验收命令（发行版容器）

```bash
# 标准接口 Phase B 一键（默认 Jazzy；见 scripts/run_p1_spike_phase_b.sh）
docker run --rm -v "${PWD}:/repo" -w /repo -e RUSTUP_TOOLCHAIN=stable \
  ros:jazzy-ros-base bash scripts/run_p1_spike_phase_b.sh

# Humble（独立 volume，勿与 Jazzy 混用）
docker run --rm -v "${PWD}:/repo" -v ros-gateway-p1-ws-humble:/tmp/p1_ws -w /repo \
  -e RUSTUP_TOOLCHAIN=stable -e WS=/tmp/p1_ws \
  ros:humble-ros-base bash scripts/run_p1_spike_phase_b_humble.sh

# B6 对打（工作区已热；ROS_DISTRO 与镜像一致）
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable -e ROS_DOMAIN_ID=42 -e ROS_DISTRO=jazzy \
  ros:jazzy-ros-base bash scripts/run_p1_b6_pair.sh

# C2/C3：gw-bin --features <distro> + WS 鉴权租约 + echo
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable -e ROS_DOMAIN_ID=42 -e ROS_DISTRO=jazzy \
  ros:jazzy-ros-base bash scripts/run_p1_c2_c3.sh

# 默认路径（无 ROS feature）仍应通过
cargo test --workspace --locked
```

## 目录目标（本仓库已起骨架）

```text
crates/gw-ros/src/
  lib.rs           # RosBridge re-export
  types.rs
  mock.rs
  interfaces.rs
  rcl/             # feature = "jazzy" | "humble"（rclrs≡jazzy）
    mod.rs
spike/rcl_smoke/   # Phase B 冒烟（ament_cargo）；不进根 workspace
scripts/run_p1_spike_phase_b.sh
deploy/docker/Dockerfile.ros
docs/milestones/p1-spike.md
docs/milestones/p1-spike-report.md
```

标准接口版完成 B6/C2/C3 重跑后，更新探针报告；出站 mTLS + 下行复用已接。

平台模拟联调：

```bash
python tests/platform_tunnel_mock.py gen-certs --out .spike-out/tunnel-certs
python tests/platform_tunnel_mock.py serve --certs .spike-out/tunnel-certs --scenario smoke --once
# 另开终端：
cargo run -p gw-bin -- --config config/p1-tunnel-mock.json --dev-mock
```
