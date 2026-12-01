# ROS 直连接口文档（第三方项目绕过 ros_web 直接调用）

> **状态**：外部系统参考。经 `ros_gateway` 接入时，参见[后端接入要求](../../integration/backend-integration-requirements.md)。
> **版本基线**：`ManagementInterfaceVersion = v0.1.29.38_20261120`（见 `server/internal/server/server.go:216`）
> **适用对象**：需要在自有程序（调度系统、上位机、测试台、其他前端）中直接与机器人 ROS 图通信，而不经过 ros_web 页面或其 HTTP 接口的项目。
> **不属于本文范围**：ros_web 自身的 HTTP API 列表。本文第 11 节只列出"ROS 侧无法直接做、必须回调 ros_web"的能力。

---

## 0. 先选接入方式

| 方式 | 走什么 | 优点 | 代价 |
|---|---|---|---|
| **A. 直连 rosbridge** | 浏览器/服务端 → `ws://<robot>:9090` 或 `:9091` | 零中间层、延迟最低、能直接收发话题与服务 | 需自行实现互斥、安全联锁、消息解析；拿不到 ros_web 的配置类能力 |
| **B. 经 ros_web 网关** | `ws://<robot>:8000/api/ros/ws`、`/api/ros/pointcloud/ws` | 自带控制准入、点云二进制压缩、快照 | 协议是 ros_web 自定义的（`type: subscribe/publish/...`），不是标准 rosbridge |
| **C. ros_web HTTP** | `http://<robot>:8000/api/...` | 语义化、带持久化与校验 | 只覆盖 HTTP 已暴露的能力 |

**推荐组合**：实时控制与状态用 A，配置、地图、任务包、OTA、诊断用 C。不要把 A 用于修改配置，也不要把 C 用于 20 Hz 速度闭环。

**关键前提**：rosbridge 默认只监听回环地址（`--rosbridge-url ws://127.0.0.1:9091`、`--pointcloud-rosbridge-url ws://127.0.0.1:9090`）。外部项目直连前必须满足其一：

1. 机器人侧配置改绑（需谨慎，等于对局域网开放 ROS 控制面）；
2. 通过 SSH 隧道 / `socat` / 反向代理在接入方本机转发；
3. 部署在同一台机器上。

不要假设 9090/9091 对外可达——这是默认部署下的常见踩坑点。

---

## 1. 部署拓扑：先确认当前是 ROS1 还是 ROS2

机器人存在**双栈双容器**，同一时刻只有一个导航算法在跑：

- 模式文件：`~/.config/nav_ws/navigation_mode`，内容 `ros1` 或 `ros2`，**文件缺失视为 `ros1`**；
- ROS1 容器：`nav_ws`；ROS2 容器：`nav_ws_ros2`；
- 两个容器都保留，只启动当前模式对应的图；
- rosbridge 端点：ROS2 由 ros_web 托管在 `9091`（服务 `rosbridge2.service`），ROS1 传统桥在 `9090`。

导航栈切换与 OTA 的实现细节请查阅对应版本的 ros_web 上游资料《ROS1/ROS2 Navigation OTA》（原文件名 `ros1-ros2-navigation-ota.md`，本仓库未收录）。

### 1.1 如何查询当前模式（不需要连 rosbridge）

```http
GET /api/software-versions
```
或
```http
GET /api/software-update/components/navigation/status
```

后者返回体包含 `activeMode` / `targetMode`（`server/internal/server/navigation_update.go:76-77`），取值 `ros1` / `ros2`。**接入方启动时应先读一次，再决定连 9090 还是 9091。**

### 1.2 话题归属（默认部署）

| 面 | 默认桥 | 典型内容 |
|---|---|---|
| 控制/状态面 | `9091`（ROS2） | `/cur_goal`、`/initialpose`、mission、`/zsibot/*`、`/localization` |
| 点云面 | `9090`（ROS1） | `/cloud_registered`（FAST-LIO）、`/global_planner_node/grid_map` |

ROS2 模式下栅格可能是百万级点云，ros_web 会用 CBOR 传输（见附录 A）。若现场把两个面都指向同一桥，以实际 `ros2 topic list` / `rostopic list` 为准；**本文所有话题名都是"默认值"，全部可由 ros_web 启动参数改名**（见第 12 节）。

---

## 2. 传输协议（rosbridge 标准）

### 2.1 必需的 5 种操作

```jsonc
// 发布（必须先 advertise，或让桥自动广告）
{"op":"advertise","topic":"/cur_goal","type":"geometry_msgs/msg/PoseStamped"}
{"op":"publish","topic":"/cur_goal","msg":{ /* ... */ }}

// 订阅
{"op":"subscribe","topic":"/localization","type":"nav_msgs/msg/Odometry"}
{"op":"unsubscribe","topic":"/localization"}

// 调用服务
{"op":"call_service","id":"call:1","service":"/navigation/mission/cancel",
 "type":"std_srvs/srv/Trigger","args":{}}
```

服务响应中 `result:false` 表示服务执行失败，`values` 为该服务的响应体（Trigger 为 `{"success":true,"message":"..."}`）。

### 2.2 类型命名的两种写法

rosbridge 同时接受：

- ROS1 风格：`geometry_msgs/PoseStamped`、`std_srvs/Trigger`
- ROS2 风格：`geometry_msgs/msg/PoseStamped`、`std_srvs/srv/Trigger`

ros_web 内部会把 `/msg/`、`/srv/` 归一化后再发（`server/internal/rosbridge/activity_watcher.go:282`），所以两种在它这里等价。**但接入方应按目标栈写规范形式**：连 9090 用 ROS1 写法，连 9091 用 ROS2 写法。

### 2.3 时间戳字段差异（容易踩）

| 栈 | `header.stamp` 键名 |
|---|---|
| ROS1 | `{"secs":0,"nsecs":0}` |
| ROS2 | `{"sec":0,"nanosec":0}` |

ros_web 前端发 `/cur_goal` 时用的是 `{"secs":0,"nsecs":0}`（`src/hooks/useRosConnection.ts:611`），服务端 `navigation.Stamp` 用的是 `sec/nanosec`（面向 ROS2）。缺失字段桥会补零，但**不要在同一消息里混用两套键名**；不确定时省略 `stamp` 或按目标栈发对应键。

### 2.4 QoS：锁存话题必须显式申请

以下话题是**锁存**的（`RELIABLE + TRANSIENT_LOCAL, depth 1`），晚订阅者只有显式申请 QoS 才能拿到最后一帧：

