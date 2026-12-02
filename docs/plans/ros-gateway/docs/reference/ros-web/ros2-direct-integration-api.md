# ROS2 原生节点接口文档（rclpy / rclcpp 直连机器人 ROS 图）

> **版本基线**：`ManagementInterfaceVersion = v0.1.29.38_20261120`（见 `server/internal/server/server.go:216`）
> **适用对象**：在自有程序里直接创建 ROS2 节点（rclpy / rclcpp），通过 DDS 与 **ROS2 模式**下的机器人 ROS 图收发话题、调用服务，不经过 ros_web 页面或其 HTTP 接口。
> **状态**：外部系统参考。双栈拓扑和 ros_web 协议见 [ROS 直连接口](ros-direct-integration-api.md)。本文聚焦原生节点的消息类型、QoS、字段和调用顺序。经 `ros_gateway` 接入时，参见[后端接入要求](../../integration/backend-integration-requirements.md)。
> **明确排除**：rosbridge（9091 / JSON op / fragment）、`/api/ros/ws` 自定义协议、RPC1/2/3 与 CBOR 帧、ROS1 专属的 `/localPlanner` 禁行区参数协议。

---

## 0. 前置：确认是 ROS2 图，且你的节点能加入

### 0.1 判定现场栈

| 依据 | 位置 | 取值 |
|---|---|---|
| 模式文件 | `~/.config/nav_ws/navigation_mode` | `ros2` / `ros1`；**文件缺失按 `ros1` 处理** |
| ros_web 状态接口 | `GET /api/software-update/components/navigation/status` | `activeMode` = `ros2`（`server/internal/server/navigation_update.go:76-77`） |
| 运行容器 | `docker ps` | ROS2 为 `nav_ws_ros2`；ROS1 为 `nav_ws` |

`activeMode` 与 `targetMode` 可能不同：前者是**当前在跑**的栈，后者是下次启动要用的栈。只看 `activeMode`。

机器人是**双栈双容器**，两个容器都保留，但同一时刻只有一个导航图在跑。**原生 ROS2 节点只能连到正在运行的那张 ROS2 图**；若现场其实是 `ros1`，你的节点会一直发现不到任何话题——这时不是网络问题，是栈选错了。

### 0.2 让节点加入同一张图

DDS 没有"端口"概念，能不能通取决于四件事，缺一不可：

| 条件 | 检查方式 |
|---|---|
| `ROS_DOMAIN_ID` 一致 | 机器人侧与接入方都 `echo $ROS_DOMAIN_ID`（默认 0；不同 domain 互不可见） |
| RMW 实现一致 | `echo $RMW_IMPLEMENTATION`（Fast DDS / CycloneDDS 混用通常无法发现） |
| 发现可达 | 同机器 / 同网段多播可达；跨网段需配单播 peer（Fast DDS 用 `ROS_STATIC_PEERS`，CycloneDDS 用 `CYCLONEDDS_URI`） |
| 防火墙放行 | DDS 用动态 UDP 端口，只放行固定端口通常不够 |

跨网段或多网卡是最常见的失败点：节点能起、`ros2 node list` 只看到自己。**能 ping 通不代表 DDS 能发现。**

### 0.3 自查三条命令

```bash
ros2 topic list            # 能否看到 /localization、/navigation/mission/status
ros2 node list             # 是否只看到自己的节点（只看到自己 = 发现失败）
ros2 topic info -v /navigation/move/status   # 看发布端 QoS，决定订阅端 QoS
```

### 0.4 原生节点与 ros_web 的关系

ros_web 的控制租约与准入建立在"经过它的请求"上（HTTP 层的 `motionControlMu`、网关层的 `beforeMotionGatewayCommand`）。**你的节点直接读写话题/服务，不经过这两处**，ros_web 会认为控制权空闲。所有安全保护都要自己实现（见第 5 节）。

---

## 1. 消息类型与 QoS 约定

### 1.1 类型表示

文档与表格统一用 ROS2 接口名 `pkg/msg/Type`、`pkg/srv/Type`；代码里对应：

```python
from std_msgs.msg import String, Bool, UInt32
from std_srvs.srv import Trigger, SetBool
from geometry_msgs.msg import PoseStamped, PoseWithCovarianceStamped, Twist
from nav_msgs.msg import Odometry, Path
from sensor_msgs.msg import PointCloud2
```

### 1.2 时间戳：`sec` / `nanosec`

`header.stamp` 是 `builtin_interfaces/Time`，字段为 `sec`、`nanosec`：

```python
goal.header.stamp.sec = 0
goal.header.stamp.nanosec = 0
```

不填则默认 0，等价于"不指定时刻"，通常没问题。**不要从 ROS1 代码里搬 `secs` / `nsecs`**——原生节点赋值不存在的属性会直接抛异常。

### 1.3 QoS：默认值就能收，锁存话题必须显式申请

ROS2 默认 QoS 为 `RELIABLE + VOLATILE + KEEP_LAST(10)`。对普通话题（位姿、速度、任务状态）直接默认订阅即可。

但以下话题是**锁存**的（`RELIABLE + TRANSIENT_LOCAL, depth 1`），晚加入的订阅者只有显式申请相同 durability 才能拿到最后一帧：

