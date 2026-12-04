# ros_web ROS 2 接口契约

> **状态**：唯一接口事实源，维护中。
> **适用范围**：`ros_web` 当前代码对 ROS 2 图的显式发布、服务调用、订阅与监控；由 `admin-frame` 维护，供 `ros_gateway` 及其他调用方引用。
> **版本基线**：`ManagementInterfaceVersion = v0.1.29.38_20261120`。
> **事实来源**：`xiaosu-robot/ros-web` 前后端源码。设备 ROS 图是否实际提供某接口，仍须现场检查。

本文描述的是 ros_web 的 ROS2 接入面，不是完整设备 ROS 图清单，也不是 `ros_gateway` 对外 WebSocket 协议。除本页外，其他架构、部署、迁移和网关文档应链接本页，不另行维护 ros_web ROS2 话题/服务总表。

## 1. 连接与边界

- ROS2 控制/状态 bridge 默认是 `ws://127.0.0.1:9091`（`--rosbridge-url`）。控制 WebSocket 为 ros_web 自定义 `/api/ros/ws` 协议，不是浏览器直连 ROS2 DDS。
- 点云使用独立连接，默认 `--pointcloud-rosbridge-url ws://127.0.0.1:9090`；默认部署中它通常对应 ROS1 图。实际连接由启动配置决定，不可仅凭 ROS2 模式推断点云 topic 在 ROS2 图中存在。
- 默认 topic、消息类型及 Mission 服务类型定义在 `ros-web/server/internal/config/config.go`；部分名称和类型可由启动参数覆盖。
- 页面/Go 后端经 ROS bridge 执行实时 ROS 操作。地图、路网、任务图、调度、初始位姿持久化、禁行区、OTA、音视频和网络管理等还包含 HTTP、文件、容器或设备侧实现，不应误记为 ROS2 topic/service。
- 机器人可能处于 ROS1 或 ROS2 导航模式。使用 ROS2 接口前应通过导航状态接口确认 `activeMode=ros2`，并检查当前运行图中的 topic/service/type。`targetMode` 仅代表目标模式。

## 2. 控制发布

| Topic | ROS2 类型 | 使用方式 |
|---|---|---|
| `/cmd_vel/manual`、`/cmd_vel/auto` | `geometry_msgs/msg/Twist` | 手动遥控速度；前端按约 20 Hz 持续发布，松手、断开或结束动作时发送零速。有限动作还会在清理阶段重复补零。 |
| `/cur_goal` | `geometry_msgs/msg/PoseStamped` | 直接发布单个地图坐标目标点；这是较低层的单目标方式。 |
| `/navigation/mission/request` | `std_msgs/msg/String` | 提交包含多目标点、播报步骤的 Mission。目标任务、调度和循环任务由后端编排后发到这里。 |
| `/navigation/move/web` | `std_msgs/msg/String` | 向移动仲裁器发送 Web 来源的 `GO` 或 `STOP`。页面读取仲裁状态后控制恢复/停止。 |
| `/nav/move_command` | `std_msgs/msg/String` | 导航层停车通道；安全停车逻辑发布 `STOP`，不通过此 topic 自动发布 `GO`。 |
| `/initialpose` | `geometry_msgs/msg/PoseWithCovarianceStamped` | 修改当前运行中的定位初始位姿；不等同于 HTTP `/api/initial-pose` 的持久化写入。 |
| `/speed` | `std_msgs/msg/Float32` | 发布导航速度目标/限制值。 |
| `/voice/tts_text` | `std_msgs/msg/String` | 发布文本进行语音播报。 |
| `/global_path`（可配置） | `nav_msgs/msg/Path` | 后端轨迹下发使用的默认路径 topic；名称和类型可配置。 |

速度控制和有限动作由 `src/hooks/useRosConnection.ts`、`src/utils/teleop.ts`、`server/internal/motion/motion.go` 实现。导航 Mission 构造、停车与轨迹写入由 `server/internal/server/server.go` 实现。

### Mission 消息约定

`/navigation/mission/request` 外层是 `std_msgs/msg/String`，其 `data` 字段再序列化一层 JSON，例如：

```json
{
  "mission_id": "job-001",
  "steps": [
    {
      "type": "navigate",
      "target": {
        "id": "A",
        "frame_id": "map",
        "position": {"x": 1.2, "y": 0.4, "z": 0.0},
        "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0}
      }
    },
    {"type": "speak", "text": "已到达 A 点"}
  ]
}
```