- `/navigation/move/status`（`src/utils/moveControl.ts:12`）
- 大多数 `/zsibot/*` 状态

```jsonc
{"op":"subscribe","topic":"/navigation/move/status","type":"std_msgs/String",
 "qos":{"durability":"transient_local","reliability":"reliable","history":"keep_last","depth":1}}
```

不申请就订阅，会长期停在 "unknown"，看起来像"机器人没状态"。

### 2.5 重连与心跳

- rosbridge 不主动推送状态；接入方需自建心跳（如 30 s 无任何消息即认为断链并重连）。
- 重连后**必须重新 advertise / subscribe**，桥不记忆上一会话。
- 服务调用要有超时（建议 3–5 s），否则断链时会永久挂起。

### 2.6 大消息

rosbridge 会把超大消息切片为：

```jsonc
{"op":"fragment","id":"...","num":1,"total":9,"data":"<base64 片段>"}
```

接入方必须按 `id` 聚合后再解析，否则百万点栅格一定解析失败。ros_web 侧的限制是 64 片 / 64 MB（`maxRosbridgeFragmentParts`、`maxRosbridgeFragmentBytes`）。

---

## 3. 能力矩阵

| 能力 | 直连可行 | 接口 | 仅 ros_web 的替代 |
|---|---|---|---|
| 指定目标点导航 | ✅ | `publish /cur_goal` 或 mission | — |
| 多目标点/播报任务 | ✅ | `publish /navigation/mission/request` | `/api/navigation/task`、`/api/navigation/goal-tasks` |
| 暂停/恢复/取消任务 | ✅ | `/navigation/mission/{pause,resume,cancel}` | — |
| 立即停车 | ✅ | `publish /nav/move_command {"data":"STOP"}` | — |
| 人工急停 | ✅ | `/emergency_stop`、`/set_emergency_stop` | — |
| 手动遥控速度 | ✅ | `publish /cmd_vel/manual` | `POST /api/robot/motion`（有限动作 + 幂等账本） |
| 起立/趴下 | ✅ | `/stand_up`、`/lie_down` | 同上 |
| 速度档位 | ✅ | `/zsibot/speed/{low,medium,high}` | — |
| 平地/楼梯模式 | ✅ | `/general_mode`、`/stair_enter` | — |
| 回充 | ✅ | `/navigation/charge/*` | — |
| 语音播报 | ✅ | `publish /voice/tts_text` | `POST /api/voice/announce` |
| 定位/位姿 | ✅ | `/localization`、`/initialpose` | `GET /api/localization/current` |
| 电量/电机温度/版本 | ✅ | `/zsibot/battery_power` 等 | `/api/battery-power` 等 |
| 点云 | ✅ | `sensor_msgs/PointCloud2` | 二进制压缩帧（附录 A） |
| 禁行区 | ✅（ROS1 CLI） | `rosparam` + `reload_keepout` 服务 | `/api/keepout/*`（带快照与校验和） |
| 地图上传/切换/云端备份 | ❌ | — | `/api/maps*` |
| 任务包导入导出 | ❌ | — | `/api/tasks*` |
| 路网 / Mission 图 / 目标点文档 | ❌ | — | `/api/navigation/{route-graph,mission-graphs,goal-tasks}` |
| 定时调度（分段/循环） | ❌ | — | `/api/navigation/schedules/*` |
| 轨迹录制/下发 | ❌ | — | `/api/navigation/trajectories*` |
| 限速、外参 | ❌（文件） | — | `/api/navigation/{speed-limit,robot-extrinsic}` |
| OTA / 版本安装 | ❌ | — | `/api/software-update/*` |
| 日志/诊断/rosbag/建图 | ❌ | — | `/api/{logs,diagnostics,rosbag,mapping}` |
| 相机/云台/音频/网络 | ❌（非 ROS） | — | 对应 HTTP 与 WS |

---

## 4. 控制类接口

> 全部为"会改变机器人行为"的调用。第 8 节的安全契约同样重要，建议先读。

### 4.1 单目标点：`/cur_goal`

- 类型：`geometry_msgs/PoseStamped`（默认；`--navigation-goal-message-type` 可改）
- 坐标系：`frame_id = "map"`

```json
{
  "header": {"frame_id": "map", "stamp": {"secs": 0, "nsecs": 0}},
  "pose": {
    "position": {"x": 3.2, "y": -1.5, "z": 0.0},
    "orientation": {"x": 0.0, "y": 0.0, "z": 0.7071068, "w": 0.7071068}
  }
}
```

朝向由 yaw 转四元数：`qz = sin(yaw/2)`、`qw = cos(yaw/2)`（`src/hooks/useRosConnection.ts:602-617`）。

**注意**：单目标点发布是"投递即忘"，没有任务 ID、没有幂等、没有完成回调。要进度必须订阅 `/navigation/mission/status`（需通过 mission 下发）或 `/localization` 自行判断。生产用途建议直接走 4.3。

### 4.2 初始位姿：`/initialpose`

- 类型：`geometry_msgs/PoseWithCovarianceStamped`（固定类型，由前端直接发布，见 `src/hooks/useRosConnection.ts:649`；ros-web 后端另有 `POST /api/initial-pose` 写容器内 YAML，两者互不影响）

```json
{
  "header": {"frame_id": "map", "stamp": {"secs": 0, "nsecs": 0}},
  "pose": {
    "pose": {
      "position": {"x": 0.0, "y": 0.0, "z": 0.0},
      "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0}
    },
    "covariance": [0.25,0,0,0,0,0, 0,0.25,0,0,0,0, 0,0,0.25,0,0,0, 0,0,0,0,0,0, 0,0,0,0,0,0, 0,0,0,0,0,0.0685]
  }
}
```

ros_web 前端用的协方差是 `[0.25, 0.25, 0.25, ..., 0.06853892326654787]`（yaw 方差，`useRosConnection.ts:646`）。这部分数值只影响定位收敛速度，不是协议约束。

**与 HTTP 的区别**：`POST /api/initial-pose` 会把位姿写进容器内 `LocalizationConfigPath` 的 YAML（重启后仍生效），而 `publish /initialpose` 只对当前运行中的定位模块生效。需要"持久化初始位姿"就必须走 HTTP。

### 4.3 任务：`/navigation/mission/request`

- 类型：`std_msgs/String`（**注意：整包 JSON 塞在 `data` 字段里**，不依赖任何自定义 msg 包，这是最容易接入的部分）
- 消息类型默认值：`--navigation-mission-request-message-type std_msgs/msg/String`