- `/navigation/move/status`（`src/utils/moveControl.ts:12`）
- 大多数 `/zsibot/*` 状态

```python
from rclpy.qos import QoSProfile, DurabilityPolicy, ReliabilityPolicy

latched = QoSProfile(
    depth=1,
    durability=DurabilityPolicy.TRANSIENT_LOCAL,
    reliability=ReliabilityPolicy.RELIABLE,
)
self.create_subscription(String, '/navigation/move/status', self.on_move, latched)
```

```cpp
// rclcpp 等价写法
auto latched = rclcpp::QoS(rclcpp::KeepLast(1))
                   .transient_local()
                   .reliable();
sub_ = create_subscription<std_msgs::msg::String>(
    "/navigation/move/status", latched, on_move);
```

**不匹配的表现是"完全收不到数据"，不是延迟**：durability / reliability 不兼容时 DDS 直接不建匹配，`ros2 topic echo` 默认也是 VOLATILE，所以排查时要用
`ros2 topic echo /navigation/move/status --qos-durability transient_local`。

### 1.4 大消息：没有分片，但要自己控带宽

原生节点没有分片机制，`sensor_msgs/PointCloud2` 会作为整条样本经 DDS 传输，单点约 20 字节、百万点即数十 MB：

- `/cloud_registered` 建议 2–5 Hz 节流；
- `/global_planner_node/grid_map` **一次性拉取**，不要持续订阅；
- 默认部署下点云面由 ROS1 图提供，**ROS2 图里是否有点云话题必须以 `ros2 topic list` 现场确认**；若没有，只能走 ros_web 的点云通道（见总览文档附录 A）。

---

## 2. 控制接口（全部会改变机器人行为）

> 每个接口都受第 5 节安全契约约束，建议先读第 5 节再写代码。

### 2.1 单目标点导航：`/cur_goal`

| 项 | 值 |
|---|---|
| 类型 | `geometry_msgs/msg/PoseStamped`（`--navigation-goal-message-type` 可改） |
| 坐标系 | `frame_id = "map"` |

字段结构：

```json
{
  "header": {"frame_id": "map", "stamp": {"sec": 0, "nanosec": 0}},
  "pose": {
    "position": {"x": 3.2, "y": -1.5, "z": 0.0},
    "orientation": {"x": 0.0, "y": 0.0, "z": 0.7071068, "w": 0.7071068}
  }
}
```

rclpy 构造（yaw → 四元数：`qz = sin(yaw/2)`、`qw = cos(yaw/2)`，同 `src/hooks/useRosConnection.ts:602-617`）：

```python
import math
from geometry_msgs.msg import PoseStamped

goal = PoseStamped()
goal.header.frame_id = "map"
goal.pose.position.x, goal.pose.position.y, goal.pose.position.z = 3.2, -1.5, 0.0
yaw = math.pi / 2
goal.pose.orientation.z = math.sin(yaw / 2)
goal.pose.orientation.w = math.cos(yaw / 2)
self.goal_pub.publish(goal)
```

**语义限制**：投递即忘。没有任务 ID、没有幂等、没有完成回调。要进度必须改走 2.3 的 mission，或自行靠 `/localization` 判断是否到达。生产用途不要用本接口。

### 2.2 初始位姿：`/initialpose`

| 项 | 值 |
|---|---|
| 类型 | `geometry_msgs/msg/PoseWithCovarianceStamped`（固定，`src/hooks/useRosConnection.ts:649`） |

```json
{
  "header": {"frame_id": "map", "stamp": {"sec": 0, "nanosec": 0}},
  "pose": {
    "pose": {
      "position": {"x": 0.0, "y": 0.0, "z": 0.0},
      "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0}
    },
    "covariance": [0.25,0,0,0,0,0, 0,0.25,0,0,0,0, 0,0,0.25,0,0,0, 0,0,0,0,0,0, 0,0,0,0,0,0, 0,0,0,0,0,0.0685]
  }
}
```

ros_web 前端用的 yaw 方差是 `0.06853892326654787`（`useRosConnection.ts:646`），只影响收敛速度，不是协议约束。

**与 HTTP 的区别**：发布 `/initialpose` 只对**当前运行中**的定位模块生效；`POST /api/initial-pose` 会写容器内 `LocalizationConfigPath` 的 YAML，重启后仍生效。要持久化必须走 HTTP。

### 2.3 任务：`/navigation/mission/request`

| 项 | 值 |
|---|---|
| 类型 | `std_msgs/msg/String`（**整包 JSON 塞在 `data` 里**，不依赖自定义 msg 包） |

`data` 内层（`server/internal/navigation/mission.go:19-48`）：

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

| 字段 | 必填 | 说明 |
|---|---|---|
| `mission_id` | ✅ | 非空字符串，建议全局唯一，用于状态关联与日志 |
| `steps` | ✅ | 至少 1 个 |
| `steps[].type` | ✅ | `navigate` 或 `speak` |
| `steps[].target` | navigate 必填 | `frame_id` 空则填 `"map"`；坐标必须有限（NaN/Inf 会被拒） |
| `steps[].target.id` / `name` | ❌ | 仅用于展示与日志 |
| `steps[].text` | speak 必填 | 由 `nav_mission` 转成 `/voice/tts_text` |

