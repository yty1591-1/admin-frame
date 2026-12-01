# RK3588 机器人 ROS 2 能力清单

> **状态**：采集快照。适用于核对指定环境下的 ROS 图。网关转发范围见 [RK3588 网关映射](rk3588-gateway-mapping.md)。
>
> 采集主机：`172.16.120.171`（hostname `RK3588`，用户 `ubuntu`）  
> 发行版：**ROS 2 Humble** · `ROS_DOMAIN_ID=0` · `RMW=rmw_cyclonedds_cpp`  
> 采集时间：2026-11-26  
> **已排除**：`rosbridge_server` / `rosapi` / `ros_bridge` 及其话题与服务（本仓库网关不依赖 9090/9091）。

本清单仅描述 DDS 图上可见的原生 ROS 2 能力，供 `ros_gateway`（Humble）对接参考。

---

## 1. 环境与工作区

| 项 | 值 |
| --- | --- |
| 平台 | Linux RK3588 · aarch64 · 内核 6.1.118 |
| 网络 | `wlan0=172.16.120.171` · `eth0=192.168.168.100` 等 |
| 系统 ROS | `/opt/ros/humble` |
| 工作区 | `/home/ubuntu/ros2_ws` |
| 工作区包 | `alarm_report` · `joy_teleop` · `jtool_button_cpp` · `ultrasonic` |
| Action | **无** |

运行中可见的业务 launch（节选）：`jtool_button_cpp/all.launch.py`，以及手柄/超声/告警等相关节点。

---

## 2. 节点总表（13，已去 rosbridge）

| 节点 | 职责（据图与命名） |
| --- | --- |
| `/zsibot_control_node` | 本体连接、运动执行、技能服务、电池/IMU/里程计等状态 |
| `/path_follow` | 路径跟随，输出合成 `/cmd_vel`，导航状态与速度档 |
| `/move_arbiter_node` | 多源运动请求仲裁 → `/nav/move_command`、`/navigation/move/status` |
| `/mission_manager_node` | 任务生命周期、全局路径/目标、策略请求与充电协作 |
| `/strategy_selector_node` | 策略选择：`request` → `result` |
| `/pose_memory_node` | 初始位姿记忆 / `/initialpose` |
| `/joy_node` | 手柄原始 `/joy` |
| `/joy_teleop_node` | 手柄遥控 → `/cmd_vel/auto`，手动模式与跟速 |
| `/jtool_button_node` | 实体按键、告警对接、事件/状态、语音触发 |
| `/jtool_nav_toggle_node` | 导航开关 → `/navigation/move/switch` |
| `/ultrasonic_node` | 超声测距与超声侧运动建议 |
| `/alarm_report_node` | 告警上报与 TTS 提示 |
| `/voice_pipeline_ros_node` | 语音唤醒/会话、任务请求与语音侧运动建议 |

> 说明：图上还有部分话题（如点云、YOLO、充电状态等）**当前 13 个节点未声明为发布方**，可能来自未列入 `ros2 node list` 的进程或外部节点；见 §4「未归属话题」。

---

## 3. 按节点能力明细

下列均省略各节点通用参数服务：

- `…/describe_parameters` · `…/get_parameter_types` · `…/get_parameters`
- `…/list_parameters` · `…/set_parameters` · `…/set_parameters_atomically`

以及基础设施话题 `/parameter_events`、`/rosout`（除非特别说明）。

### 3.1 `/zsibot_control_node`

**订阅**

| 话题 | 类型 |
| --- | --- |
| `/cmd_vel` | `geometry_msgs/msg/Twist` |
| `/cmd_vel/auto` | `geometry_msgs/msg/Twist` |
| `/cmd_vel/manual` | `geometry_msgs/msg/Twist` |
| `/nav/move_command` | `std_msgs/msg/String` |
| `/nav_status` | `std_msgs/msg/String` |
| `/navigation/charge/status` | `std_msgs/msg/String` |
| `/navigation/move/status` | `std_msgs/msg/String` |
| `/zsibot/attitude_cmd` | `geometry_msgs/msg/Twist` |
| `/zsibot/crawl_cmd` | `geometry_msgs/msg/Twist` |
| `/zsibot/two_leg_stand_cmd` | `geometry_msgs/msg/Twist` |

**发布**