发布内容：

```json
{"data": "{\"mission_id\":\"job-20261124-001\",\"steps\":[...]}"}
```

`data` 内层的结构（`server/internal/navigation/mission.go:19-48`）：

```json
{
  "mission_id": "job-20261124-001",
  "steps": [
    {
      "type": "navigate",
      "target": {
        "id": "A",
        "name": "充电桩",
        "frame_id": "map",
        "position": {"x": 1.2, "y": 0.4, "z": 0.0},
        "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0}
      }
    },
    {"type": "speak", "text": "已到达 A 点"}
  ]
}
```

下表是 ros_web 自己生成/解析时使用的约定（`NewNavigateMission`）；一旦你直接向话题发布，校验发生在 `nav_mission` 一侧——ros_web 只是把 HTTP 请求原样转成消息，不做二次校验，因此字段写错会表现为"任务无响应"或 `rejected`。

| 字段 | 必填 | 说明 |
|---|---|---|
| `mission_id` | ✅ | 非空、字符串；建议全局唯一，用于状态关联与日志 |
| `steps` | ✅ | 至少 1 个 |
| `steps[].type` | ✅ | `navigate` 或 `speak` |
| `steps[].target` | navigate 必填 | `frame_id` 空则填 `"map"`；坐标必须有限（NaN/Inf 会被拒） |
| `steps[].target.id` / `name` | ❌ | 仅用于展示与日志 |
| `steps[].text` | speak 必填 | 由 `nav_mission` 转成 `/voice/tts_text` 播报 |

到达播报的官方写法是"navigate 之后紧跟一个 speak 步骤"。ros_web 的 `NewNavigateMission` 会把每个目标点的 `description` 自动展开成独立的 speak 步骤（`mission.go:71-77`），即"到点即播，无需额外等待"。

### 4.4 停止：`/nav/move_command`

- 类型：`std_msgs/String`
- 内容：`{"data": "STOP"}`

这是**导航层的统一停车通道**，导航任务、返航、回充、安全联锁都用它。**绝不要向该话题发 `GO`** —— ros_web 的安全停车逻辑刻意只发 STOP，注释明确写了原因（`server.go:2044-2049`）：GO 只能由人工遥操通过 `/navigation/move/web` 恢复，避免安全停车被程序自动解除。

### 4.5 移动仲裁：`/navigation/move/web` + `/navigation/move/status`

| 项 | 值 |
|---|---|
| 命令话题 | `/navigation/move/web`，`std_msgs/String`，`{"data":"GO"}` / `{"data":"STOP"}` |
| 状态话题 | `/navigation/move/status`，`std_msgs/String`，**锁存** |
| 状态体 | `{"result":"GO"\|"STOP","stop_sources":["..."]}` |

`stop_sources` 列出当前阻止运动的来源（`src/utils/moveControl.ts:21-47`）。这是判断"为什么不动"的第一手信息，比看日志快得多。

**estop 关联**：ros_web 的网关准入把"向 `/navigation/move/web` 发 STOP"和"调用 `/emergency_stop` / `/set_emergency_stop`"识别为**人工急停**，会立即触发 `Motion.SafetyStop()` 且**不占用控制租约**（`server/internal/server/motion.go:98-133`）。也就是说：STOP 永远允许，GO 需要抢控制权。

### 4.6 手动遥控速度：`/cmd_vel/manual`、`/cmd_vel/auto`

- 类型：`geometry_msgs/Twist`
- 手动：`/cmd_vel/manual`；自动（程序生成轨迹）：`/cmd_vel/auto`

```json
{"linear":{"x":0.3,"y":0.0,"z":0.0},"angular":{"x":0.0,"y":0.0,"z":0.2}}
```

前置条件：先把速度仲裁切到手动模式，否则 SDK 可能忽略手动速度。ros_web 在下发运动前正是这么做的（`src/hooks/useRosConnection.ts:525-549`、`server/internal/motion/motion.go:651`）：

```jsonc
{"op":"call_service","id":"m1","service":"/cmd_vel/set_manual_mode",
 "type":"std_srvs/SetBool","args":{"data":true}}
```

- ros_web 的遥控以 **20 Hz** 持续发布（`PUBLISH_INTERVAL_MS = 50`，`src/components/VideoTeleopPanel.tsx:72`）；
- 结束/断开时必须**显式补发零速** `{"linear":{"x":0,"y":0,"z":0},"angular":{"x":0,"y":0,"z":0}}`；
- ros_web 的有限动作执行器：先起立（姿态变化**不占用速度通道、不发非零速度**），再申请手动模式，然后以 50 ms 周期发布 `/cmd_vel/manual`；任务结束时在 1 s 超时内补发 **3 次零速**（`server/internal/motion/motion.go:590-597`），姿态切换前也会先补 1 次（`:551-554`）；
- 该执行器**不会自动退出手动模式**——何时退出由发起方决定；
- 退出手动模式：同一服务发 `{"data":false}`。

### 4.7 起立 / 趴下：`/stand_up`、`/lie_down`

- 类型：`std_srvs/Trigger`（ROS2 写法 `std_srvs/srv/Trigger`）
- 无参数；响应的 `success` 表示是否被接受

动作耗时较长，**不要用服务响应判断"已经站好"**。真实状态订阅 `/zsibot/stand_status`（`std_msgs/Bool`）。ros_web 的有限动作实现同样不等待完成：它只在"当前姿态已等于目标"时跳过调用（`server/internal/motion/motion.go:543-571`），因此姿态完成后的一致性必须由接入方自己订阅确认。

### 4.8 速度档位：`/zsibot/speed/{low,medium,high}`

| 项 | 值 |
|---|---|
| 服务 | `/zsibot/speed/low`、`/zsibot/speed/medium`、`/zsibot/speed/high`，`std_srvs/Trigger` |
| 档位上限 | low 1.0、medium 2.0、high 3.7 m/s（`src/utils/sdkSpeedGear.ts:6-10`） |
| 反馈（当前档） | `/zsibot/speed_level`，`std_msgs/UInt32`，1/2/3 |
| 反馈（切换过程） | `/zsibot/speed_level_status`，`std_msgs/String` |

`/zsibot/speed_level_status` 取值格式：`confirmed:low`、`switching:medium`、`queued:high`、`decelerating:low`、`timeout:high`、`unconfirmed:low`，或 `disconnected`。

**重要约束**：只有 `phase == "confirmed"` 且 `gear` 与当前档一致，才可以把速度目标提高到该档上限；否则要先降级等待（`sdkSpeedGear.ts:37-45`）。跳档直接发高速指令会被限速或拒绝。