Mission 替换时 ros_web 先取消已有 Mission，再发布新请求；直接发布 `/cur_goal` 不具有这些任务生命周期语义。

## 3. 服务调用

### 显式使用的 ROS2 服务

| Service | ROS2 类型 | 用途/入口 |
|---|---|---|
| `/cmd_vel/set_manual_mode` | `std_srvs/srv/SetBool` | 手动速度模式。有限动作和遥控流程设置/确认该模式。 |
| `/stand_up`、`/lie_down` | `std_srvs/srv/Trigger` | 起立、趴下；异步动作是否完成以 `/zsibot/stand_status` 反馈为准。 |
| `/connect`、`/disconnect` | `std_srvs/srv/Trigger` | SDK 连接和断开。断开遇到 `confirm_safe_release` 要求时，先走下列确认服务再重试。 |
| `/cyvet/confirm_safe_release` | `std_srvs/srv/SetBool` | SDK 安全释放确认。 |
| `/general_mode`、`/stair_enter` | `std_srvs/srv/Trigger` | 平地/楼梯模式切换。当前模式由 `/zsibot/ctrl_mode` 反馈。 |
| `/zsibot/speed/low`、`/zsibot/speed/medium`、`/zsibot/speed/high` | `std_srvs/srv/Trigger` | SDK 速度档切换；成功响应只说明请求被接受，需再等速度档状态确认。 |
| `/navigation/mission/pause`、`/resume`、`/cancel` | 默认 `std_srvs/srv/Trigger` | Mission 暂停、恢复、取消；服务类型可由启动参数覆盖。 |
| `/navigation/mission/announce_stop_sources` | `std_srvs/srv/Trigger` | 请求播报移动仲裁器当前停车来源。 |
| `/navigation/charge/start`、`/cancel`、`/exit`、`/power_on`、`/power_off` | `std_srvs/srv/Trigger` | 开始/取消回充、退出回充、充电电源开关。HTTP `power-on/off` 映射为 ROS 服务 `power_on/off`。 |
| `/alarm_docking/set_button_enabled` | `std_srvs/srv/SetBool` | 重新启用实体按钮，结束告警/停靠接管。 |
| `/voice/reload` | 默认 `std_srvs/srv/Trigger` | 保存目标点等语音配置后重载语音程序；服务名和类型可配置。 |

上述服务在已知业务路径中的调用位置包括 `src/hooks/useRosConnection.ts`、`src/utils/robotService.ts`、`src/hooks/useAlarmState.ts`、`server/internal/server/charge.go` 与 `server/internal/server/server.go`。

### 通用 ROS bridge 服务调用

`/api/ros/ws` 还转发 ROS bridge `call_service` 请求，并由 ros_web 控制准入进行互斥。现场存在时，调用方可以请求 `/emergency_stop`、`/set_emergency_stop` 等急停服务；**服务名称后缀不能确定实际 ROS 类型**，必须通过 `ros2 service type <service>` 查询后再调用。不能把可转发解释为服务一定存在或 Web UI 一定提供该操作。

## 4. ROS2 订阅

### 前端控制/状态连接

| Topic | ROS2 类型 | 用途 |
|---|---|---|
| `/navigation/mission/planned_path` | `nav_msgs/msg/Path` | 当前 Mission 规划路径。 |
| `/local_path` | `nav_msgs/msg/Path` | 局部规划路径。 |
| `/global_path`、`/global_path_smoothed` | `nav_msgs/msg/Path` | 原始和光滑全局路径。 |
| `/localization` | `nav_msgs/msg/Odometry` | 定位姿态、位姿显示。 |
| `/zsibot/odom` | `nav_msgs/msg/Odometry` | 本体里程计/速度显示。 |
| `/joint_states` | `sensor_msgs/msg/JointState` | 关节位置显示。 |
| `/zsibot/stand_status` | `std_msgs/msg/Bool` | 起立/趴下状态。 |
| `/zsibot/ctrl_mode` | `std_msgs/msg/UInt32` | 本体模式；代码将 5 映射为 general，7 映射为 stair。 |
| `/zsibot/speed_level` | `std_msgs/msg/UInt32` | 当前速度档。 |
| `/zsibot/speed_level_status` | `std_msgs/msg/String` | 档位切换阶段/结果。 |
| `/zsibot/connection_status` | `std_msgs/msg/Bool` | SDK 连接状态。 |
| `/navigation/move/status` | `std_msgs/msg/String` | 仲裁状态和 `stop_sources`；订阅 QoS 为 reliable、transient-local、keep-last depth 1。 |
| `/yolo/detections` | `std_msgs/msg/String` | YOLO 检测结果。 |
| `/alarm/report` | `std_msgs/msg/String` | 告警详情。 |
| `/alarm_docking/state` | `std_msgs/msg/Bool` | 告警/停靠状态；订阅 QoS 为 reliable、transient-local、keep-last depth 1。 |