| 话题 | 类型 |
| --- | --- |
| `/cmd_vel/manual_mode` | `std_msgs/msg/Bool` |
| `/joint_states` | `sensor_msgs/msg/JointState` |
| `/zsibot/battery_info_json` | `std_msgs/msg/String` |
| `/zsibot/battery_power` | `std_msgs/msg/UInt32` |
| `/zsibot/connection_status` | `std_msgs/msg/Bool` |
| `/zsibot/control_channel` | `std_msgs/msg/String` |
| `/zsibot/ctrl_mode` | `std_msgs/msg/UInt32` |
| `/zsibot/function_mode` | `std_msgs/msg/UInt32` |
| `/zsibot/imu` | `sensor_msgs/msg/Imu` |
| `/zsibot/motor_temperature` | `std_msgs/msg/Float32MultiArray` |
| `/zsibot/odom` | `nav_msgs/msg/Odometry` |
| `/zsibot/sdk_version` | `std_msgs/msg/String` |
| `/zsibot/speed_level` | `std_msgs/msg/UInt32` |
| `/zsibot/speed_level_status` | `std_msgs/msg/String` |
| `/zsibot/stand_status` | `std_msgs/msg/Bool` |
| `/zsibot/version` | `std_msgs/msg/String` |
| `/zsibot/wifi_ssid` | `std_msgs/msg/String` |

**业务服务（Server）**

| 服务 | 类型 | 语义 |
| --- | --- | --- |
| `/connect` | `std_srvs/srv/Trigger` | 连接本体 |
| `/disconnect` | `std_srvs/srv/Trigger` | 断开 |
| `/zsibot/set_control_channel` | `std_srvs/srv/SetBool` | 控制通道 |
| `/cmd_vel/set_manual_mode` | `std_srvs/srv/SetBool` | 手动模式 |
| `/stand_up` | `std_srvs/srv/Trigger` | 起立 |
| `/lie_down` | `std_srvs/srv/Trigger` | 趴下 |
| `/stop` | `std_srvs/srv/Trigger` | 停止 |
| `/lock` | `std_srvs/srv/Trigger` | 锁定 |
| `/passive` | `std_srvs/srv/Trigger` | 被动 |
| `/jump` | `std_srvs/srv/Trigger` | 跳跃 |
| `/front_jump` | `std_srvs/srv/Trigger` | 前跳 |
| `/backflip` | `std_srvs/srv/Trigger` | 后空翻 |
| `/crawl_enter` / `/crawl_exit` | `std_srvs/srv/Trigger` | 进入/退出爬行 |
| `/cancel_two_leg_stand` | `std_srvs/srv/Trigger` | 取消双腿站立 |
| `/look_up` | `std_srvs/srv/Trigger` | 抬头 |
| `/shake_hand` | `std_srvs/srv/Trigger` | 握手 |
| `/push_up` | `std_srvs/srv/Trigger` | 俯卧撑 |
| `/zsibot/speed/low` | `std_srvs/srv/Trigger` | 低速档 |
| `/zsibot/speed/medium` | `std_srvs/srv/Trigger` | 中速档 |
| `/zsibot/speed/high` | `std_srvs/srv/Trigger` | 高速档 |

---

### 3.2 `/path_follow`

**订阅**：`/Odometry`、`/cmd_vel/auto`、`/global_path`、`/local_path`、`/joy`、`/local_planner/mapless_mode`、`/localization`、`/navigation/nav_context`、`/speed`、`/stop`、`/zsibot/ctrl_mode`

**发布**：`/cmd_vel`、`/nav_status`、`/voice/tts_text`

**业务服务**：`/path_follow/slow_mode`（`SetBool`）、`/path_follow/speed_up`、`/path_follow/speed_down`（`Trigger`）

**客户端**：调用 `/lock`、`/stand_up`

---

### 3.3 `/move_arbiter_node`

**订阅**：`/navigation/move/{mission,perception,switch,ultrasonic,voice,web}`

**发布**：`/nav/move_command`、`/navigation/move/status`

---

### 3.4 `/mission_manager_node`

**订阅**：`/local_planner/mapless_mode`、`/localization`、`/nav_status`、`/navigation/charge/status`、`/navigation/mission/request`、`/navigation/move/{perception,status}`、`/navigation/strategy/result`、`/zsibot/battery_power`

**发布**：`/cur_goal`、`/global_path`、`/navigation/mission/planned_path`、`/navigation/mission/status`、`/navigation/move/mission`、`/navigation/nav_context`、`/navigation/strategy/request`、`/voice/tts_text`

**业务服务**：

| 服务 | 类型 |
| --- | --- |
| `/navigation/mission/cancel` | `std_srvs/srv/Trigger` |
| `/navigation/mission/pause` | `std_srvs/srv/Trigger` |
| `/navigation/mission/resume` | `std_srvs/srv/Trigger` |
| `/navigation/mission/announce_stop_sources` | `std_srvs/srv/Trigger` |