### 4.9 平地 / 楼梯模式：`/general_mode`、`/stair_enter`

- 类型：`std_srvs/Trigger`
- 当前模式：`/zsibot/ctrl_mode`，`std_msgs/UInt32`，**5 = general（平地）、7 = stair（楼梯）**

（`src/utils/robotControlMode.ts:3-11`）

楼梯模式切换属于高风险动作，切换期间不应下发新的导航目标。

### 4.10 回充：`/navigation/charge/*`

全部 `std_srvs/Trigger`：

| 服务 | 含义 |
|---|---|
| `/navigation/charge/start` | 开始自动回充 |
| `/navigation/charge/cancel` | 取消回充 |
| `/navigation/charge/exit` | 退出回充状态 |
| `/navigation/charge/power_on` | 开启充电电源 |
| `/navigation/charge/power_off` | 关闭充电电源 |

注意 ROS 侧用**下划线**（`power_on`），ros_web 的 HTTP 路径用连字符（`/api/navigation/charge/power-on`），不要混。

### 4.11 任务控制：`/navigation/mission/{pause,resume,cancel}`

- 类型：`std_srvs/Trigger`
- `cancel` 在"当前没有活动任务"时返回 `success:false` 且 message 含 `no active mission to cancel`；**这属于正常情况**，ros_web 内部把该文案当作成功处理（`cancelNavigationMissionForReplacement`）。

### 4.12 语音

| 用途 | 接口 | 类型 |
|---|---|---|
| 播报任意文本 | `publish /voice/tts_text`，`{"data":"文本"}` | `std_msgs/String` |
| 重载语音程序 | `call /voice/reload` | `std_srvs/Trigger`（ROS2：`std_srvs/srv/Trigger`） |

更新目标点文档后重载语音是 ros_web 的标准动作（语音词条与目标点在同一个配置文件里）。

### 4.13 SDK 连接控制

| 服务 | 类型 | 用途 |
|---|---|---|
| `/disconnect` | `std_srvs/Trigger` | 断开 SDK 与机器人的控制连接 |
| `/cyvet/confirm_safe_release` | `std_srvs/SetBool`，`{"data":true}` | 安全释放确认 |

`/disconnect` 可能返回 `success:false` 且 message 含 `confirm_safe_release`，表示需要先做安全释放确认再重试（`src/utils/robotService.ts:25-38`）。这是**两阶段**流程，不要当成失败重试循环。

### 4.14 人工急停

ros_web 的准入按**名字后缀**识别（`server/internal/server/motion.go:98-133`）：

- `call_service` 的 service 等于 `/emergency_stop`
- 或以 `/emergency_stop`、`/set_emergency_stop` 结尾

现场服务类型可能是 `std_srvs/Trigger` 或 `std_srvs/SetBool`，**接入前先用 `rosservice info` / `ros2 service type` 确认**，不要猜。急停不是靠话题，而是服务 + 移动仲裁的组合。

---

## 5. 反馈类接口

| 话题 | 类型 | 用途 | 备注 |
|---|---|---|---|
| `/localization` | `nav_msgs/Odometry` | 当前位姿 | `pose.pose.position` + `orientation`，`frame_id` 通常 `map` |
| `/zsibot/odom` | `nav_msgs/Odometry` | 里程计 | 与定位独立，用于短时平滑 |
| `/zsibot/stand_status` | `std_msgs/Bool` | 起立/趴下完成 | `true` = 站立 |
| `/zsibot/ctrl_mode` | `std_msgs/UInt32` | 5 平地 / 7 楼梯 | 见 4.9 |
| `/zsibot/connection_status` | `std_msgs/Bool` | SDK 连接健康 | 断开应立即停止下发速度 |
| `/zsibot/speed_level` | `std_msgs/UInt32` | 当前档位 1/2/3 | 见 4.8 |
| `/zsibot/speed_level_status` | `std_msgs/String` | 档位切换阶段 | `phase:gear` |
| `/zsibot/battery_power` | `std_msgs/UInt32` | 电量百分比 | 默认类型 `std_msgs/msg/UInt32` |
| `/zsibot/battery_info_json` | `std_msgs/String` | 电池详细信息 JSON | 字段由 SDK 定义，原样透传 |
| `/zsibot/motor_temperature` | `std_msgs/Float32MultiArray` | 电机温度数组 | 顺序对应电机编号 |
| `/zsibot/version` | `std_msgs/String` | SDK / 硬件版本 | 纯文本 |
| `/global_path` | `nav_msgs/Path` | 全局路径 | 用于可视化 |
| `/navigation/mission/planned_path` | `nav_msgs/Path` | 当前任务实际规划路径 | 需跟随任务时订阅 |
| `/navigation/mission/status` | `std_msgs/String` | 任务状态（见 6.3） | 关键：进度与失败原因 |
| `/cloud_registered` | `sensor_msgs/PointCloud2` | 实时点云（FAST-LIO） | 点数大，建议 2–5 Hz 节流 |
| `/global_planner_node/grid_map` | `sensor_msgs/PointCloud2` | 静态栅格地图快照 | 一次性拉取，不要持续订阅 |

### 5.1 位姿示例

```json
{
  "header": {"frame_id": "map", "stamp": {"sec": 0, "nanosec": 0}},
  "child_frame_id": "base_link",
  "pose": {
    "pose": {
      "position": {"x": 1.84, "y": -0.32, "z": 0.0},
      "orientation": {"x": 0.0, "y": 0.0, "z": 0.3827, "w": 0.9239}
    },
    "covariance": [ /* 36 个数 */ ]
  },
  "twist": { "twist": { "linear": {"x":0,"y":0,"z":0}, "angular": {"x":0,"y":0,"z":0} } }
}
```

yaw 还原：`yaw = atan2(2*(w*z + x*y), 1 - 2*(y*y + z*z))`。

### 5.2 健康判据（建议）

| 判据 | 阈值建议 |
|---|---|
| `/localization` 无更新 | > 2 s 视为定位异常，暂停任务 |
| `/zsibot/connection_status` = false | 立即停发速度并停车 |
| 电量 < 15% | 不再接受新任务（ros_web 的返航/回充策略同源） |
| `/zsibot/stand_status` 与期望不符 | 起立/趴下未完成，不要下发速度 |

具体阈值不是协议的一部分，按站点策略定；但 ros_web 的监控实现（电池、电机温度、点云活性、定位、SDK 连接）可作为参考基线。

---

