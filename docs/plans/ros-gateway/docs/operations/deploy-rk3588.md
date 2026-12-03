# RK3588 真机部署与配置

> **状态**：维护中。适用于 RK3588 部署与运维人员。
> **环境**：ROS 2 Humble，`RMW_IMPLEMENTATION=rmw_cyclonedds_cpp`，`ROS_DOMAIN_ID=0`。
>
> [RK3588 网关映射](../reference/rk3588-gateway-mapping.md) · [ros_web ROS 2 接口契约](https://gitea.xiaosu.org.cn/xiaosu-robot/ros_gateway/src/branch/main/docs/reference/ros-web/ros2-interface-contract.md) · [后端接入要求](../integration/backend-integration-requirements.md)

本文只描述**已经由代码实现**的行为。标 ⚠ 的是尚未实现或需要部署侧补齐的部分，不要当成既有能力。

---

## 0. 部署形态与前提

| 项 | 要求 | 说明 |
| --- | --- | --- |
| ROS 发行版 | Humble | 与真机现网一致；网关二进制必须用 `--features humble` 编译 |
| ROS 域 | `ROS_DOMAIN_ID=0` | 与真机其他节点一致，否则 DDS 互相不可见 |
| RMW | `rmw_cyclonedds_cpp` | 混用 Fast DDS 通常无法发现对端 |
| LAN 监听 | TCP 8080（明文 ws） | 架构 §14.1；**不得存在 9090** |
| 隧道 | 出站 mTLS 到平台 | 证书由平台签发，本仓库不生成 |
| 运行用户 | 非 root（示例 `rosgw`） | 8080 是高位端口，无需 `CAP_NET_BIND_SERVICE` |

三种 ROS 后端的取舍：

| `ros_backend` | 编译要求 | 适用 | 代价 |
| --- | --- | --- | --- |
| `rclrs` | `--features humble` + ros2_rust 工作区 | **生产推荐** | 构建链重，需 bindgen + libclang |
| `cli` | 无（默认二进制即可） | 过渡联调 | 每条指令起一个 bash，延迟高 |
| `mock` | 无 | 纯协议测试 | 不接硬件，不可用于真机验收 |

---

## 1. 前置依赖

```bash
sudo apt update
sudo apt install -y \
  build-essential cmake git clang libclang-dev \
  python3-pip python3-vcstool python3-colcon-common-extensions \
  ros-humble-ros-base \
  ros-humble-geometry-msgs ros-humble-sensor-msgs ros-humble-nav-msgs \
  ros-humble-std-msgs ros-humble-std-srvs \
  ros-humble-rmw-cyclonedds-cpp
```

Rust 工具链：`rclrs 0.8` 的 MSRV 已**超过**仓库 `rust-toolchain.toml` 固定的 1.85.0，因此构建时必须覆盖：

```bash
export RUSTUP_TOOLCHAIN=stable
rustup toolchain install stable
rustup component add rustfmt clippy
```

仓库的 Phase B 脚本已内置该覆盖；手工构建时漏掉会看到依赖拒绝编译。

---

## 2. 构建（真机上）

### 2.1 为什么不能直接 `cargo build`

`gw-ros` 的 `rclrs` 依赖是 **path patch 到 ros2_rust 本地工作区**的 crate，标准消息 crate 也必须在真机上被真实 crate 覆盖。仓库 `.cargo/config.toml` 默认把标准消息指向本地 stubs：

```toml
[patch.crates-io]
sensor_msgs = { path = "crates/ros-stubs/sensor_msgs" }
geometry_msgs = { path = "crates/ros-stubs/geometry_msgs" }
std_msgs = { path = "crates/ros-stubs/std_msgs" }
std_srvs = { path = "crates/ros-stubs/std_srvs" }
nav_msgs = { path = "crates/ros-stubs/nav_msgs" }
```

stub 能编译通过，但**运行时不是真实 ROS 消息类型**。真机构建必须用 `--config` 覆盖到工作区生成物。

### 2.2 热工作区

脚本内部把仓库路径写死为 `/repo`，真机上做软链最省事：

```bash
sudo ln -sfn /home/ubuntu/ros_gateway /repo

export RUSTUP_TOOLCHAIN=stable
export ROS_DISTRO=humble
export ROS_FEATURE=humble
export WS=/home/ubuntu/gw_ws

bash /repo/scripts/run_p1_spike_phase_b.sh
```

该脚本会：

1. `apt` 安装依赖并保证 `stable` 工具链就绪；
2. clone `ros2_rust` 并按 `ros2_rust_humble.repos` 导入；
3. `colcon build` 构建不含 `rcl_smoke` 的依赖；
4. 修正 `rosidl_runtime_rs` 版本（生成物写 `0.6`，需改 `0.7`）；
5. 扫描 `install/**/share/**/rust/Cargo.toml` 并**重写**完整 `[patch.crates-io]`；
6. 构建 `rcl_smoke` 并跑 `gw-ros --features humble` 校验。

关键修正步骤单独摘出（手工流程时必须执行）：

```bash
find "$WS/install" -path '*/share/*/rust/Cargo.toml' -print0 \
  | xargs -0 -r sed -i 's/rosidl_runtime_rs = "0\.6"/rosidl_runtime_rs = "0.7"/g'
```

### 2.3 生成 patch 参数并构建网关

不要手写 crate 路径——Humble 缺 `service_msgs` 等包，硬编码会失败。用脚本自动生成：

```bash
cd /repo
source scripts/lib_cargo_patches.sh
build_cargo_patch_args    # 结果写入 PATCH_ARGS 数组

cargo build -p gw-bin --features humble --release "${PATCH_ARGS[@]}"
```

`build_cargo_patch_args` 会跳过 `rcl_smoke` 自身，并打印 patch 条数便于核对。

### 2.4 构建产物自检

```bash
# 示例配置用 file: 引用 SN，自检前先准备好该文件（产线由 provision 写入）
echo "XSR3126470000168" | sudo tee /etc/ros-gateway/device-sn

./target/release/ros-gateway --config config/rk3588-production.example.json --check-config
```

预期输出包含：

```text
ros-gateway 0.1.0
配置来源：config/rk3588-production.example.json
robot_id=XSR3126470000168 sn_source=file bind=0.0.0.0:8080 ... dev_mock=false ... ros_backend=rclrs ros_distro=humble ros_profile=rk3588 ...
编译 ROS 发行版：humble
配置检查通过（未监听端口）
```

若证书尚未安装，会多一行告警但**不阻塞**自检：

```text
警告：设备证书 /etc/ros-gateway/certs/device.crt 不存在，跳过身份自检；出站隧道将无法建立。
```

若出现下面任一错误，先修配置/编译参数，不要跳过：

| 报错 | 原因 |
| --- | --- |
| `配置 ros_distro=humble，但本二进制未启用 feature jazzy/humble` | 编译时漏了 `--features humble` |
| `配置 ros_distro=humble，但本二进制编译为 jazzy` | feature 选错 |
| `配置错误：wait_for_tunnel_keys 需要启用出站 tunnel` | 开了等密钥却没配 `tunnel` |
| `配置错误：未知配置字段: ...` | 字段名拼错（配置是严格校验，未知字段直接拒绝） |
| `配置错误：robot_id 解析失败: ...` | `env:` / `file:` 引用的变量或文件不可用 |
| `配置错误：robot_id=... 校验失败：...` | SN 长度/字符集/结构/校验位不合规 |
| `配置错误：... 属于 DEV 型号段` | 生产配置用了开发专用 SN |
| `配置错误：设备证书身份校验失败...` | 证书 `CN`/`SAN` 与 `robot_id` 不一致 |

---

## 3. 目录与安装

在仓库根目录执行以下命令。`/opt/ros-gateway/docs/` 保存部署和 SN 手册的现场副本，跨文档导航请使用仓库中的[文档中心](../README.md)。

```bash
sudo useradd --system --uid 10001 --home-dir /var/lib/ros-gateway --no-create-home rosgw
sudo install -d -m 0750 -o rosgw -g rosgw /var/lib/ros-gateway
sudo install -d -m 0755 /opt/ros-gateway/bin /opt/ros-gateway/docs /etc/ros-gateway

sudo install -m 0755 target/release/ros-gateway /opt/ros-gateway/bin/ros-gateway
sudo install -m 0644 docs/operations/deploy-rk3588.md /opt/ros-gateway/docs/
sudo install -m 0644 docs/operations/sn-provisioning.md /opt/ros-gateway/docs/
sudo install -m 0640 -o root -g rosgw config/rk3588-production.example.json \
  /etc/ros-gateway/gateway.json
```

设备 SN（产线 provision 写入，镜像不含）：

```bash
# 方式 A：provision 服务写文件，配置用 "robot_id": "file:/etc/ros-gateway/device-sn"
echo "XSR3126470000168" | sudo tee /etc/ros-gateway/device-sn
sudo chown root:rosgw /etc/ros-gateway/device-sn
sudo chmod 0640 /etc/ros-gateway/device-sn

# 方式 B：systemd 环境变量，配置用 "robot_id": "env:GW_ROBOT_SN"
sudo tee /etc/ros-gateway/env >/dev/null <<'EOF'
GW_ROBOT_SN=XSR3126470000168
EOF
```

SN 生成规则、校验位算法与证书绑定要求见 [`sn-provisioning.md`](sn-provisioning.md)。

证书（平台下发）：

```bash
sudo install -d -m 0750 -o rosgw -g rosgw /etc/ros-gateway/certs
sudo install -m 0640 -o rosgw -g rosgw platform-certs/device.crt /etc/ros-gateway/certs/
sudo install -m 0640 -o rosgw -g rosgw platform-certs/device.key /etc/ros-gateway/certs/
sudo install -m 0640 -o rosgw -g rosgw platform-certs/ca.crt     /etc/ros-gateway/certs/
```

---

## 4. 配置详解

以 `config/rk3588-production.example.json` 为模板。逐项说明**会改变安全行为**的字段：

### 4.1 身份与受众

```json
"robot_id": "env:GW_ROBOT_SN"
```

`robot_id` 同时是 JWT 的 `aud` 与设备证书绑定的身份，规范见 [`sn-provisioning.md`](sn-provisioning.md)。

- **不要**在镜像里写死 SN：批量刷同一镜像会带出重复身份。生产用 `env:GW_ROBOT_SN` 或 `file:/etc/ros-gateway/device-sn`。
- SN 必须是 16 位 Crockford Base32 + 两位 MOD 97-10 校验位；格式错误、校验位错误、`SN-UNCONFIGURED` 均拒绝启动。
- `dev_mock=false` 时禁止 `DEV` 型号段。
- 配置了出站 `tunnel` 时，网关会读取 `cert_path` 指向的证书，校验其 `CN`/`SAN` 派生的 SN 是否等于 `robot_id`，不一致直接退出。
- 填错时所有客户端鉴权都会失败，且网关不会提示"受众不匹配"，排查成本高。必须与平台登记的 SN 完全一致。

`--check-config` 会打印解析结果，可直接用于产线核对：

```text
robot_id=XSR3126470000168 sn_source=file bind=0.0.0.0:8080 ...
```

### 4.2 监听与模式

```json
"bind": "0.0.0.0:8080",
"mode": "LOCAL_ONLY"
```

- 生产保持 `LOCAL_ONLY`。远程运动需平台经隧道调 `/control/mode` 切到 `SHARED`。
- 启动即非 `LOCAL_ONLY` 会打告警；“上电默认安全”由部署侧保证，不要靠配置绕过。
- `tunnel_bind` 是**本地明文语义入口**，仅用于联调。生产保持 `null`。

### 4.3 鉴权验签器

生效顺序（`dev_mock` 只能开不能关）：

| 配置 | 生效验签器 | 后果 |
| --- | --- | --- |
| `dev_mock: true` | `MockVerifier` | 仅开发；生产必须为 `false` |
| `wait_for_tunnel_keys: true` | `RotatingJwtVerifier` | 密钥就绪前**全部拒绝**（fail-closed） |
| `jwks_path: "<file>"` | `JwtVerifier` | 从本地 JWKS 文件加载 |
| 三者都没有 | `DenyAllVerifier` | 能连上但永远鉴权失败 |

生产推荐 `dev_mock: false` + `wait_for_tunnel_keys: true`，即密钥完全依赖隧道下发。

⚠ 注意：`wait_for_tunnel_keys: true` **要求同时配置 `tunnel`**，否则启动即退出。

### 4.4 出站隧道

```json
"tunnel": {
  "endpoint": "platform.example:443",
  "cert_path": "/etc/ros-gateway/certs/device.crt",
  "key_path": "/etc/ros-gateway/certs/device.key",
  "ca_path": "/etc/ros-gateway/certs/ca.crt",
  "heartbeat_ms": 15000,
  "server_name": "platform.example"
}
```

- `endpoint` 必须含 `:port`，否则拒绝。
- `heartbeat_ms` 会被钳制到 `[1000, 60000]`。
- `server_name` 是 TLS SNI；平台用域名证书时必须填，否则握手失败。
- 连接失败按指数退避重连，不会退出进程。

隧道时序（代码实际行为）：

```text
网关 → 平台  {"op":"tunnel_hello","robot_id":"<SN>","firmware_version":"0.1.0","ros_profile":"rk3588","ros_distro":"humble"}
平台 → 网关  {"op":"tunnel_login_ack","ok":true}       # ok 非 true 则断开重连
平台 → 网关  {"op":"auth.keys","jwks":{...}}            # 安装验签公钥
平台 → 网关  {"op":"auth.revoke_keys"}                  # 吊销全部密钥
网关 → 平台  {"op":"ping","ts_ms":...}                  # 周期心跳
```

**隧道在线本身不构成任何 WS 业务授权**，客户端仍必须提交带 scope 的 token。

### 4.5 配额

```json
"limits": {
  "max_sessions": 4,
  "max_subs_per_session": 16,
  "min_throttle_ms": 100,
  "publish_hz": 20
}
```

均为正整数，填 0 会被拒绝。`min_throttle_ms` 是遥测下限，客户端请求更小的节流会被强制提升。

---

## 5. systemd

仓库的 `deploy/systemd/ros-gateway.service` 已包含 ROS 运行时环境。核心几点：

```ini
Environment=ROS_DOMAIN_ID=0
Environment=RMW_IMPLEMENTATION=rmw_cyclonedds_cpp
Environment=AMENT_PREFIX_PATH=/opt/ros/humble
Environment=LD_LIBRARY_PATH=/opt/ros/humble/lib:/opt/ros-gateway/lib
```

systemd 不会 source `setup.bash`。缺这些变量时 `rclrs` 在 `create_node` 阶段就失败。

如果 `rclrs` 来自本机工作区（而非装到 `/opt`），库里还有工作区的 `install/lib`。用 `EnvironmentFile` 覆盖，不要改 unit：

```bash
sudo tee /etc/ros-gateway/env >/dev/null <<'EOF'
LD_LIBRARY_PATH=/opt/ros/humble/lib:/opt/ros-gateway/lib:/home/ubuntu/gw_ws/install/lib
EOF
sudo chmod 0640 /etc/ros-gateway/env
```

unit 里已声明 `EnvironmentFile=-/etc/ros-gateway/env`，前置 `-` 表示文件缺失不报错。

### 5.1 使用 cli 后端时

`CliRos` 默认 source `/home/<user>/ros2_ws/install/setup.bash`。unit 的 `ProtectHome` 已设为 `read-only`（而非 `yes`），否则读不到 `/home`。若工作区路径不同，用环境变量覆盖：

```bash
# /etc/ros-gateway/env
GW_ROS_SETUP=source /opt/ros/humble/setup.bash; source /home/ubuntu/gw_ws/install/setup.bash; export ROS_DOMAIN_ID=0; export RMW_IMPLEMENTATION=rmw_cyclonedds_cpp
```

### 5.2 启用

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now ros-gateway
journalctl -u ros-gateway -f
```

启动成功的标志行：

```text
ros-gateway 0.1.0
配置来源：/etc/ros-gateway/gateway.json
robot_id=... mode=LOCAL_ONLY ... dev_mock=false ... ros_backend=rclrs ros_distro=humble ...
编译 ROS 发行版：humble
ROS：RclRos（distro=humble profile=rk3588 node=ros_gateway）
监听 ws://0.0.0.0:8080（受控 LAN，entry=lan role=b_online）；租约 TTL 5000 ms，控制 deadline 500 ms。
出站隧道 mTLS → platform.example:443（heartbeat=15000 ms）
```

危险信号：

| 日志 | 含义 |
| --- | --- |
| `警告：未配置 jwks_path，使用 DenyAllVerifier` | 鉴权配置未生效，所有客户端都会失败 |
| `警告：已启用 MockVerifier（开发模式）` | `dev_mock` 未关，禁止上生产 |
| `警告：启动模式为 SHARED，非 LOCAL_ONLY` | 上电即开放远程运动，违反默认安全 |
| `审计日志：<path>（每条 fsync）` | 正常：审计已落到本地文件，满足 I12 |
| `审计日志无法打开 <path>；audit_require_durable=true，拒绝启动` | 落盘目录不可写；修复属主/权限后重启，**不要**关掉严格模式绕过 |
| `警告：审计日志无法打开 <path>；回退到 stderr` | 严格模式未开启时的降级；生产配置应设为 `audit_require_durable=true` |

### 5.3 审计落盘（架构 I12）

生产配置必须同时给出 `audit_path` 与 `audit_require_durable: true`（见
`config/rk3588-production.example.json`）：

```json
{
  "audit_path": "/var/lib/ros-gateway/audit.log",
  "audit_require_durable": true
}
```

- 每条审计**独立 `fsync`**，不依赖页缓存，掉电最多丢正在写的那一行；
- 开启严格模式后，控制类操作（模式切换、租约获取、运动指令）**先落盘再执行**：
  写盘失败会直接拒绝该操作，不会出现"机器人动了但没有审计"；
- 文件为 JSON Lines，可直接用 `tail -f` / `jq` 排查；
- 轮转交给 `logrotate`（建议 `rotate 30` + `copytruncate`），本进程不自我轮转；
- 目录由 systemd `StateDirectory=ros-gateway` 创建，属主为服务用户。

### 5.4 监控限制

⚠ 进程**没有** HTTP 健康检查端点，文档中提到的 `readyz`/`healthz` 尚未实现。因此：

- 不要配 `WatchdogSec`（进程不实现 `sd_notify`）；
- 就绪探测只能靠 `systemctl is-active` + 日志关键字 + 业务层握手；
- `SIGTERM` 会先禁止新运动、补零速、再退出；`SIGKILL` 与崩溃依赖执行侧自身的 watchdog。

---

## 6. 防火墙与暴露面

```bash
sudo ufw allow from <受控 LAN 网段> to any port 8080 proto tcp
sudo ufw default deny incoming
```

必须验证**没有任何进程监听 9090**：

```bash
ss -lntp | grep -E ':9090\b' || echo "OK: 9090 未监听"
```

只要有一个进程监听 9090，架构约束 I1′ 即被破坏。上线前还要确认 `ros_web` / 部署清单里没有拉起 `rosbridge_server` 的项。

---

## 7. 真机验收

按 [RK3588 网关映射](../reference/rk3588-gateway-mapping.md#真机回归清单)中的步骤验收：

| # | 验证 | 期望 |
| --- | --- | --- |
| 1 | `ss -lntp \| grep 9090` | 无输出 |
| 2 | 鉴权后 subscribe `/zsibot/stand_status` | 有数据 |
| 3 | acquire 租约 → `ros2 topic echo /cmd_vel/manual` | 出现 `geometry_msgs/msg/Twist` || 4 | release / 断开 | 连续零速 + `set_manual_mode false` |
| 5 | LAN 调 `/jump` | `deny_scope`（技能仅隧道） |
| 6 | 本地手柄 + 远程租约 | 无持续抢写失控 |
| 7 | 遥测节流 | 不低于 100 ms |

⚠ `tests/stand_up_via_gateway.py` 使用 Mock 凭证并走 `tunnel_bind` 语义口，**仅适用于 `dev_mock=true` 的联调机**，不要在 `dev_mock=false` 的生产机上执行。

---

## 8. 已知缺口

| 缺口 | 影响 | 处置 |
| --- | --- | --- |
| 无健康检查端点 | 无法做就绪/存活探测 | 用日志关键字 + `systemctl is-active` |
| 无 OTA 升级通道 | 版本可上报，但升级仍需人工刷机 | `tunnel_hello` 已带 `firmware_version`，平台可据此编排灰度；OTA 通道待实现 |
| aarch64 构建无独立文档 | Phase B 脚本围绕 Docker amd64 编写 | 本文 §2 已给原生流程；脚本可直接复用 |
| `ros_profile` 白名单为编译期常量 | 现场增删话题需改代码重编 | 见 `gw_policy::PolicyConfig::rk3588` |