**客户端**：`/global_planner/make_plan`、`/navigation/charge/{start,cancel,exit}`

---

### 3.5 `/strategy_selector_node`

**订阅**：`/localization`、`/navigation/strategy/request`  
**发布**：`/navigation/strategy/result`

---

### 3.6 `/pose_memory_node`

**订阅/发布**：`/initialpose`（`geometry_msgs/msg/PoseWithCovarianceStamped`）、`/localization`、`/voice/tts_text`

---

### 3.7 `/joy_node`

**订阅**：`/joy/set_feedback`  
**发布**：`/joy`

---

### 3.8 `/joy_teleop_node`

**订阅**：`/cmd_vel/manual_mode`  
**发布**：`/cmd_vel/auto`、`/voice/tts_text`  
**业务服务**：`/joy_teleop_node/set_manual_mode`（`SetBool`）  
**客户端**：`/path_follow/speed_up`、`/path_follow/speed_down`

---

### 3.9 `/jtool_button_node`

**订阅**：`/cmd_vel`、`/cmd_vel/auto`、`/cmd_vel/manual`、`/navigation/charge/status`

**发布**：`/alarm/manual_switch`、`/alarm_docking/state`、`/events`、`/state`、`/voice/tts_text`

**业务服务**：`/alarm_docking/set_button_enabled`、`/alarm_docking/set_mute`（`SetBool`）

**客户端**：`/navigation/charge/exit`、`/path_follow/slow_mode`、`/voice/wake`、`/voice/end_session`

---

### 3.10 `/jtool_nav_toggle_node`

**订阅**：`/events`、`/state`、`/navigation/charge/status`  
**发布**：`/navigation/move/switch`、`/voice/tts_text`

---

### 3.11 `/ultrasonic_node`

**订阅**：`/cmd_vel`、`/cmd_vel/auto`、`/cmd_vel/manual`、`/navigation/charge/status`  
**发布**：`/ultrasonic/a22`（`sensor_msgs/msg/Range`）、`/navigation/move/ultrasonic`、`/voice/tts_text`

---

### 3.12 `/alarm_report_node`

**订阅**：`/alarm/manual_switch`、`/localization`  
**发布**：`/alarm/report`、`/voice/tts_text`

---

### 3.13 `/voice_pipeline_ros_node`

**订阅**：`/localization`、`/navigation/mission/status`、`/state`、`/voice/tts_text`、`/zsibot/stand_status`

**发布**：`/navigation/florence`、`/navigation/mission/request`、`/navigation/move/voice`、`/speed`

**业务服务**：`/voice/wake`、`/voice/force_wake`、`/voice/end_session`、`/voice/reload`（均为 `Trigger`）

---

## 4. 话题总表（已去 rosbridge）

共 **65** 条（含 `/parameter_events`、`/rosout`）。

### 4.1 运动与模式

| 话题 | 类型 |
| --- | --- |
| `/cmd_vel` | `geometry_msgs/msg/Twist` |
| `/cmd_vel/auto` | `geometry_msgs/msg/Twist` |
| `/cmd_vel/manual` | `geometry_msgs/msg/Twist` |
| `/cmd_vel/manual_mode` | `std_msgs/msg/Bool` |
| `/speed` | `std_msgs/msg/Float32` |
| `/stop` | `std_msgs/msg/Int8` |
| `/nav/move_command` | `std_msgs/msg/String` |
| `/zsibot/attitude_cmd` | `geometry_msgs/msg/Twist` |
| `/zsibot/crawl_cmd` | `geometry_msgs/msg/Twist` |
| `/zsibot/two_leg_stand_cmd` | `geometry_msgs/msg/Twist` |

### 4.2 定位 / 路径 / 导航状态