## 6. 任务协议详解

### 6.1 为什么用 mission 而不是 `/cur_goal`

| 维度 | `/cur_goal` | `/navigation/mission/request` |
|---|---|---|
| 多目标点 | ❌ 一次一个 | ✅ 任意多步 |
| 到点播报 | ❌ | ✅ speak 步骤 |
| 进度反馈 | ❌ | ✅ 6.3 状态机 |
| 幂等 | ❌ | ⚠️ 见 6.4 |
| 失败原因 | ❌ | ✅ `message` 字段 |

### 6.2 完整发布示例

```jsonc
{"op":"advertise","topic":"/navigation/mission/request","type":"std_msgs/msg/String"}
{"op":"publish","topic":"/navigation/mission/request","msg":{
  "data":"{\"mission_id\":\"job-001\",\"steps\":[{\"type\":\"navigate\",\"target\":{\"id\":\"A\",\"name\":\"A点\",\"frame_id\":\"map\",\"position\":{\"x\":1.2,\"y\":0.4,\"z\":0},\"orientation\":{\"x\":0,\"y\":0,\"z\":0,\"w\":1}}},{\"type\":\"speak\",\"text\":\"已到达A点\"}]}"
}}
```

要点：外层是 `std_msgs/String`，内层 JSON 必须**再序列化一次成字符串**（双重编码）。直接发对象会解析失败。

### 6.3 状态：`/navigation/mission/status`

同样是双重编码：`{"data":"{\"mission_id\":...}"}`。

内层字段（`server/internal/navigation/mission.go:41-48`）：

```json
{
  "mission_id": "job-001",
  "status": "running",
  "current_step": 0,
  "step_type": "navigate",
  "phase": "…",
  "message": "…"
}
```

`status` 取值（`mission.go:9-17`）：

| 值 | 含义 | 接入方动作 |
|---|---|---|
| `idle` | 空闲 | — |
| `running` | 执行中 | 正常 |
| `paused` | 已暂停 | 等待 resume |
| `completed` | 全部完成 | 发下一任务 |
| `failed` | 失败 | 读 `message`，决定重试或人工介入 |
| `cancelled` | 已取消 | 确认后清理 |
| `rejected` | 被拒（参数/前置条件不满足） | 修正请求，不要原样重发 |

- `mission_id` 必填（缺失会解析失败，`mission.go:120-123`）；
- `status` 会被小写归一化；
- `step_type` 为 `navigate` / `speak`；
- `phase` 由导航侧提供，仅用于展示，**不要对其取值做逻辑依赖**（不同版本会变）。

### 6.4 幂等、重发与替换

- mission **没有** `request_id` 幂等语义：同一个 `mission_id` 再发一次会**被当作新任务尝试下发**。重发前请先确认状态不在 `running`。
- 替换任务必须**先 cancel 再 publish**，否则会出现两个任务竞争：
  1. `call /navigation/mission/cancel`（`success:false` + `no active mission to cancel` 可接受）
  2. 等状态变为 `cancelled`（或超时 2–3 s）
  3. `publish` 新 mission
- 如果你需要严格的"同 ID 同参数不重复执行"语义，只能用 ros_web 的 `POST /api/robot/motion`（它带磁盘幂等账本，同 ID 异参数返回 409 `IDEMPOTENCY_CONFLICT`），mission 本身不提供。

### 6.5 到点播报的执行位置

`speak` 步骤由 `nav_mission` 处理：它会把 `text` 发到 `/voice/tts_text`。这意味着**播报不经过 ros_web**，第三方无需额外调用语音接口。若你自建任务编排，也可以直接自己发 `/voice/tts_text`，效果等价。

### 6.6 常见失败

| 现象 | 原因 |
|---|---|
| 发布后完全无状态更新 | 双重编码漏了，桥当成非法 JSON 丢弃；或 topic 被改名（第 12 节） |
| `rejected` | 坐标含 NaN/Inf、`steps` 为空、`mission_id` 为空 |
| 任务下发但机器不动 | `/navigation/move/status` 的 `stop_sources` 非空（急停、遥控接管、SDK 未连接） |
| 状态 `failed` 且 message 提到定位 | `/localization` 失效或初始位姿错误 |

---

## 7. 禁行区参数协议（ROS1 local_planner）

禁行区**不是话题也不是服务响应式的**，它是一份 ROS 参数 + 一个重载服务。这也是它必须走 `docker exec`/ROS1 CLI 而不是 rosbridge 的原因。

### 7.1 接口位置

| 项 | 值 |
|---|---|
| 参数字典 | `/localPlanner/keepout` |
| 命名空间 | `/localPlanner` |
| 重载服务 | `/localPlanner/reload_keepout` |

（`server/internal/keepout/channel.go:20-24`）

### 7.2 字典 schema

```yaml
keepout:
  enabled: true
  frame_id: map
  resolution: 0.1
  safety_margin: 0.05
  vehicle_height: 2.0
  max_points: 3000
  zones:
    - id: "zone-1"
      enabled: true
      corner_a: [1.0, 2.0]
      corner_b: [3.0, 4.5]
      z_min: 0.0
      z_max: 2.0
    - id: "zone-2"
      enabled: true
      vertices: [[0,0],[2,0],[2,2],[0,2]]
      z_min: 0.0
      z_max: 2.0
```

**几何二选一**（不可同时出现，`server/internal/keepout/config.go:131-143`）：

- 两点矩形：`corner_a` + `corner_b`；
- 3–64 点多边形：`vertices`（简单多边形、无洞）。

### 7.3 限制与校验（`config.go:25-40`、`223-302`）

| 项 | 限制 |
|---|---|
| `frame_id` | 必须为 `map` |
| `resolution` | > 0 |
| `safety_margin` | ≥ 0 |
| `vehicle_height` | 0 – 10 m |
| `max_points` | 1 – 5000（默认 3000） |
| `zones` | ≤ 128 |
| 单个 zone `id` | 非空、≤ 128 字符、全局唯一 |
| 单个 zone 顶点数 | 3 – 64（多边形） |
| `z_min` / `z_max` | 都必须给；`z_min < z_max` |
| 坐标绝对值 | ≤ 1e6 m |
| 总顶点数 | ≤ 4096（矩形按 4 计） |
| 矩形 | X、Y 跨度都必须 > 0 |

校验错误返回稳定的 `code`（如 `invalid_config`）与人可读 message；ros_web 把它们映射为 400/409（`keepout.go:204`）。

### 7.4 应用流程（两步且非原子）