路径、定位等使用短队列并可按低带宽模式节流。订阅和 QoS 定义见 `src/hooks/useRosConnection.ts`、`src/hooks/useAlarmState.ts`、`src/utils/moveControl.ts`。

### Go 后端后台订阅/监控

| Topic | ROS2 类型 | 后端用途 |
|---|---|---|
| `/zsibot/battery_power` | `std_msgs/msg/UInt32` | 电量状态和 HTTP 状态接口。 |
| `/zsibot/battery_info_json` | `std_msgs/msg/String` | 电池详细信息。 |
| `/zsibot/motor_temperature` | `std_msgs/msg/Float32MultiArray` | 电机温度监控。 |
| `/zsibot/version` | `std_msgs/msg/String` | SDK/软件版本状态。 |
| `/localization` | `nav_msgs/msg/Odometry` | 定位新鲜度、当前位置处理与安全联锁；与前端订阅可能并存。 |
| `/navigation/mission/status` | `std_msgs/msg/String` | Mission 生命周期、历史和调度推进。 |
| `/zsibot/connection_status` | `std_msgs/msg/Bool` | SDK 连接监控。 |
| `/zsibot/stand_status` | `std_msgs/msg/Bool` | 有限运动中姿态状态判断。 |
| `/cmd_vel/manual_mode` | 实际类型以 ROS 图为准；常见 `std_msgs/msg/Bool` | 手动模式确认和接管检测。 |
| `/clock` | `rosgraph_msgs/msg/Clock` | 仅启用仿真时间时订阅。 |

后台 watcher 在 `server/cmd/ros-web-server/main.go` 和 `server/internal/motion/telemetry.go` 创建。

## 5. 单独的点云/ROS1 通道

浏览器通过独立点云连接订阅：

| Topic | 类型 | 说明 |
|---|---|---|
| `/cloud_registered` | `sensor_msgs/msg/PointCloud2` | 实时点云；默认点云连接通常指向 ROS1 bridge。 |
| `/global_planner_node/grid_map` | `sensor_msgs/msg/PointCloud2` | 静态栅格快照；使用批次/压缩处理，图来源须现场确认。 |

点云连接上还可订阅 `/cmu_local_path` (`nav_msgs/msg/Path`)、`/localPlanner/keepout_status` (`std_msgs/msg/String`) 和 `/localPlanner/keepout_effective_resolution` (`std_msgs/msg/Float64`)；这些属于规划器/ROS1 通道，不应默认当作 ROS2 接口。点云连接地址、重映射或设备版本变化时，以运行配置和现场图为准。

## 6. 明确不是本契约中的 ROS2 接口

- 地图、路网、Mission 图、目标任务文档、调度定义、轨迹记录等管理数据主要通过 ros_web HTTP/本地持久化管理；运行时任务最终才会转换成 Mission topic。
- `/api/initial-pose` 是持久化初始位姿 HTTP API；`/initialpose` 是运行时 topic 发布。
- 禁行区配置依赖规划器参数/重载通道，不能从本表推断为 ROS2 topic/service。
- 相机、云台、音频、Wi-Fi/蜂窝网络、日志、诊断、OTA 和建图包含非 ROS 接口，不因 ros_web 支持而成为 ROS2 图能力。
- 上述 topic/service 是 ros_web 代码的默认接入契约，不保证每个 ROS2 导航版本或每台设备都部署了对应发布者/服务端。以 `activeMode`、启动参数及现场 `ros2 topic list -t` / `ros2 service list -t` 为准。

## 7. 维护规则

新增、删除或改名 ros_web ROS2 topic/service，改变消息类型、QoS、写入语义或订阅用途时，必须同步更新本文件及 ros-web 源码。`ros_gateway`、`admin-frame` 的其他文档只引用本文件；网关策略、网关对外协议、设备快照仍可描述各自职责，但不得复制并维护第二份 ros_web ROS2 接口总表。