| 话题 | 类型 |
| --- | --- |
| `/localization` | `nav_msgs/msg/Odometry` |
| `/Odometry` | `nav_msgs/msg/Odometry` |
| `/zsibot/odom` | `nav_msgs/msg/Odometry` |
| `/initialpose` | `geometry_msgs/msg/PoseWithCovarianceStamped` |
| `/cur_goal` | `geometry_msgs/msg/PoseStamped` |
| `/way_point` | `geometry_msgs/msg/PoseStamped` |
| `/global_path` | `nav_msgs/msg/Path` |
| `/global_path_smoothed` | `nav_msgs/msg/Path` |
| `/local_path` | `nav_msgs/msg/Path` |
| `/local_planner/mapless_mode` | `std_msgs/msg/Bool` |
| `/nav_status` | `std_msgs/msg/String` |
| `/navigation/mission/request` | `std_msgs/msg/String` |
| `/navigation/mission/status` | `std_msgs/msg/String` |
| `/navigation/mission/planned_path` | `nav_msgs/msg/Path` |
| `/navigation/strategy/request` | `std_msgs/msg/String` |
| `/navigation/strategy/result` | `std_msgs/msg/String` |
| `/navigation/nav_context` | `std_msgs/msg/String` |
| `/navigation/move/mission` | `std_msgs/msg/String` |
| `/navigation/move/perception` | `std_msgs/msg/String` |
| `/navigation/move/status` | `std_msgs/msg/String` |
| `/navigation/move/switch` | `std_msgs/msg/String` |
| `/navigation/move/ultrasonic` | `std_msgs/msg/String` |
| `/navigation/move/voice` | `std_msgs/msg/String` |
| `/navigation/move/web` | `std_msgs/msg/String` |
| `/navigation/charge/status` | `std_msgs/msg/String` |
| `/navigation/florence` | `std_msgs/msg/Int8` |

### 4.3 本体状态（`/zsibot/*`）

| 话题 | 类型 |
| --- | --- |
| `/zsibot/imu` | `sensor_msgs/msg/Imu` |
| `/zsibot/battery_power` | `std_msgs/msg/UInt32` |
| `/zsibot/battery_info_json` | `std_msgs/msg/String` |
| `/zsibot/connection_status` | `std_msgs/msg/Bool` |
| `/zsibot/control_channel` | `std_msgs/msg/String` |
| `/zsibot/ctrl_mode` | `std_msgs/msg/UInt32` |
| `/zsibot/function_mode` | `std_msgs/msg/UInt32` |
| `/zsibot/motor_temperature` | `std_msgs/msg/Float32MultiArray` |
| `/zsibot/speed_level` | `std_msgs/msg/UInt32` |
| `/zsibot/speed_level_status` | `std_msgs/msg/String` |
| `/zsibot/stand_status` | `std_msgs/msg/Bool` |
| `/zsibot/sdk_version` | `std_msgs/msg/String` |
| `/zsibot/version` | `std_msgs/msg/String` |
| `/zsibot/wifi_ssid` | `std_msgs/msg/String` |
| `/joint_states` | `sensor_msgs/msg/JointState` |

### 4.4 传感 / 感知 / 人机

| 话题 | 类型 |
| --- | --- |
| `/ultrasonic/a22` | `sensor_msgs/msg/Range` |
| `/cloud_registered` | `sensor_msgs/msg/PointCloud2` |
| `/global_planner_node/grid_map_vis` | `sensor_msgs/msg/PointCloud2` |
| `/yolo/detections` | `std_msgs/msg/String` |
| `/joy` | `sensor_msgs/msg/Joy` |
| `/joy/set_feedback` | `sensor_msgs/msg/JoyFeedback` |
| `/alarm/manual_switch` | `std_msgs/msg/Bool` |
| `/alarm/report` | `std_msgs/msg/String` |
| `/alarm_docking/state` | `std_msgs/msg/Bool` |
| `/events` | `std_msgs/msg/Int8MultiArray` |
| `/state` | `std_msgs/msg/UInt8MultiArray` |
| `/voice/tts_text` | `std_msgs/msg/String` |

### 4.5 未归属话题（图上可见，当前 13 节点未声明发布）

| 话题 | 类型 | 备注 |
| --- | --- | --- |
| `/cloud_registered` | `PointCloud2` | 点云配准/建图侧 |
| `/global_path_smoothed` | `Path` | 平滑全局路径 |
| `/global_planner_node/grid_map_vis` | `PointCloud2` | 规划可视化 |
| `/way_point` | `PoseStamped` | 航点 |
| `/yolo/detections` | `String` | 检测结果 |
| `/Odometry` | `Odometry` | 与 `/localization`、`/zsibot/odom` 并存 |
| `/cmd_vel/manual` | `Twist` | 有订阅方，发布方可能在外部/未列节点 |
| `/navigation/move/perception` | `String` | 感知侧运动建议 |
| `/navigation/move/web` | `String` | Web 侧运动建议 |
| `/navigation/charge/status` | `String` | 充电状态（服务见 §5） |
| `/local_path` | `Path` | 局部路径 |
| `/local_planner/mapless_mode` | `Bool` | 无图模式 |
| `/stop`（话题） | `Int8` | 与同名 Trigger 服务并存 |