```bash
# 1) 写参数（必须包含 keepout 这一层键）
docker exec -i nav_ws /bin/bash -lc 'source /opt/ros/noetic/setup.bash && rosparam load - /localPlanner' < keepout.yaml

# 2) 让规划器重载
docker exec nav_ws /bin/bash -lc 'source /opt/ros/noetic/setup.bash && rosservice call /localPlanner/reload_keepout'
```

**为什么必须两步且要校验**：写参数成功 ≠ 已生效；只有 reload 成功才算生效。反之 reload 成功也不代表字典就是你写的那份（可能被别人改过）。ros_web 的做法是"写入 → 读回 → 比对 checksum"，并把结果作为快照持久化（`Config.Checksum()`，`config.go:308-315`）。第三方若不维护快照，至少要在 reload 后读回一次比对。

**合并语义陷阱**：`rosparam load` 是**合并**而不是替换。删掉一个 zone 后重新 load，旧 zone 仍会残留，reload 会因多余键失败。正确做法是先 `rosparam delete` 掉目标路径下的陈旧键（ros_web 的 `removeStaleKeys` 就是干这个，`channel.go:220-240`）。

**白名单**：规划器对键名严格白名单，出现未知键（例如历史版本遗留的 `input_timeout`）会导致 reload 失败。当前允许的键见 `config.go:372-378`（`configParamKeys` / `zoneParamKeys`）。

### 7.5 与 HTTP 的关系

`POST /api/keepout/submit` 做的正是上述流程，并且额外提供：

- 快照与 revision（乐观并发控制，`expected_revision`）；
- 参数漂移检测（外部改动会让 `params_in_sync` 变 false）；
- 地图切换后的自动对齐（`AlignKeepoutState`）。

如果只是读取当前生效配置，`GET /api/keepout/state` 比 `rosparam get` 更省事（它已包含快照与一致性标记）。

---

## 8. 安全契约（接入方必须自己实现）

ros_web 的准入与联锁只作用于**经过它**的流量。直连 rosbridge 意味着**所有保护都要你自己补上**。以下是 ros_web 实际实现的行为，建议 1:1 复刻。

### 8.1 单一控制者

ros_web 用一把 `motionControlMu` 串行化所有控制命令：`/api/navigation/*`、`/api/save-goals`、`/api/initial-pose`、`/api/robot/motion`，以及网关侧的 `/cmd_vel*`、`/navigation/*`、`/nav/*`、`/cur_goal`、`/initialpose` 与**任意服务调用**。冲突时返回 `409 {"code":"BUSY","error":"Another Web control command is in progress"}`；有限动作执行期间，其它控制会被拒绝并提示 `Finite motion owns control through zero-speed cleanup`。

直连方案必须在**你自己这一侧**维护等价互斥：同一时刻只允许一个控制源；与 ros_web 页面/其他程序并存时，靠 `/navigation/move/status` 与业务约定协调（见第 10 节）。

### 8.2 速度指令的生命周期

- 20 Hz 持续发布（ros_web 的取值，见 4.6）；
- 停止、异常、断链、页面关闭 → **显式补发零速**；
- 有限动作结束 → 在 1 s 超时内补发零速 **3 次**，避免最后一帧非零速度被消费（`server/internal/motion/motion.go:590-597`）；姿态切换前再补 1 次（`:551-554`）；
- 不从手动模式退出就长时间不发指令，等于把车留在最后一条速度指令上（是否超时停车取决于 SDK，不要依赖）。

### 8.3 停止链路

| 层级 | 手段 | 是否可被程序解除 |
|---|---|---|
| 人工急停 | `/emergency_stop` 或 `/set_emergency_stop` 服务 | 需人工/明确指令 |
| 导航停车 | `publish /nav/move_command {"data":"STOP"}` | 恢复 GO 必须走 `/navigation/move/web` |
| 移动仲裁 | `/navigation/move/web` STOP + `stop_sources` | 由仲裁器统一裁决 |
| 安全联锁 | ros_web 的 `navigationSafetyInterlock` | 不适用（仅为 ros_web 内部实现） |

**禁止**：为了让机器人动起来，绕过仲裁直接向 `/nav/move_command` 发 `GO`。这会解除上层的安全停车，且没有对应日志。

### 8.4 任务替换

见 6.4：先 cancel、等终止、再 publish。不要指望新任务自动顶掉旧任务。

### 8.5 订阅迟滞

锁存话题必须申请 `transient_local`（2.4）。漏了会导致"重启程序后一直不知道机器人在不在动"。

### 8.6 重试策略

| 操作 | 可安全重试 | 说明 |
|---|---|---|
| `call_service` Trigger | ✅ | 但 `/navigation/charge/start` 等可能有副作用，重试前查状态 |
| `publish /cmd_vel/*` | ✅ | 幂等（速度指令天然覆盖） |
| `publish /navigation/mission/request` | ⚠️ | 非幂等，先确认状态 |
| `rosparam load` + reload | ⚠️ | 合并语义，重试前先读回 |
| `/disconnect` | ⚠️ | 两阶段，见 4.13 |

---

## 9. 典型场景时序

### 9.1 单目标点导航并等待完成

1. `subscribe /navigation/mission/status`（先订阅，避免错过）
2. `subscribe /localization`（判断是否在移动）
3. `publish /navigation/mission/request`（一个 navigate 步骤）
4. 收到 `status=running` → 轮询/等待
5. `completed` → 结束；`failed` → 读 `message`；`rejected` → 修正参数重发（先 cancel）

### 9.2 手动遥控

1. `call /cmd_vel/set_manual_mode {"data":true}`
2. 确认 `/cmd_vel/manual_mode` = true（ros_web 的 motion 执行器会观察该话题，`server/internal/motion/telemetry.go:15`）
3. 以 20 Hz `publish /cmd_vel/manual`
4. 松手/退出 → 连续补发 2–3 次零速，再 `set_manual_mode {"data":false}`（ros_web 自身只补零速、不自动退出手动模式，见 4.6）

### 9.3 回充

1. `call /navigation/charge/start`
2. 进度看 `/navigation/mission/status` 与 `/zsibot/battery_info_json`
3. 中止 → `call /navigation/charge/cancel`
4. 离开充电桩 → `/navigation/charge/exit`（必要时配合 `power_off`）

### 9.4 急停与恢复

1. `call /emergency_stop`（或 publish `/navigation/move/web {"data":"STOP"}`）
2. 确认 `/navigation/move/status` 为 `STOP` 且 `stop_sources` 非空
3. 排除故障后，**由人工**通过 `/navigation/move/web {"data":"GO"}` 恢复
4. 程序中**不要**自动发 GO