到点播报的官方写法是"navigate 之后紧跟一个 speak 步骤"；ros_web 的 `NewNavigateMission` 会把目标点 `description` 自动展开为独立 speak 步骤（`mission.go:71-77`）。

**校验发生在 `nav_mission` 一侧，没有 HTTP 400 可依赖**——字段写错的表现是"任务无响应"或 `rejected`。

### 2.4 立即停车：`/nav/move_command`

| 项 | 值 |
|---|---|
| 类型 | `std_msgs/msg/String` |
| 内容 | `data = "STOP"` |

这是导航层统一停车通道（导航任务、返航、回充、安全联锁都走它）。**绝不要发 `GO`**：ros_web 的安全停车逻辑刻意只发 STOP（`server.go:2044-2049`），GO 只能由人工遥操经 `/navigation/move/web` 恢复。

### 2.5 移动仲裁：`/navigation/move/web` + `/navigation/move/status`

| 项 | 值 |
|---|---|
| 命令话题 | `/navigation/move/web`，`std_msgs/msg/String`，`data = "GO"` / `"STOP"` |
| 状态话题 | `/navigation/move/status`，`std_msgs/msg/String`，**锁存** |
| 状态体 | `{"result":"GO"\|"STOP","stop_sources":["..."]}` |

`stop_sources` 列出当前阻止运动的来源（`src/utils/moveControl.ts:21-47`），是判断"为什么不动"的第一手信息，比翻日志快。

**与急停的关联**：ros_web 把"向 `/navigation/move/web` 发 STOP"与"调用 `/emergency_stop` / `/set_emergency_stop`"识别为人工急停，会触发 `Motion.SafetyStop()` 且**不占用控制租约**（`server/internal/server/motion.go:98-133`）。原生节点不继承这套判定，必须自己实现。

### 2.6 手动速度：`/cmd_vel/manual`、`/cmd_vel/auto`

| 项 | 值 |
|---|---|
| 类型 | `geometry_msgs/msg/Twist` |
| 手动遥操 | `/cmd_vel/manual` |
| 程序生成轨迹 | `/cmd_vel/auto` |

```json
{"linear":{"x":0.3,"y":0.0,"z":0.0},"angular":{"x":0.0,"y":0.0,"z":0.2}}
```

**前置条件**：先把速度仲裁切到手动模式，否则 SDK 可能忽略手动速度。ros_web 下发运动前正是这么做的（`src/hooks/useRosConnection.ts:525-549`、`server/internal/motion/motion.go:651`）：

```python
from std_srvs.srv import SetBool

# __init__ 里建一次客户端
self.set_manual_mode = self.create_client(SetBool, "/cmd_vel/set_manual_mode")

# 切换时：true 进手动，false 退出
req = SetBool.Request()
req.data = True
self.set_manual_mode.wait_for_service(timeout_sec=3.0)
self.set_manual_mode.call_async(req)
```

使用约束（照抄 ros_web 的实际行为）：

- **20 Hz 持续发布**（`PUBLISH_INTERVAL_MS = 50`，`src/components/VideoTeleopPanel.tsx:72`）；
- 结束 / 断开 / 异常时必须**显式补发零速** `{"linear":{"x":0,"y":0,"z":0},"angular":{"x":0,"y":0,"z":0}}`；
- 有限动作执行器：先起立（姿态变化不发非零速度）→ 申请手动模式 → 50 ms 周期发布；结束时 1 s 超时内补发**3 次**零速（`server/internal/motion/motion.go:590-597`），姿态切换前再补 1 次（`:551-554`）；
- 该执行器**不会自动退出手动模式**；何时退出由发起方决定；
- 退出手动模式：同一服务 `req.data = False`。

### 2.7 起立 / 趴下：`/stand_up`、`/lie_down`

| 项 | 值 |
|---|---|
| 类型 | `std_srvs/srv/Trigger`（无参数） |
| 响应 | `success` 只表示"是否被接受" |

动作耗时较长，**不要用服务响应判断"已经站好"**。真实状态订阅 `/zsibot/stand_status`（`std_msgs/msg/Bool`）。ros_web 的实现同样不等待完成，只在"当前姿态已等于目标"时跳过调用（`server/internal/motion/motion.go:543-571`）。

### 2.8 速度档位：`/zsibot/speed/{low,medium,high}`

| 项 | 值 |
|---|---|
| 服务 | `/zsibot/speed/low`、`/zsibot/speed/medium`、`/zsibot/speed/high`，`std_srvs/srv/Trigger` |
| 档位上限 | low 1.0、medium 2.0、high 3.7 m/s（`src/utils/sdkSpeedGear.ts:6-10`） |
| 当前档反馈 | `/zsibot/speed_level`，`std_msgs/msg/UInt32`，1/2/3 |
| 切换过程反馈 | `/zsibot/speed_level_status`，`std_msgs/msg/String` |

`/zsibot/speed_level_status` 取值为 `confirmed:low`、`switching:medium`、`queued:high`、`decelerating:low`、`timeout:high`、`unconfirmed:low` 或 `disconnected`。

**硬约束**：只有 `phase == "confirmed"` 且 `gear` 与当前档一致，才允许把速度目标提到该档上限；否则必须先降级等待（`sdkSpeedGear.ts:37-45`）。跳档直接发高速会被限速或拒绝。