---

## 5. 业务服务总表（已去参数服务与 rosbridge）

共 **41** 条。

### 5.1 本体连接与模式

| 服务 | 类型 |
| --- | --- |
| `/connect` | `std_srvs/srv/Trigger` |
| `/disconnect` | `std_srvs/srv/Trigger` |
| `/zsibot/set_control_channel` | `std_srvs/srv/SetBool` |
| `/cmd_vel/set_manual_mode` | `std_srvs/srv/SetBool` |
| `/joy_teleop_node/set_manual_mode` | `std_srvs/srv/SetBool` |

### 5.2 姿态与技能

| 服务 | 类型 |
| --- | --- |
| `/stand_up` | `Trigger` |
| `/lie_down` | `Trigger` |
| `/stop` | `Trigger` |
| `/lock` | `Trigger` |
| `/passive` | `Trigger` |
| `/jump` | `Trigger` |
| `/front_jump` | `Trigger` |
| `/backflip` | `Trigger` |
| `/crawl_enter` | `Trigger` |
| `/crawl_exit` | `Trigger` |
| `/cancel_two_leg_stand` | `Trigger` |
| `/look_up` | `Trigger` |
| `/shake_hand` | `Trigger` |
| `/push_up` | `Trigger` |

### 5.3 速度档 / 跟线速度

| 服务 | 类型 |
| --- | --- |
| `/zsibot/speed/low` | `Trigger` |
| `/zsibot/speed/medium` | `Trigger` |
| `/zsibot/speed/high` | `Trigger` |
| `/path_follow/speed_up` | `Trigger` |
| `/path_follow/speed_down` | `Trigger` |
| `/path_follow/slow_mode` | `SetBool` |

### 5.4 导航任务与充电

| 服务 | 类型 |
| --- | --- |
| `/navigation/mission/cancel` | `Trigger` |
| `/navigation/mission/pause` | `Trigger` |
| `/navigation/mission/resume` | `Trigger` |
| `/navigation/mission/announce_stop_sources` | `Trigger` |
| `/global_planner/make_plan` | `nav_msgs/srv/GetPlan` |
| `/navigation/charge/start` | `Trigger` |
| `/navigation/charge/cancel` | `Trigger` |
| `/navigation/charge/exit` | `Trigger` |
| `/navigation/charge/power_on` | `Trigger` |
| `/navigation/charge/power_off` | `Trigger` |

> `/navigation/charge/*` 与 `/global_planner/make_plan` 在图上作为服务存在；部分由 `mission_manager` / `jtool_button` **调用**，Server 可能在未列入本节的节点中。

### 5.5 告警与语音

| 服务 | 类型 |
| --- | --- |
| `/alarm_docking/set_button_enabled` | `SetBool` |
| `/alarm_docking/set_mute` | `SetBool` |
| `/voice/wake` | `Trigger` |
| `/voice/force_wake` | `Trigger` |
| `/voice/end_session` | `Trigger` |
| `/voice/reload` | `Trigger` |

---

## 6. Action

当前图上 **无 Action Server/Client**。

---

## 7. 对 `ros_gateway` 的对接提示（非契约）

与本仓库 P1 探针约定对照时需注意差异：

| 网关探针约定 | 本机现状 |
| --- | --- |
| `/control/leased_motion`（历史自定义接口） | **未见**；当前网关运动出口统一使用标准 `/cmd_vel/manual` (`geometry_msgs/msg/Twist`)；设备其他入口为 `/cmd_vel*` + `/nav/move_command` + 技能服务 |
| `/battery_state`（`sensor_msgs/BatteryState`） | **未见**；电量为 `/zsibot/battery_power`、`/zsibot/battery_info_json` |
| 租约 / 代次服务 | **未见**对应服务名 |
| Humble feature | 与本机发行版一致，可直接作为 Humble 真机联调对象 |

建议网关侧以 **Humble + 本清单话题/服务白名单** 适配，而不是假设探针话题已在真机存在。

---

## 8. 复采命令

```bash
ssh ubuntu@172.16.120.171
source /opt/ros/humble/setup.bash
source ~/ros2_ws/install/setup.bash
export ROS_DOMAIN_ID=0
export RMW_IMPLEMENTATION=rmw_cyclonedds_cpp

ros2 node list
ros2 topic list -t
ros2 service list -t
ros2 action list -t
# 按节点：
ros2 node info /zsibot_control_node
```

复采后请更新本文「采集时间」与变更章节。