### 9.5 更新禁行区

1. 读取当前：`rosparam get /localPlanner/keepout`（或 `GET /api/keepout/state`）
2. 本地计算新字典，按 7.3 自检
3. 删除陈旧键 → `rosparam load` → `reload_keepout`
4. 读回比对；不一致则回滚到旧字典并重新 reload

---

## 10. 与 ros_web 并存

这是直连方案最容易出事故的地方。

### 10.1 ros_web 看不到你

ros_web 的控制租约与准入都建立在"经过它的请求"上：

- HTTP 层：`motionControlMu`（`server.go:645-670`）
- 网关层：`beforeMotionGatewayCommand`（`server/internal/server/motion.go:98-133`）

**直接连 rosbridge 的客户端不经过这两处**，ros_web 认为控制权空闲。后果：

- 页面上的手动遥控可能与你的程序同时下发 `/cmd_vel/manual`；
- 页面下发任务时不会检测你的任务，反之亦然；
- ros_web 的有限动作执行器（`/api/robot/motion`）也会发布 `/cmd_vel/manual`。

### 10.2 协同建议（按优先级）

1. **部署期协调**：同一台机器人同一时刻只允许一个程序做"主动控制"，在运维层面登记。
2. **用仲裁信号对齐**：你的程序占用控制权时，`publish /navigation/move/web {"data":"STOP"}` 表示"当前不允许运动"；接管前先看 `/navigation/move/status`。
3. **把 ros_web 当唯一写入方**：配置类能力（地图、禁行区、任务包、限速）只通过 HTTP 写，避免两套写入源互相覆盖。
4. **只读订阅是安全的**：订阅 `/localization`、`/global_path`、`/cloud_registered` 不会与任何人冲突。
5. **需要严格互斥时**：让你的程序也经 `/api/ros/ws` 网关收发（方式 B），这样 ros_web 的租约对你生效——代价是协议变成 ros_web 自定义格式。

---

## 11. 必须回调 ros_web HTTP 的能力

以下能力在 ROS 侧没有对等接口，直连拿不到；需要时调用 ros_web（默认 `http://<robot>:8000`，机器人部署常见 `8080`）：

| 能力 | 端点 |
|---|---|
| 地图列表/上传/删除/切换/云端备份 | `/api/maps*` |
| 任务包导入/导出/激活 | `/api/tasks*` |
| 路网文档 | `GET/POST /api/navigation/route-graph` |
| Mission 图 | `GET/POST /api/navigation/mission-graphs` |
| 目标点任务与循环播放列表 | `GET/POST /api/navigation/goal-tasks` |
| 定时调度（开始/切换/取消/暂停/恢复/跳过） | `/api/navigation/schedules/*` |
| 轨迹录制与下发 | `/api/navigation/trajectories*` |
| 禁行区（带快照/并发控制） | `/api/keepout/{state,submit,adopt,restore}` |
| 限速（文件） | `GET /api/navigation/speed-limit` |
| 雷达外参 | `GET/POST /api/navigation/robot-extrinsic` |
| 当前定位（含新鲜度） | `GET /api/localization/current` |
| 初始位姿持久化 | `GET/POST /api/initial-pose` |
| 有限动作（幂等） | `POST /api/robot/motion` |
| 回充（HTTP 封装） | `POST /api/navigation/charge/*` |
| 返航 | `POST /api/navigation/return-home` |
| 手动接管状态 | `GET/POST /api/navigation/manual-takeover` |
| 导航重启 | `POST /api/navigation/restart` |
| 语音播报（HTTP 封装） | `POST /api/voice/announce` |
| 机器人状态汇总 | `/api/{battery-power,battery-info,motor-temperatures,network-status,software-versions}` |
| 日志与诊断 | `/api/logs`、`/api/diagnostics/*` |
| rosbag 录制/下载 | `/api/rosbag/*` |
| 建图任务 | `/api/mapping/jobs*` |
| OTA | `/api/software-update/*`、`/api/management-update/*` |
| 相机/云台/音频/网络 | `/api/camera/*`、`/api/gimbal/*`、`/api/audio/*`、`/api/{cellular,wifi}/*` |

> 注意：`speed-limit` 是**文件**（`~/.config/zsibot/path_follow_max_speed`），不是 ROS 参数；改它必须走 HTTP（或直接改文件后重启相关模块）。

---

## 12. 配置契约：话题名可能被改过

本文所有话题/服务名都是**默认值**（`server/internal/config/config.go:18-71`）。ros_web 允许启动参数覆盖，接入方应把下表当成"契约来源"，部署时核对：

| 参数 | 默认值 |
|---|---|
| `--rosbridge-url` | `ws://127.0.0.1:9091` |
| `--pointcloud-rosbridge-url` | `ws://127.0.0.1:9090` |
| `--monitor-rosbridge-url` | 空（复用主桥） |
| `--navigation-goal-topic` | `/cur_goal` |
| `--navigation-goal-message-type` | `geometry_msgs/msg/PoseStamped` |
| `--navigation-path-topic` | `/global_path` |
| `--navigation-path-message-type` | `nav_msgs/msg/Path` |
| `--navigation-stop-topic` | `/nav/move_command` |
| `--navigation-stop-message-type` | `std_msgs/msg/String` |
| `--navigation-mission-request-topic` | `/navigation/mission/request` |
| `--navigation-mission-request-message-type` | `std_msgs/msg/String` |
| `--navigation-mission-status-topic` | `/navigation/mission/status` |
| `--navigation-mission-status-message-type` | `std_msgs/msg/String` |
| `--navigation-mission-pause-service` | `/navigation/mission/pause` |
| `--navigation-mission-resume-service` | `/navigation/mission/resume` |
| `--navigation-mission-cancel-service` | `/navigation/mission/cancel` |
| `--navigation-mission-service-type` | `std_srvs/srv/Trigger` |
| `--localization-topic` | `/localization` |
| `--localization-message-type` | `nav_msgs/msg/Odometry` |
| `--pointcloud-topic` | `/cloud_registered` |
| `--pointcloud-message-type` | `sensor_msgs/msg/PointCloud2` |
| `--battery-power-topic` | `/zsibot/battery_power` |
| `--battery-power-message-type` | `std_msgs/msg/UInt32` |
| `--battery-info-topic` | `/zsibot/battery_info_json` |
| `--battery-info-message-type` | `std_msgs/msg/String` |
| `--motor-temperature-topic` | `/zsibot/motor_temperature` |
| `--motor-temperature-message-type` | `std_msgs/msg/Float32MultiArray` |
| `--sdk-connection-topic` | `/zsibot/connection_status` |
| `--sdk-connection-message-type` | `std_msgs/msg/Bool` |
| `--software-version-topic` | `/zsibot/version` |
| `--software-version-message-type` | `std_msgs/msg/String` |
| `--tts-topic` | `/voice/tts_text` |
| `--tts-message-type` | `std_msgs/msg/String` |
| `--voice-reload-service` | `/voice/reload` |
| `--voice-reload-service-type` | `std_srvs/srv/Trigger` |
| `--docker-container` | `nav_ws` |
| `--host` / `--port` | `0.0.0.0` / `8000` |