### 2.9 平地 / 楼梯模式：`/general_mode`、`/stair_enter`

| 项 | 值 |
|---|---|
| 类型 | `std_srvs/srv/Trigger` |
| 当前模式 | `/zsibot/ctrl_mode`，`std_msgs/msg/UInt32`，**5 = general（平地）、7 = stair（楼梯）** |

（`src/utils/robotControlMode.ts:3-11`）楼梯切换属高风险动作，切换期间不要下发新导航目标。

### 2.10 回充：`/navigation/charge/*`

全部 `std_srvs/srv/Trigger`：

| 服务 | 含义 |
|---|---|
| `/navigation/charge/start` | 开始自动回充 |
| `/navigation/charge/cancel` | 取消回充 |
| `/navigation/charge/exit` | 退出回充状态 |
| `/navigation/charge/power_on` | 开启充电电源 |
| `/navigation/charge/power_off` | 关闭充电电源 |

ROS 侧是**下划线** `power_on`，ros_web 的 HTTP 路径是**连字符** `power-on`，不要混。

### 2.11 任务控制：`/navigation/mission/{pause,resume,cancel}`

- 类型：`std_srvs/srv/Trigger`；
- `cancel` 在"当前没有活动任务"时返回 `success:false` 且 message 含 `no active mission to cancel`——**这是正常情况**，不应视为错误（ros_web 内部 `cancelNavigationMissionForReplacement` 就把它当成功）。

### 2.12 语音

| 用途 | 接口 | 类型 |
|---|---|---|
| 播报任意文本 | publish `/voice/tts_text`，`data = "文本"` | `std_msgs/msg/String` |
| 重载语音程序 | call `/voice/reload` | `std_srvs/srv/Trigger` |

更新目标点文档后重载语音是标准动作（语音词条与目标点在同一配置文件里）。

### 2.13 SDK 连接控制

| 服务 | 类型 | 用途 |
|---|---|---|
| `/disconnect` | `std_srvs/srv/Trigger` | 断开 SDK 与机器人的控制连接 |
| `/cyvet/confirm_safe_release` | `std_srvs/srv/SetBool`，`data = true` | 安全释放确认 |

`/disconnect` 可能返回 `success:false` 且 message 含 `confirm_safe_release`，表示**必须先做安全释放确认再重试**（`src/utils/robotService.ts:25-38`）。这是两阶段流程，不是失败重试循环。

### 2.14 人工急停

ros_web 按**名字后缀**识别（`server/internal/server/motion.go:98-133`）：

- service 等于 `/emergency_stop`；
- 或以 `/emergency_stop`、`/set_emergency_stop` 结尾。

现场类型可能是 `std_srvs/srv/Trigger` 或 `std_srvs/srv/SetBool`，**接入前用 `ros2 service type /emergency_stop` 确认，不要猜**——派生出错误的 Request 类型会直接报错或调用失败。急停不是"发个话题"，而是服务 + 移动仲裁的组合。

---

## 3. 反馈接口（订阅）

| 话题 | 类型 | 用途 | 备注 |
|---|---|---|---|
| `/localization` | `nav_msgs/msg/Odometry` | 当前位姿 | `pose.pose.position` + `orientation`，`frame_id` 通常 `map` |
| `/zsibot/odom` | `nav_msgs/msg/Odometry` | 里程计 | 与定位独立，用于短时平滑 |
| `/zsibot/stand_status` | `std_msgs/msg/Bool` | 起立/趴下完成 | `true` = 站立 |
| `/zsibot/ctrl_mode` | `std_msgs/msg/UInt32` | 5 平地 / 7 楼梯 | 见 2.9 |
| `/zsibot/connection_status` | `std_msgs/msg/Bool` | SDK 连接健康 | 为 false 应立即停发速度 |
| `/zsibot/speed_level` | `std_msgs/msg/UInt32` | 当前档位 1/2/3 | 见 2.8 |
| `/zsibot/speed_level_status` | `std_msgs/msg/String` | 档位切换阶段 | `phase:gear` |
| `/zsibot/battery_power` | `std_msgs/msg/UInt32` | 电量百分比 | 默认类型 |
| `/zsibot/battery_info_json` | `std_msgs/msg/String` | 电池详细信息 JSON | 字段由 SDK 定义，原样透传 |
| `/zsibot/motor_temperature` | `std_msgs/msg/Float32MultiArray` | 电机温度数组 | 顺序对应电机编号 |
| `/zsibot/version` | `std_msgs/msg/String` | SDK / 硬件版本 | 纯文本 |
| `/cmd_vel/manual_mode` | 以 `ros2 topic info` 为准 | 手动模式是否生效 | ros_web 的 motion 执行器观察该话题（`server/internal/motion/telemetry.go:15`） |
| `/global_path` | `nav_msgs/msg/Path` | 全局路径 | 用于可视化 |
| `/navigation/mission/planned_path` | `nav_msgs/msg/Path` | 当前任务实际规划路径 | 跟随任务时订阅 |
| `/navigation/mission/status` | `std_msgs/msg/String` | 任务状态（见 4.3） | 进度与失败原因的关键来源 |
| `/cloud_registered` | `sensor_msgs/msg/PointCloud2` | 实时点云（FAST-LIO） | 默认由 ROS1 图提供，需现场确认；建议 2–5 Hz 节流 |
| `/global_planner_node/grid_map` | `sensor_msgs/msg/PointCloud2` | 静态栅格快照 | 同上，一次性拉取 |

