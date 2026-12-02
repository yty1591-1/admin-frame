# P1 探针报告

> 历史记录：以下为自定义接口版本探针结果，不代表当前标准接口代码状态。当前 `geometry_msgs/msg/Twist` 版本的 ROS 发行版集成需重新执行 `scripts/run_p1_spike_phase_b.sh` 与 C2/C3 验收。
> 历史日期：2026-11-26
> 环境：`ros:jazzy-ros-base`（Docker，amd64） / Ubuntu noble / ROS 2 Jazzy / rustc stable

## 结论

- [x] 历史通过：真实验签（`JwtVerifier`）已落地；配置 `jwks_path` 即可启用
- [ ] 当前标准接口版 C++ shim 评估
- [x] 历史阶段性结果：自定义接口包曾成功构建；当前工程已删除该包并禁止自定义 ROS 接口
- [ ] 当前阶段性验证：标准 `geometry_msgs/Twist` + `sensor_msgs/BatteryState` 冒烟
- [x] 阶段性通过：接线迁入 `RclRos`（`crates/gw-ros/src/rcl/mod.rs`）（publish / battery 订阅 / spin 线程）

一句话结论：纯 Rust / `rclrs` 路径在 Jazzy 上可落地；B6/C2/C3 对打全绿；`JwtVerifier` 与 `gw-bin --ros` 已接线；**暂不启动 C++ shim**。

## 出口判据核对

| 判据 | 结果 | 证据 |
| --- | --- | --- |
| 标准 ROS smoke colcon 构建 | **待重跑** | 当前 `rcl_smoke` 使用发行版标准接口 |
| gw-ros `--features rclrs` 编译（真实 rclrs） | **历史通过，当前待重跑** | 标准消息依赖已替换 |
| Twist 发布 | **历史结果不适用** | 当前需验证 `/cmd_vel/manual` 的 `geometry_msgs/msg/Twist` |
| 零速发布 | **历史通过，当前待重跑** | 标准 Twist example 已改写 |
| battery_state 订阅/快照 | **历史通过，当前待重跑** | 需重新执行 B6 |
| QoS/类型自检 fail-fast | **历史通过，当前待重跑** | ROS 集成尚未在本轮验证 |
| B6 echo/pub 对打 | **当前待重跑** | 使用标准 `geometry_msgs/msg/Twist` |
| 默认 workspace 测试 | **未能运行** | Windows 主机缺少 `link.exe` |

## 历史实测数据（自定义接口版本，仅供溯源）

以下表格记录历史探针，不可作为当前标准接口版的通过证据。

| 项 | 值 |
| --- | --- |
| 镜像 | `ros:jazzy-ros-base`（建议固化 `deploy/docker/Dockerfile.ros` → `ros-gateway:p1-spike`） |
| 工具链 | `RUSTUP_TOOLCHAIN=stable`（1.85 不够） |
| rclrs | 0.8.0（install path patch） |
| rosidl_runtime_rs | 0.7.0；生成物需 `0.6`→`0.7` sed |
| `rcl_smoke` 历史自定义接口版 | `COLCON_RC=0` / `RUN_RC=0`（仅历史结果） |
| `gw-ros` 历史自定义接口版 | `GW_ROS_CHECK_RC=0` / `GW_ROS_RUN_RC=0`（不代表当前标准接口版） |
| 脚本 | `run_p1_spike_phase_b.sh`、`run_p1_spike_gw_ros.sh`、`run_p1_b6_pair.sh`、`run_p1_c2_c3.sh` |
| B6 | 历史结果：generation 1..5、零速 generation 0、battery≈80；当前标准 Twist 版待重跑 |

## 复现命令

```bash
docker volume create ros-gateway-p1-ws
# 首次（构建 ros2_rust 工作区 + rcl_smoke）：
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable ros:jazzy-ros-base bash scripts/run_p1_spike_phase_b.sh
# 仅校验 RclRos（工作区已热）：
docker run --rm -v ros-gateway-p1-ws:/tmp/p1_ws -v "${PWD}:/repo" -w /repo \
  -e RUSTUP_TOOLCHAIN=stable ros:jazzy-ros-base bash scripts/run_p1_spike_gw_ros.sh
```

## 阻塞与风险（运维笔记）

1. colcon 可能冲掉 `.cargo/config.toml` → 校验前必须重写全量消息 crate patch（脚本已做）。
2. 生成器仍写 `rosidl_runtime_rs = "0.6"` → 构建前 sed 为 `0.7`。
3. 仓库 `rust-toolchain.toml` 仍为 1.85；ROS 容器强制 `RUSTUP_TOOLCHAIN=stable`。
4. 宿主机 apt/镜像源偶发 502 时，优先用已安装 clang 的探针镜像，避免每次裸 `ros:jazzy-ros-base` 拉包。

## 决策与下一步

- **当前决策**：继续纯 Rust；标准接口版 `RclRos` 需要按上方命令重新验证后，方可作为当前验收结论。
- **已接**：`JwtVerifier`；`RclRos`；遥测出站；tokio 会话；双入口；graph/QoS 自检。
- **历史已通过**：自定义接口版本 B6 / C2 / C3（Docker Jazzy）；标准接口版本待重新执行验证。
- **已接**：平台 mTLS 出站 + 下行帧复用（`process_tunnel_line` → `dispatch_frame`，Entry::Tunnel/Server）。
- **联调工具**：`tests/platform_tunnel_mock.py`（`gen-certs` / `serve --scenario smoke|interactive`）+ `config/p1-tunnel-mock.json`。
- **下一步（P1）**：与真实平台契约对齐；按需固化 `deploy/docker/Dockerfile.ros`。