**接入检查清单**（每次部署核对一遍）：

1. `GET /api/software-versions` 能通 → ros_web 在线；
2. `GET /api/software-update/components/navigation/status` 的 `activeMode` → 决定连 9090 还是 9091；
3. 目标桥可达（注意默认回环绑定）；
4. `ros2 topic list` / `rostopic list` 核对 4/5 节话题；
5. `ros2 service list` / `rosservice list` 核对 4 节服务；
6. 订阅 `/navigation/move/status`（锁存）确认能立即拿到状态，而不是等下一次变化。

---

## 附录 A：点云二进制帧（仅当消费 ros_web 网关时）

直连 rosbridge 得到的是标准 `sensor_msgs/PointCloud2`（JSON + base64，体积大）。ros_web 的 `/api/ros/pointcloud/ws` 提供自研二进制帧，接入方若复用该通道需实现解码。

| 帧 | magic | 场景 | 头部 | 点数上限 |
|---|---|---|---|---|
| RPC1 | `RPC1` | 实时点云（`/cloud_registered`） | 11 B | 40000 |
| RPC2 | `RPC2` | 静态栅格分批（`snapshot` + `pointCloudTransport:"batch"`） | 19 B | 每批 200000 |
| RPC3 | `RPC3` | 诊断帧（带源时间戳与网关收发时刻） | 39 B | 同实时 |

三种帧的前 11 字节一致（小端）：

| 偏移 | 字段 | 类型 |
|---|---|---|
| 0 | magic（`RPC1`/`RPC2`/`RPC3`） | 4 × uint8 |
| 4 | version = 1 | uint8 |
| 5 | topic 长度 | uint16 |
| 7 | 本帧点数 `count` | uint32 |
| 11 | topic 字符串（UTF-8） | `topicLen` 字节 |

RPC2 在偏移 11 追加：`totalPointCount`(uint32) + `batchIndex`(uint16) + `batchCount`(uint16)，共 19 字节。
RPC3 在偏移 11 追加：`sourceSeq`(uint32) + `sourceStampSecs`(uint32) + `sourceStampNsecs`(uint32) + `gatewayReceivedUnixNs`(uint64) + `gatewayEncodedUnixNs`(uint64)，共 39 字节。

通用头布局：`magic(4) + version(1) + topicLen(2) + count(4)`，随后是 topic 字符串与点数据。每点固定 **20 字节**：

| 偏移 | 字段 | 类型 |
|---|---|---|
| 0 | `x` | float32 |
| 4 | `y` | float32 |
| 8 | `z` | float32 |
| 12 | `rgb` | uint32（打包 RGB） |
| 16 | `intensity` | float32 |

（`src/utils/backendRosClient.ts:104-136`）

ROS2 模式的 `/global_planner_node/grid_map` 还会使用 **CBOR** 压缩（约 65 MB，对比 base64 JSON 约 88 MB），magic 与 RPC 系列不同，按 `BinaryMessage` 解析。

## 附录 B：最小可运行示例

**Python（roslibpy）**

```python
import json, roslibpy

ros = roslibpy.Ros(host='127.0.0.1', port=9091)   # 或隧道转发后的地址
ros.run()

pub = roslibpy.Topic(ros, '/navigation/mission/request', 'std_msgs/msg/String')
mission = {
    "mission_id": "job-001",
    "steps": [{
        "type": "navigate",
        "target": {
            "id": "A", "frame_id": "map",
            "position": {"x": 1.2, "y": 0.4, "z": 0.0},
            "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0},
        },
    }],
}
pub.publish(roslibpy.Message({"data": json.dumps(mission, ensure_ascii=False)}))
```

**JavaScript（roslib）**

```js
import ROSLIB from 'roslib';
const ros = new ROSLIB.Ros({ url: 'ws://127.0.0.1:9091' });

const topic = new ROSLIB.Topic({
  ros, name: '/navigation/mission/status', messageType: 'std_msgs/msg/String',
  qos: { durability: 'transient_local', reliability: 'reliable', depth: 1 },
});
topic.subscribe((msg) => {
  const status = JSON.parse(msg.data);   // 注意：data 是字符串，需要二次解析
  console.log(status.mission_id, status.status, status.current_step);
});
```

**服务调用（Trigger）**

```jsonc
{"op":"call_service","id":"c1","service":"/navigation/mission/cancel",
 "type":"std_srvs/srv/Trigger","args":{}}
```

## 附录 C：排错速查

| 症状 | 优先检查 |
|---|---|
| 连不上桥 | 桥是否绑 127.0.0.1；`ss -ltnp` 看端口；ros_web 日志有无 `[rosbridge2] bootstrap failed, falling back to legacy rosbridge` |
| 订阅无数据 | 类型写法（`/msg/` 与否）；锁存话题 QoS；话题在另一栈（9090 vs 9091） |
| 任务无响应 | `data` 是否双重编码；`/navigation/move/status` 的 `stop_sources` |
| 车不动但任务 running | 急停/遥控接管/SDK 未连接；`connection_status` |
| 禁行区 reload 失败 | 未知键（白名单）；陈旧键未删除；`frame_id` 不是 `map`；zone 同时给了 corners 和 vertices |
| 点云解析失败 | 是否少了 fragment 聚合；是否把 RPC 帧当 JSON 解析 |
| 与页面互相抢控制 | 见第 10 节；改用 `/api/ros/ws` 网关以纳入租约 |

---

**变更说明**：本文档随 `ManagementInterfaceVersion` 维护。话题/服务默认值的权威来源是 `server/internal/config/config.go`，任务协议是 `server/internal/navigation/mission.go`，禁行区协议是 `server/internal/keepout/config.go`，网关协议是 `server/internal/rosbridge/gateway.go`。文档与代码不一致时以代码为准。