### 3.1 位姿结构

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
  "twist": {"twist": {"linear": {"x":0,"y":0,"z":0}, "angular": {"x":0,"y":0,"z":0}}}
}
```

yaw 还原：`yaw = atan2(2*(w*z + x*y), 1 - 2*(y*y + z*z))`。

### 3.2 健康判据（建议基线）

| 判据 | 阈值建议 |
|---|---|
| `/localization` 无更新 | > 2 s 视为定位异常，暂停任务 |
| `/zsibot/connection_status` = false | 立即停发速度并停车 |
| 电量 < 15% | 不再接受新任务（与 ros_web 返航/回充策略同源） |
| `/zsibot/stand_status` 与期望不符 | 起立/趴下未完成，不要下发速度 |

阈值不是协议的一部分，按站点策略定；ros_web 的监控实现（电池、电机温度、点云活性、定位、SDK 连接）可作为参考基线。

---

## 4. 任务协议详解

### 4.1 为什么用 mission 而不是 `/cur_goal`

| 维度 | `/cur_goal` | `/navigation/mission/request` |
|---|---|---|
| 多目标点 | ❌ 一次一个 | ✅ 任意多步 |
| 到点播报 | ❌ | ✅ speak 步骤 |
| 进度反馈 | ❌ | ✅ 4.3 状态机 |
| 幂等 | ❌ | ⚠️ 见 4.4 |
| 失败原因 | ❌ | ✅ `message` 字段 |

### 4.2 构造与发布（注意双重编码）

外层是 `std_msgs/msg/String`，**内层 JSON 必须序列化成字符串放进 `data`**：

```python
import json
from std_msgs.msg import String

