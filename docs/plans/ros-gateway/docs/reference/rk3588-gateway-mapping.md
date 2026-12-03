# RK3588 ↔ ros_gateway 映射与冲突策略

> **状态**：维护中。适用于网关开发、真机联调和回归验证。
> **配置**：`ros_profile=rk3588`（见 [Humble 示例配置](../../config/p1-rclrs-humble.json)）。
>
> ros_web 上游 ROS2 接口以[唯一接口契约](https://gitea.xiaosu.org.cn/xiaosu-robot/ros_gateway/src/branch/main/docs/reference/ros-web/ros2-interface-contract.md)为准；本页只记录网关适配与对外策略。

## 原则

- 客户端仍使用网关 rosbridge 子集（租约、`/cmd_vel_limited`、白名单 subscribe/call_service）。
- 所有 profile 均使用标准 `/cmd_vel/manual` (`geometry_msgs/msg/Twist`)；RK3588 仅额外启用设备原生遥测与服务映射。
- 租约/代次/500ms deadline 只在网关内生效。

## 运动

| 网关侧 | 真机侧 |
| --- | --- |
| `publish /cmd_vel_limited`（持租约） | `geometry_msgs/Twist` → `/cmd_vel/manual` |
| 租约 acquire | `call /cmd_vel/set_manual_mode {data:true}` |
| 租约 release / 断开 | 零速 + `set_manual_mode false` + 尽力 `/stop` |
| `call /cmd_vel/zero` | 同上零速路径 |

### 与本地手柄冲突

- 本地 `joy_teleop` → `/cmd_vel/auto`；`path_follow` → `/cmd_vel`。
- **远程持租约期间**：网关切手动模式，远程 `/cmd_vel/manual` 优先。
- 不向 `/joy` 注入伪造摇杆。
- 联调矩阵必须覆盖：本地摇杆活动时远程 acquire → 停车/切手动 → 远程运动 → release。

## 遥测（对外可订阅）

> 迁移进度：新增 `/zsibot/speed_level` 与 `/zsibot/motor_temperature`，均返回 `data` 和 `age_ms`（距离最近真实样本的单调时钟毫秒数）；未收到样本时不推送。温度数组仅接受 1–64 个有限数值，无效样本清除缓存。当前尚待 Humble 构建和现场验证。
>
> 为收敛到 ros_web 控制范围，`/zsibot/imu`、`/zsibot/imu_raw`、`/ultrasonic/a22`、`/state`、`/alarm/manual_switch`、`/nav_status`、`/navigation/move/switch` 已移出公开订阅与能力清单。下表中这些条目仅说明现存内部适配，不能用于外部订阅。内部适配后续按依赖清理，设备 ROS 图保留原样。

| 客户端话题 | 来源 | 状态 |
| --- | --- | --- |
| `/battery_state` | 由 `/zsibot/battery_power` 合成 percentage | ✅ |
| `/zsibot/battery_power`、`/zsibot/battery_info_json`、`/zsibot/stand_status`、`/zsibot/connection_status` | snapshot 缓存推送 | ✅ |
| `/navigation/charge/status` | 回充状态；**已接入运动联锁**：命中充电语义时外部运动返回 `interlock` | ✅ 闸门 |
| `/cmd_vel/manual_mode`、`/alarm_docking/state` | 手柄接管 / 告警物理开关；仅推送，**不做闸门**（原因见下） | ✅ 观测 |
| `/nav_status`、`/navigation/move/status`、`/navigation/mission/status`、`/navigation/move/switch`、`/alarm/report`、`/voice/tts_text` | 最近一次字符串 | ✅ |
| `/ultrasonic/a22` | 最近一次测距 `{"range_m":f64}`（`sensor_msgs/Range`，实测 1.149 m） | ✅ |
| `/zsibot/odom` | 位姿摘要 `{"x","y","yaw"}`（不转发完整 Odometry） | ✅ |
| `/joint_states` | 只报关节数 `{"count":n}`，不转发整段数组 | ✅ 摘要 |
| `/zsibot/ctrl_mode`、`/zsibot/speed_level_status`、`/zsibot/version`、`/alarm/manual_switch` | 标量透传 `{"data":...}`；`/zsibot/version` 为 latched，订阅用 TransientLocal | ✅ |
| `/zsibot/imu` | **摘要**：`{"roll_deg","pitch_deg","yaw_deg","gyro_z"}`，四元数在网关内转 ZYX 欧拉角 | ✅ |
| `/zsibot/imu_raw` | **原样**：网关虚拟话题，字段与 `sensor_msgs/msg/Imu` 对齐（`orientation`/`angular_velocity`/`linear_acceleration`）；不额外订阅 ROS 话题，只是换一种渲染 | ✅ |
| `/localization` | 只报健康位 `{"ok":bool}`，不转发里程计内容 | ✅ 摘要 |
| `/cur_goal` | 目标点摘要 `{"x","y"}`（`geometry_msgs/PoseStamped`） | ✅ |
| `/global_path` | 只报点数 `{"points":n}`；完整 Path 可能是上千点，不进 fan-out | ✅ 摘要 |
| `/state` | 按键 GPIO 位图 `{"mask":n}`。厂商源码约定 `data=[raw_levels]`，bit i 对应 pin i+1（0b0011 = pin1/2 松开） | ✅ |
| `/events` | **不接入**：它是按键边沿事件（`[pin, pressed]`），而网关是快照式推送，会把"最后一次事件"每 50 ms 重推，语义上变成"一直按着" | ⛔ 不适用 |

> IMU 提供两种形态：带宽敏感用 `/zsibot/imu`（摘要，4 个数值），需要完整姿态用
> `/zsibot/imu_raw`（原样，9 个数值 + 四元数）。两者共用同一个 ROS 订阅，
> 差别只在渲染，客户端按需订阅即可，不必担心"选错就收不到"。

> 历史版本的本表把上述 8 个话题写成"原名透传（snapshot 缓存推送）"，但网关从未订阅它们，
> 实际只会推一帧 `{"available":true}` 然后静默。该"假可用"行为已移除：
> 宁可明确 `not_found`，也不让客户端误以为链路正常。

网关仲裁模式、租约与 generation 仅存在于网关内部状态和 WS 控制面，不作为 ROS topic 发布。

点云、YOLO 默认不进 LAN 白名单。

### 联锁语义与边界（2026-11-29 对真机核验）

**充电闸门**：`charge_interlock`（默认 `true`）。`/navigation/charge/status` 为
`std_msgs/String`，取值语义直接取自厂商节点源码：

| 位置 | 判定 |
| --- | --- |
| `jtool_button_cpp/src/button_node.cpp:680,876` | `charge_status_ == "idle"` 才允许导航重启；其余非 idle 只记日志 |
| `ultrasonic/src/ultrasonic_node.cpp:190` | `ultrasonic_enabled = charge_status_ == "idle"` |

因此网关采用**同一语义**：去空白后等于 `idle`（大小写不敏感）→ 放行；
**已上报且非 `idle` → 返回 `interlock`**（fail-closed）；从未收到值 → 放行。

> ⚠ 实测该话题**有 5 个订阅者、0 个发布者**（`ros2 topic echo` 12 s 无数据）。
> 把"无数据"当作不安全会让本机型永远无法通过网关运动，故仅对"已上报的非 idle
> 值"拦截。**充电时发布者是否上报，必须在真机充电状态下复核**：
> ```bash
> ros2 topic info /navigation/charge/status   # 期望 Publisher count ≥ 1
> ros2 topic echo /navigation/charge/status   # 期望 charging
> ```
> 若充电时仍无数据，本联锁不会触发——这是当前已知缺口，不能替代硬件侧联锁。

**`/cmd_vel/manual_mode` 不做闸门**：网关领取租约时会自己调
`/cmd_vel/set_manual_mode true`，因此 `true` 恰恰是"网关正常控制"的表现；
拿它当闸门会把所有合法运动挡掉。

**`/alarm_docking/state` 不做闸门**：物理开关与运动许可的关系未经真机确认。

## 导航任务写路径

| 网关侧 publish | 真机侧 |
| --- | --- |
| `/navigation/mission/request` | `std_msgs/String`（`data` 或整段 JSON） |
| `/navigation/move/web` | `std_msgs/String`（走 `move_arbiter`） |
| `/initialpose` | `geometry_msgs/PoseWithCovarianceStamped`（宽松解析 pose） |

任务控制服务：`/navigation/mission/{pause,resume,cancel}`（Trigger）。充电与 announce 仅隧道。

不直接写 `/navigation/move/ultrasonic|voice`；不伪造 `/joy` / `/state` 按键事件。

## 服务分级

**LAN `b_online`（需 motion 相关 scope）**  
`/stand_up` `/lie_down` `/stop` `/zsibot/speed/*` `/navigation/mission/{pause,resume,cancel}` `/path_follow/*` `/alarm_docking/set_mute` `/voice/wake|end_session` + 租约服务 + 上表导航写话题。

**仅隧道**  
`/connect` `/disconnect` `/zsibot/set_control_channel` 技能 Trigger、充电、`/voice/force_wake|reload`、`/control/mode`、网络与 revoke。

## Profile 切换

| `ros_profile` | 运动出口 | 电量 |
| --- | --- | --- |
| `spike` | `/cmd_vel/manual` (`geometry_msgs/msg/Twist`) | `/battery_state` |
| `rk3588` | `/cmd_vel/manual` | `/zsibot/battery_power` |

## 真机回归清单

1. Humble 二进制：`--features humble`，配置 `ros_distro=humble` `ros_profile=rk3588`，`ROS_DOMAIN_ID=0`，`rmw_cyclonedds_cpp`
2. 鉴权后 subscribe：`/battery_state`、`/zsibot/stand_status`、`/nav_status`、`/navigation/mission/status`
3. acquire 租约 → `ros2 topic echo /cmd_vel/manual` 有 Twist；release/断开见零速 + `set_manual_mode false`
4. LAN 调用 `/jump` → deny；隧道 Server 可调（SHARED）
5. `/navigation/mission/pause` → 真机 status 变化；`publish /navigation/move/web` 有 String
6. `/initialpose` publish 后定位侧有可见效果（或至少无网关拒绝）
7. 本地手柄 + 远程租约：无持续抢写失控
8. 遥测节流生效；点云/YOLO 不在 LAN 白名单

```bash
# 示例部署（RK3588）
source /opt/ros/humble/setup.bash
# 以及本机 ros2_rust 标准接口工作区
cargo build -p gw-bin --features humble --release
./target/release/ros-gateway --config config/p1-rclrs-humble.json
```