mission = {
    "mission_id": "job-001",
    "steps": [
        {"type": "navigate", "target": {
            "id": "A", "frame_id": "map",
            "position": {"x": 1.2, "y": 0.4, "z": 0.0},
            "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0}}},
        {"type": "speak", "text": "已到达A点"},
    ],
}
msg = String()
msg.data = json.dumps(mission, ensure_ascii=False)
mission_pub.publish(msg)
```

不要试图把 dict 直接赋给 `msg.data`（类型不符），也不要新增自定义字段。

### 4.3 状态：`/navigation/mission/status`

同样是字符串内嵌 JSON，订阅后需要再解析一次：

```python
import json

def on_status(self, msg):
    st = json.loads(msg.data)
    print(st["mission_id"], st["status"], st.get("current_step"))
```

内层字段：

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

`status` 取值（`server/internal/navigation/mission.go:9-17`）：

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

### 4.4 幂等、重发与替换

- mission **没有** `request_id` 幂等语义：同一个 `mission_id` 再发一次会被当作**新任务**尝试下发。重发前先确认状态不是 `running`。
- 替换任务必须**先 cancel 再 publish**，否则两个任务竞争：
  1. `call /navigation/mission/cancel`（`success:false` + `no active mission to cancel` 可接受）
  2. 等状态变为 `cancelled`（或超时 2–3 s）
  3. publish 新 mission
- 需要严格"同 ID 同参数不重复执行"只能用 ros_web 的 `POST /api/robot/motion`（磁盘幂等账本，同 ID 异参数返回 409 `IDEMPOTENCY_CONFLICT`）。

### 4.5 到点播报由谁执行

`speak` 步骤由 `nav_mission` 处理，它把 `text` 发到 `/voice/tts_text`。**播报不经过 ros_web**，第三方无需额外调用语音接口；自建编排时直接发 `/voice/tts_text` 效果等价。

### 4.6 常见失败

| 现象 | 原因 |
|---|---|
| 发布后完全无状态更新 | `data` 里不是合法 JSON 字符串；或话题被改名（第 9 节） |
| `rejected` | 坐标含 NaN/Inf、`steps` 为空、`mission_id` 为空 |
| 任务下发但机器不动 | `/navigation/move/status` 的 `stop_sources` 非空（急停、遥控接管、SDK 未连接） |
| 状态 `failed` 且 message 提到定位 | `/localization` 失效或初始位姿错误 |

---

## 5. 安全契约（原生节点必须自己实现）

ros_web 的准入与联锁只作用于**经过它**的流量。你的节点直连 DDS，意味着**所有保护都要自己补上**。以下行为建议 1:1 复刻。

### 5.1 单一控制者

ros_web 用一把 `motionControlMu` 串行化所有控制命令：`/api/navigation/*`、`/api/save-goals`、`/api/initial-pose`、`/api/robot/motion`，以及网关侧的 `/cmd_vel*`、`/navigation/*`、`/nav/*`、`/cur_goal`、`/initialpose` 与任意服务调用。冲突返回 `409 {"code":"BUSY","error":"Another Web control command is in progress"}`；有限动作期间其它控制被拒并提示 `Finite motion owns control through zero-speed cleanup`。

原生节点不经过该锁，必须在**自己这一侧**维护等价互斥：同一时刻只允许一个控制源；与 ros_web 页面/其他程序并存时，靠 `/navigation/move/status` 与运维约定协调（见第 7 节）。

### 5.2 速度指令的生命周期

- 20 Hz 持续发布；
- 停止、异常、断链、节点退出 → **显式补发零速**（不能指望"最后一条速度"被清掉）；
- 有限动作结束 → 1 s 超时内补发零速 **3 次**，避免最后一帧非零速度被消费（`server/internal/motion/motion.go:590-597`）；姿态切换前再补 1 次（`:551-554`）；
- 不退出手动模式就长时间不发指令，等于把车留在最后一条速度指令上——SDK 是否超时停车不可依赖。

### 5.3 停止链路

| 层级 | 手段 | 能否被程序解除 |
|---|---|---|
| 人工急停 | `/emergency_stop` 或 `/set_emergency_stop` 服务 | 需人工/明确指令 |
| 导航停车 | publish `/nav/move_command`，`data = "STOP"` | 恢复 GO 必须走 `/navigation/move/web` |
| 移动仲裁 | `/navigation/move/web` STOP + `stop_sources` | 由仲裁器统一裁决 |
| 安全联锁 | ros_web 的 `navigationSafetyInterlock` | 原生节点需自己实现 |

**禁止**：为让机器人动起来而绕过仲裁向 `/nav/move_command` 发 `GO`。这会解除上层安全停车，且没有对应日志。

### 5.4 先订阅，再下发

锁存话题漏了 `TRANSIENT_LOCAL` 会导致"节点重启后一直不知道机器人在不在动"；任务类操作则应**先订阅 `/navigation/mission/status` 再 publish**，否则可能错过第一个状态（尤其 `running` → `completed` 很快的场景）。

### 5.5 重试策略

| 操作 | 可安全重试 | 说明 |
|---|---|---|
| Trigger 服务 | ✅ | 但 `/navigation/charge/start` 等有副作用，重试前查状态 |
| publish `/cmd_vel/*` | ✅ | 幂等（速度指令天然覆盖） |
| publish mission | ⚠️ | 非幂等，先确认状态 |
| `/disconnect` | ⚠️ | 两阶段，见 2.13 |

---

## 6. 典型时序

### 6.1 单目标点导航并等待完成

1. 订阅 `/navigation/mission/status`（先订阅，避免错过）
2. 订阅 `/localization`（判断是否在移动）
3. publish 一个 navigate 步骤的 mission
4. 收到 `status=running` → 等待
5. `completed` → 结束；`failed` → 读 `message`；`rejected` → 修正参数，先 cancel 再重发

### 6.2 手动遥控

1. `call /cmd_vel/set_manual_mode`，`data = true`
2. 确认 `/cmd_vel/manual_mode` 为 true
3. 以 20 Hz publish `/cmd_vel/manual`
4. 松手/退出 → 连续补发 2–3 次零速，再 `set_manual_mode`，`data = false`

### 6.3 回充

1. `call /navigation/charge/start`
2. 进度看 `/navigation/mission/status` 与 `/zsibot/battery_info_json`
3. 中止 → `call /navigation/charge/cancel`
4. 离开充电桩 → `/navigation/charge/exit`（必要时配合 `power_off`）

### 6.4 急停与恢复

1. `call /emergency_stop`（或 publish `/navigation/move/web`，`data = "STOP"`）
2. 确认 `/navigation/move/status` 为 `STOP` 且 `stop_sources` 非空
3. 排除故障后，**由人工**通过 `/navigation/move/web`（`data = "GO"`）恢复
4. 程序中**不要**自动发 GO

---

## 7. 与 ros_web 并存

### 7.1 ros_web 看不到你

ros_web 的租约建立在"经过它的请求"上（HTTP 层 `motionControlMu`，`server.go:645-670`；网关层 `beforeMotionGatewayCommand`，`server/internal/server/motion.go:98-133`）。原生节点不经过这两处，后果：

- 页面手动遥控可能与你的节点同时下发 `/cmd_vel/manual`；
- 页面下发任务不会检测你的任务，反之亦然；
- ros_web 的有限动作执行器（`/api/robot/motion`）也会发布 `/cmd_vel/manual`。

### 7.2 协同建议（按优先级）

1. **部署期协调**：同一台机器人同一时刻只允许一个程序做主动控制，在运维层面登记；
2. **用仲裁信号对齐**：占用控制权时 publish `/navigation/move/web`（`data = "STOP"`）表示"当前不允许运动"；接管前先看 `/navigation/move/status`；
3. **把 ros_web 当唯一写入方**：配置类能力（地图、禁行区、任务包、限速）只通过 HTTP 写，避免两套写入源互相覆盖；
4. **只读订阅是安全的**：`/localization`、`/global_path` 不会与任何人冲突；
5. **需要严格互斥时**：改走 ros_web 的 HTTP/网关接口，让租约对你生效。

---

## 8. ROS2 模式下没有直连路径的能力

以下能力在 ROS2 图上没有对等话题/服务，原生节点拿不到；需要时调用 ros_web HTTP（默认 `http://<robot>:8000`，机器人部署常见 `8080`）：

| 能力 | 端点 |
|---|---|
| **禁行区**（ROS1 `local_planner` 参数 + `reload_keepout`，ROS2 无对应服务） | `/api/keepout/{state,submit,adopt,restore}`，或 `docker exec nav_ws` 走 ROS1 CLI |
| 地图列表/上传/删除/切换/云端备份 | `/api/maps*` |
| 任务包导入/导出/激活 | `/api/tasks*` |
| 路网文档 | `GET/POST /api/navigation/route-graph` |
| Mission 图 | `GET/POST /api/navigation/mission-graphs` |
| 目标点任务与循环播放列表 | `GET/POST /api/navigation/goal-tasks` |
| 定时调度（开始/切换/取消/暂停/恢复/跳过） | `/api/navigation/schedules/*` |
| 轨迹录制与下发 | `/api/navigation/trajectories*` |
| 限速（文件 `~/.config/zsibot/path_follow_max_speed`） | `GET /api/navigation/speed-limit` |
| 雷达外参 | `GET/POST /api/navigation/robot-extrinsic` |
| 当前定位（含新鲜度） | `GET /api/localization/current` |
| 初始位姿持久化 | `GET/POST /api/initial-pose` |
| 有限动作（幂等账本） | `POST /api/robot/motion` |
| 回充 / 返航 / 手动接管 / 导航重启 | `/api/navigation/{charge/*,return-home,manual-takeover,restart}` |
| 语音播报 HTTP 封装 | `POST /api/voice/announce` |
| 状态汇总 | `/api/{battery-power,battery-info,motor-temperatures,network-status,software-versions}` |
| 日志与诊断 | `/api/logs`、`/api/diagnostics/*` |
| rosbag / 建图 / OTA | `/api/rosbag/*`、`/api/mapping/jobs*`、`/api/software-update/*` |
| 相机/云台/音频/网络 | `/api/camera/*`、`/api/gimbal/*`、`/api/audio/*`、`/api/{cellular,wifi}/*` |

> 禁行区之所以必须绕开 ROS2 直连：它是一份 ROS 参数 + 一个 `reload_keepout` 服务（`server/internal/keepout/channel.go:20-24`），只在 ROS1 `local_planner` 里存在。ROS2 侧没有对应参数通道，必须走 HTTP（带快照与 checksum）或进 ROS1 容器操作。

---

## 9. 配置契约：话题名可能被改过

本文所有话题/服务名都是**默认值**（`server/internal/config/config.go:18-71`），ros_web 允许启动参数覆盖。接入方应把下表当契约来源，部署时逐项核对（与第 2/3 节对应）：

| 参数 | 默认值 |
|---|---|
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

---

## 附录 A：与 ROS1 原生节点的差异

| 项 | ROS1（rospy / roscpp） | ROS2 原生（rclpy / rclcpp） |
|---|---|---|
| 类型写法 | `geometry_msgs/PoseStamped` | `geometry_msgs/msg/PoseStamped`，代码 `from geometry_msgs.msg import PoseStamped` |
| 时间戳 | `header.stamp = rospy.Time.now()` | `builtin_interfaces/msg/Time`，字段 `sec` / `nanosec` |
| QoS | 无 | 必须匹配；锁存话题要 `TRANSIENT_LOCAL` |
| 发现 | ROS master（`ROS_MASTER_URI`） | DDS，看 `ROS_DOMAIN_ID` / RMW / 多播 |
| 命令行 | `rostopic` / `rosservice` / `rosparam` | `ros2 topic` / `ros2 service` / `ros2 param` |
| 禁行区 | `/localPlanner/keepout` + `reload_keepout` | **无直连路径**，走 HTTP |
| 节点生命周期 | `rospy.init_node` + `spin` | `rclpy.init` + `Node` + `spin` / `rclcpp::spin` |

---

## 附录 B：示例

### B.1 rclpy：任务客户端（发布 + 状态 + 取消）

```python
import json
import rclpy
from rclpy.node import Node
from rclpy.qos import QoSProfile, DurabilityPolicy, ReliabilityPolicy
from nav_msgs.msg import Odometry
from std_msgs.msg import String
from std_srvs.srv import Trigger


class MissionClient(Node):
    def __init__(self):
        super().__init__("mission_client")
        self.pub = self.create_publisher(String, "/navigation/mission/request", 10)
        self.create_subscription(String, "/navigation/mission/status", self.on_status, 10)
        self.create_subscription(Odometry, "/localization", self.on_odom, 10)
        self.cancel = self.create_client(Trigger, "/navigation/mission/cancel")

        latched = QoSProfile(
            depth=1,
            durability=DurabilityPolicy.TRANSIENT_LOCAL,
            reliability=ReliabilityPolicy.RELIABLE,
        )
        self.create_subscription(String, "/navigation/move/status", self.on_move, latched)

    def on_status(self, msg):
        st = json.loads(msg.data)
        self.get_logger().info(
            f"{st.get('mission_id')} {st.get('status')} step={st.get('current_step')}")

    def on_move(self, msg):
        self.get_logger().info(f"move={msg.data}")

    def on_odom(self, msg):
        p = msg.pose.pose.position
        self.get_logger().debug(f"pose=({p.x:.2f},{p.y:.2f})")

    def send(self, mission: dict):
        msg = String()
        msg.data = json.dumps(mission, ensure_ascii=False)
        self.pub.publish(msg)

    def cancel_mission(self):
        if not self.cancel.service_is_ready():
            self.cancel.wait_for_service(timeout_sec=3.0)
        return self.cancel.call_async(Trigger.Request())


def main():
    rclpy.init()
    node = MissionClient()
    node.send({
        "mission_id": "job-001",
        "steps": [{
            "type": "navigate",
            "target": {"id": "A", "frame_id": "map",
                       "position": {"x": 1.2, "y": 0.4, "z": 0.0},
                       "orientation": {"x": 0.0, "y": 0.0, "z": 0.0, "w": 1.0}},
        }],
    })
    try:
        rclpy.spin(node)
    except KeyboardInterrupt:
        pass
    finally:
        node.destroy_node()
        rclpy.shutdown()
```

### B.2 rclcpp：订阅锁存状态 + 调用 Trigger

```cpp
#include <rclcpp/rclcpp.hpp>
#include <std_msgs/msg/string.hpp>
#include <std_srvs/srv/trigger.hpp>

class MoveMonitor : public rclcpp::Node {
public:
  MoveMonitor() : Node("move_monitor") {
    auto latched = rclcpp::QoS(rclcpp::KeepLast(1)).transient_local().reliable();
    sub_ = create_subscription<std_msgs::msg::String>(
        "/navigation/move/status", latched,
        [this](std_msgs::msg::String::SharedPtr msg) {
          RCLCPP_INFO(get_logger(), "move=%s", msg->data.c_str());
        });

    cli_ = create_client<std_srvs::srv::Trigger>("/navigation/mission/cancel");
  }

  void cancel() {
    if (!cli_->wait_for_service(std::chrono::seconds(3))) {
      RCLCPP_WARN(get_logger(), "cancel service not available");
      return;
    }
    cli_->async_send_request(std::make_shared<std_srvs::srv::Trigger::Request>());
  }

private:
  rclcpp::Subscription<std_msgs::msg::String>::SharedPtr sub_;
  rclcpp::Client<std_srvs::srv::Trigger>::SharedPtr cli_;
};
```

### B.3 命令行自查

```bash
# 图与发现
ros2 topic list
ros2 node list
ros2 topic info -v /navigation/move/status   # 看 publisher 的 QoS

# 订阅任务状态（data 是内嵌 JSON 字符串）
ros2 topic echo /navigation/mission/status

# 服务类型别猜
ros2 service type /emergency_stop
ros2 service call /navigation/mission/cancel std_srvs/srv/Trigger

# 锁存话题要用匹配的 durability 才能看到历史帧
ros2 topic echo /navigation/move/status --qos-durability transient_local
```

---

## 附录 C：排错速查

| 症状 | 优先检查 |
|---|---|
| `ros2 topic list` 几乎为空 / 只有自己的节点 | `ROS_DOMAIN_ID`、`RMW_IMPLEMENTATION`、多播或单播 peer、防火墙；现场是否真在 `ros2` 模式 |
| 某个话题能列出但收不到数据 | 类型是否一致（同名不同包）；QoS 是否匹配（锁存话题）；发布端是否真的在发 |
| 只用 `ros2 topic echo` 看不到锁存状态 | echo 默认 VOLATILE，加 `--qos-durability transient_local` |
| `ros2 service list` 有服务但调用 hang | 服务端未就绪 / 类型不匹配（Trigger vs SetBool）/ 未设超时 |
| 任务无响应 | `data` 是否是 JSON 字符串；`/navigation/move/status` 的 `stop_sources` |
| 车不动但任务 running | 急停 / 遥控接管 / SDK 未连接；看 `connection_status` |
| 点云话题不存在 | 默认由 ROS1 图提供；`ros2 topic list` 确认，必要时走 ros_web 点云通道 |
| 与页面互相抢控制 | 见第 7 节；需要租约就改走 ros_web 接口 |
| `rejected` 反复出现 | `mission_id` 空、`steps` 空、坐标 NaN/Inf |

---

## 附录 D：上线检查清单

每次部署按顺序核对一遍：

1. `cat ~/.config/nav_ws/navigation_mode` = `ros2`；
2. `GET /api/software-update/components/navigation/status` 的 `activeMode` = `ros2`；
3. `ros2 node list` 能看到机器人节点（不只自己）；
4. `ros2 topic list` 核对第 2/3 节话题名，`ros2 service list` 核对第 2 节服务；
5. `ros2 topic info -v /navigation/move/status` 确认 QoS，订阅端能**立刻**拿到状态而不是等下一次变化；
6. `ros2 service type /emergency_stop` 确认类型（Trigger / SetBool）；
7. 单目标导航、急停、零速补发、节点重启后重新订阅各跑一遍；
8. 与 ros_web 页面同时操作一次，确认没有互相抢 `/cmd_vel/manual`。

---

**变更说明**：本文档随 `ManagementInterfaceVersion` 维护，仅覆盖 ROS2 原生节点视角。话题/服务默认值的权威来源是 `server/internal/config/config.go`，任务协议是 `server/internal/navigation/mission.go`。文档与代码不一致时以代码为准。
