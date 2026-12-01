# 隧道通道协议 · 平台端接入

**状态：** 维护中（协议契约，平台侧实现依据）。
**读者：** 平台后端 / 云侧开发者，以及需要对照实现的联调、测试人员。
**范围：** `ros-gateway` **主动**连接的出站 mTLS 隧道上的应用层协议——平台作为 TLS 服务端，需要实现的握手、登录、授权、业务分派、遥测接收、心跳与错误处理。
**不在范围：** 本机 LAN WebSocket 入口（面向现场客户端，平台不使用）见[后端接入要求](backend-integration-requirements.md)；能力清单的字段设计与演进记录见[能力清单与授权](capability-manifest.md)；设备侧 ROS 话题与服务语义见[RK3588 网关映射](../reference/rk3588-gateway-mapping.md)。

> 本文是**平台侧的单一实现依据**：所有平台必须实现的行为、所有平台会收到的帧，都在正文里给全。附录只写设备侧参数与已知边界，供排查问题时查阅。

---

## 1. 五分钟上手

### 1.1 数据流向

```text
   ┌──────────────────────┐                    ┌──────────────────────┐
   │        平台          │                    │      网关（设备）     │
   │  TLS 服务端（监听）  │◀──── TCP + TLS ───▶│  TLS 客户端（拨号）  │
   │  JSON 行协议         │      设备主动连出   │  出示设备证书         │
   └──────────────────────┘                    └──────────────────────┘
        握手：设备出示证书 → 平台校验 CA + SN，并核对 hello 的 robot_id
        登录：设备 tunnel_hello → 平台 tunnel_login_ack{ok:true}（第一行）
        授权：设备 capability_manifest → 平台 capability_ack{granted[]}
        稳态：平台下发业务帧 / 设备回 status + 推遥测 / 设备发 ping（平台回 pong）
```

方向约定：**设备（网关）永远是 TCP 客户端**，平台是监听方。平台不主动拨号，只接受设备连接。

本文路线：第 2 节是职责清单（可按此拆任务），第 3–5 节是建连与握手，第 6–8 节是帧契约，第 9–10 节是运维与错误处理，第 11–13 节是示例、骨架与自测。

### 1.2 六条硬约束（违反任一即不可用）

| # | 约束 | 违反后果 |
| --- | --- | --- |
| 1 | 登录后**第一行**必须是 `tunnel_login_ack`，且含紧凑写法 `"ok":true` 或 `"ok": true` | 设备立即断开并按退避重连 |
| 2 | 每个业务帧必须在 `capability_ack` 生效后才能成功；ack 之前设备零权限 | 所有业务帧回 `deny_scope` |
| 3 | 帧是**单行紧凑 JSON**，LF 结尾，≤1 MiB，顶层必须是对象 | 回 `malformed frame`（会话不断） |
| 4 | 设备的 `ping` 必须回 `pong` | 不会断链，但会少一次额外冲刷，本条之后的遥测要等到下一个心跳周期 |
| 5 | 判断结果只看 `status.code`，不要解析 `msg` 文案 | 文案随版本变化，解析会误判 |
| 6 | 一次会话的授权**不跨连接继承**，重连后必须重新 ack | 重连后业务全部 `deny_scope` |

### 1.3 一个完整的最小会话（照抄即可跑通）

```text
G→P {"op":"tunnel_hello","robot_id":"XSR3126470000168","firmware_version":"0.1.0","ros_profile":"rk3588","ros_distro":"humble"}
P→G {"op":"tunnel_login_ack","ok":true,"robot_id":"XSR3126470000168","uplink":"online"}
G→P {"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588","topics":[...],"services":[...],"extensions":[...]}
P→G {"op":"capability_ack","revision":"fnv1a:84ae266a5b320200","granted":["state.subscribe"]}
P→G {"op":"subscribe","id":"s1","topic":"/battery_state","throttle_rate":200}
G→P {"op":"status","level":"info","msg":"ok","id":"s1","data":{"topic":"/battery_state","throttle_ms":200}}
G→P {"op":"ping","ts_ms":1795766400123}
P→G {"op":"pong","ts_ms":1795766400124}
G→P {"op":"publish","topic":"/battery_state","msg":{"percentage":0.86}}
```

---

## 2. 平台侧职责清单

按实现顺序排列。每项都对应正文的某一节，可作为开发任务拆分的依据。

| # | 职责 | 不做的后果 | 章节 |
| --- | --- | --- | --- |
| P1 | 提供 TLS 监听端点，要求并校验设备客户端证书 | 无法建立会话；或无法确认设备身份 | 3.1 |
| P2 | 从证书中提取 SN，并与 `tunnel_hello.robot_id` 比对 | 设备身份可被冒用，注册表被投毒 | 3.2、3.3 |
| P3 | 校验 `robot_id` 已注册且状态为 `active` | 未注册设备拿到会话 | 3.3 |
| P4 | 按行读取 / 按行发送，处理 1 MiB 上限 | 大帧打断解析，或阻塞读循环 | 4 |
| P5 | 登录后第一行回 `tunnel_login_ack`（紧凑格式、3 s 内） | 设备断开并退避，长期不可用 | 5.2 |
| P6 | 接收 `capability_manifest`，按租户/工单裁剪后回 `capability_ack` | 设备零权限，业务全拒 | 5.4、6.4、6.5 |
| P7 | 实现 `subscribe` / `unsubscribe` / `publish` / `call_service` 四类业务帧的发送与 `status` 关联 | 无法控制设备，也无法确认指令是否生效 | 7 |
| P8 | 接收遥测 `publish` 帧并按 `topic` 分发 | 拿不到设备状态 | 8 |
| P9 | 每隔一个心跳周期回 `pong`；处理断链重连 | 遥测延迟升高；断链后长时间无设备 | 9 |
| P10 | 按 `status.code` 做重试/放弃决策，并记录审计 | 无脑重试导致误动作或风暴 | 10 |
| P11 | 支持 `auth.keys` / `auth.revoke_keys` 做 JWKS 下发与紧急吊销 | 无法轮换验签公钥，泄露后不能止损 | 6.6、6.7 |
| P12 | 重连后重走 P5–P6 | 重连后设备永久零权限 | 5.5 |

---

## 3. 传输与身份

### 3.1 TLS 端点要求

| 项 | 平台侧要求 |
| --- | --- |
| 协议版本 | TLS 1.2 及以上。设备侧为 rustls，支持的套件为常见 ECDHE + AES-GCM/ChaCha20 |
| 证书校验 | **必须** `CERT_REQUIRED`（mTLS），不接受匿名客户端 |
| 服务端证书 | 由设备信任的同一 CA 体系签发；`subjectAltName` 必须覆盖设备配置的 `server_name`（缺省为 `endpoint` 的主机名） |
| 客户端证书 | 设备证书，由平台体系签发与轮换；网关只消费 PEM，不签发 |
| 连接数 | 每台设备同一时刻只维持 **1 条**连接；设备侧是单线程顺序连接，不做并发多连 |
| 空闲 | 连接靠心跳保活；设备侧**不设**“心跳丢失即断开”，链路失效只由读写错误触发 |

实务提示：设备侧会把 `CA` 用作 `RootCertStore`，因此平台必须保证服务端证书链完整（含中间 CA），否则设备握手失败并进入退避重连。

### 3.2 设备身份载体

设备证书里必须能以以下任一形式承载 SN（设备侧启动时会自检，不一致则拒绝启动）：

- `CN=sn:<SN>` 或 `CN=<SN>`
- `SAN URI=sn:<SN>`（推荐，结构化、不与主机名混用）
- `SAN DNS=<SN>`（兼容旧 CA）

设备侧规则（了解即可，用于解释联调失败原因）：

- 多个载体解析出的 SN 必须彼此一致，否则设备拒绝启动（`Ambiguous`）。
- 证书里没有任何 SN 形态的身份 → 设备拒绝启动（`NoIdentity`）。
- 只有“看起来像 SN”的值才被采纳：长度 16、字符在 Crockford Base32 字母表（`0-9A-Z` 去掉 `I/L/O/U`）、且第 6–14 位（`YYWW` + 流水）全是数字。因此 `CN=ros-gateway-device` 这类主机名式身份会被忽略（不是报 mismatch）。

SN 归一化规则（两侧必须一致）：大写化，`I`/`L`→`1`，`O`→`0`，去掉 `-` `_` `:` 与空白。所以 `XS-R31-2647-00001-68` 与 `XSR3126470000168` 是同一个 SN。

### 3.3 应用层必须校验的四项

TLS 只证明“持有某张证书”，还不能证明“这台设备和这个 SN 是同一个”。握手通过后，平台必须按序确认：

1. **证书 = hello**：从对端证书提取的 SN，与首行 `tunnel_hello.robot_id` 完全一致（归一化后比较，忽略大小写与分隔符差异）。
2. **设备已注册**：`robot_id` 在 Registry 中存在且状态为 `active`；被停用/注销的设备不得建会话。
3. **版本可解析**：`firmware_version`（三段式语义化版本）与 `ros_profile` 必填，`ros_distro` 可能缺省。三者是灰度与回滚的唯一依据，至少要落库。
4. **顺序正确**：以上全部通过，才回 `ok:true`；随后才允许下发 `auth.keys` 与 `capability_ack`。

任一项失败：回 `{"op":"tunnel_login_ack","ok":false}`（不要求附带原因，设备不解析），并**立即关闭连接**；不要在下发拒绝后继续发送任何帧。

---

## 4. 帧与编码

### 4.1 行协议

- 传输单位是**一行一个 JSON 对象**，以单个 `\n`（LF）分隔。不是 WebSocket 帧，没有长度前缀。
- 必须紧凑单行：不能有裸换行，不能 pretty-print。字符串内的换行要转义。
- UTF-8。设备侧会 `trim` 行首尾空白，但平台不要依赖这一点。
- 平台发送时只写 `\n`；设备侧能容忍 `\r\n`，但不要养成习惯。
- **顶层必须是 JSON 对象**：数组、字符串、数字会被判为畸形帧。

### 4.2 大小与配额

| 项 | 值 | 平台侧含义 |
| --- | --- | --- |
| 单帧上限 | 1 MiB（去掉换行后的字节数） | 超过回 `malformed frame`，会话继续。导航任务类的超大 payload 需要自行控制 |
| 空行 | 忽略 | 不会触发任何回包 |
| 设备出站队列 | 每会话 16 帧 | 遥测积压时**丢帧**，不补发、不通知（见 8.2） |
| 平台收帧速率 | 设备侧无独立限流 | 但设备按行串行处理，高频无意义请求只会挤占自身心跳与遥测 |
| 订阅数 | 每会话 16 个 | 超限回 `quota` |

> 读取侧按行缓冲、没有流级硬上限：超长行会先被完整读入内存再被拒绝。因此“平台不会发超长行”是当前的隐式前提，不要把它当防护。

### 4.3 字段约定

| 约定 | 说明 |
| --- | --- |
| 命名 | 全部 snake_case，区分大小写（`ts_ms`、`throttle_rate`、`robot_id`） |
| 未知字段 | 被忽略。新增可选字段属于兼容变更，平台无需同步升级即可共处 |
| 未知 `op` | 严格拒绝，回 `unsupported_op`。不会被静默丢弃 |
| 字段顺序 | 由设备序列化器决定（当前按键名排序），不得依赖 |
| 时间 | `*_ms` 一律 Unix 毫秒（UTC），仅用于观测；设备内部超时用单调时钟，不看 `ts_ms` |
| `id` | **可选**的请求关联标识。平台带上则回显，不带则应答里没有 `id`；同一会话内由平台保证唯一 |
| 并发 | 设备按行串行处理，`status` 的产出顺序与请求到达顺序一致（遥测帧会穿插其中），但仍建议用 `id` 关联，不要只靠顺序 |

---

## 5. 会话生命周期

### 5.1 时序

```mermaid
sequenceDiagram
  participant G as 设备(网关)
  participant P as 平台

  G->>P: TCP + TLS（出示设备证书，SNI=server_name）
  G->>P: tunnel_hello {robot_id, firmware_version, ros_profile[, ros_distro]}
  P->>G: tunnel_login_ack {ok:true}          ← 必须第一行、3 s 内、紧凑格式
  G->>P: capability_manifest {schema, revision, profile, topics[], services[], extensions[]}
  P->>G: capability_ack {revision, granted[]} ← 生效前设备零权限
  Note over P,G: 登录确认之后，auth.keys / auth.revoke_keys 可在任意时刻下发
  loop 每个心跳周期
    G->>P: ping {ts_ms}
    P->>G: pong {ts_ms}
  end
  P->>G: subscribe / unsubscribe / publish / call_service
  G->>P: status {id, code|data}
  G->>P: publish {topic, msg}（遥测，单向无 id）
```

| 步骤 | 平台侧时限 | 备注 |
| --- | --- | --- |
| TLS 握手 | 由栈决定 | 失败设备会退避重连，不要靠“设备会立刻重试”做设计 |
| 读 `tunnel_hello` | 设备建连后立即写 | 平台应先读 hello 再决定是否继续 |
| 回 `tunnel_login_ack` | **3 s 内**，且必须是第一行 | 超时设备会走宽容路径继续（零权限），但不要依赖 |
| 收 `capability_manifest` | 设备登录成功后立即发一次 | 平台必须据此回 ack；可先落库再裁剪授权 |
| 回 `capability_ack` | 由平台决定，可重复 | 每次覆盖上一次，`granted:[]` 等于全部吊销 |

### 5.2 登录确认的格式陷阱（最容易踩的坑）

设备对**原始行做文本匹配**，不是先把 JSON 解析出来再比较。判定条件是两个子串：

- 行内包含 `tunnel_login_ack`
- 行内包含 `"ok":true` 或 `"ok": true`（冒号后**最多一个**空格）

下列写法都会被判成“登录被拒”，设备立刻断开并退避重连：

| 写法 | 结果 |
| --- | --- |
| `{"op":"tunnel_login_ack","ok":true}` | ✅ |
| `{"op":"tunnel_login_ack","ok": true}` | ✅ |
| `{"op":"tunnel_login_ack","ok" : true}` | ❌ 冒号前有空格 |
| `{"op":"tunnel_login_ack","ok":  true}` | ❌ 两个空格 |
| `{"op":"tunnel_login_ack","ok":True}` | ❌ Python 风格大写 |
| 多行美化后的 JSON | ❌ 首行不含完整对象 |

结论：**用标准序列化器输出紧凑单行**，例如 Python `json.dumps(obj, separators=(",", ":"))`。不要手工拼接，也不要对登录帧做美化输出。

两个补充事实：

- 运行期（非首行）再发不紧凑的 `tunnel_login_ack` 且 `ok` 为假，**不会断链**，只回一条 `status{code:"unauthenticated",msg:"platform login rejected"}`，会话继续。不要把“发拒绝就能踢掉设备”当作控制手段。
- 3 s 内没收到确认时，设备会记录日志并继续会话、照常上报清单。这是宽容路径；此时平台若仍回 ack，设备会正常装载授权，但不应把它当正常流程。

### 5.3 平台侧会话状态机

```text
TLS_DONE
  └─(读到 hello，SN/注册/版本校验通过，回 ok:true)→ LOGGED_IN
        └─(收到 manifest，回 capability_ack)→ GRANTED
              └─(收到新的 capability_ack)→ GRANTED（覆盖）
              └─(granted=[])→ LOGGED_IN（零能力，业务帧全 deny_scope）
  (校验不通过 → 回 ok:false 并关闭)
  (读写失败 / 对端关闭 / 平台主动踢下线 → CLOSED，等设备重连)
```

### 5.4 授权装载（`capability_ack`）规则

| 情况 | 设备行为 |
| --- | --- |
| `granted` 缺失 / 不是数组 / 元素不是字符串 | 拒绝，回 `status{code:"unsupported_op",msg:"capability ack rejected"}`，授权不变 |
| `revision` 与本次会话上报的不一致 | 拒绝，回 `status{code:"internal",msg:"capability ack rejected"}`，授权不变。平台应重读清单后重发 |
| `revision` 缺省 | 按“设备当前清单”装载，设备日志有告警。**不建议**省略 |
| `granted` 含未知 scope 名 | 忽略该条并记日志，其余生效（契约漂移不阻断会话） |
| 每次都覆盖 | `granted:[]` 等于立刻吊销全部能力 |

生效值 = `granted ∩ 角色上限`。隧道会话固定为 `Role::Server`，其上限是全集，因此实际等于 `granted`。

### 5.5 重连后必须重做

设备断线后会自动重连（退避见 9.2）。**新连接是全新会话**：

- 新 `tunnel_hello`、新 `capability_manifest`（`revision` 可能因设备侧话题/服务变化而变）
- 平台必须重新回 `capability_ack`，不能假设沿用旧授权
- 已建立的订阅全部消失，需要重新 `subscribe`
- 旧 `generation` 全部作废，运动必须重新 `acquire`

---

## 6. 控制帧参考

### 6.1 帧目录（平台视角）

| 方向 | `op` | 平台要做什么 |
| --- | --- | --- |
| 设备 → 平台 | `tunnel_hello` | 读，做身份校验 |
| 平台 → 设备 | `tunnel_login_ack` | 发，第一行，`ok:true` |
| 设备 → 平台 | `capability_manifest` | 读，落库 + 裁剪 + 回 ack |
| 平台 → 设备 | `capability_ack` | 发，可重复 |
| 平台 → 设备 | `auth.keys` | 发，需关联 `status` |
| 平台 → 设备 | `auth.revoke_keys` | 发，需关联 `status` |
| 设备 ↔ 平台 | `ping` / `pong` | 收 `ping` 回 `pong`；平台一般不必主动发 `ping`（发了设备也会回 `pong`，见 8.2） |
| 平台 → 设备 | `subscribe` / `unsubscribe` / `publish` / `call_service` | 发，需关联 `status` |
| 设备 → 平台 | `publish` | 收，遥测，无 `id` |
| 设备 → 平台 | `status` | 收，业务应答 |

设备对以下 `op` 的处理（平台不要发）：

| `op` | 设备行为 |
| --- | --- |
| `auth` | 拒绝：`status{code:"unsupported_op",msg:"mtls session active"}` |
| `capability_manifest`（平台发） | 拒绝：`unsupported_op` / `op not supported` |
| `advertise*`、`fragment`、`png`、`cbor-raw`、`send_action_goal`、`cancel_action_goal` | 拒绝：`unsupported_op` |
| `tunnel_hello_ack`、`tunnel_hello`、`pong` | 静默忽略（除 `pong` 外的两个不能作为登录后首行） |

### 6.2 `tunnel_hello`（设备 → 平台）

```json
{"op":"tunnel_hello","robot_id":"XSR3126470000168","firmware_version":"0.1.0","ros_profile":"rk3588","ros_distro":"humble"}
```

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `robot_id` | string | 是 | 设备 SN，16 位，与证书身份同源 |
| `firmware_version` | string | 是 | 网关软件版本，三段式语义化版本（如 `0.1.0`） |
| `ros_profile` | string | 是 | `spike` 或 `rk3588`，决定设备启用的话题/服务白名单 |
| `ros_distro` | string | 否 | `jazzy` 或 `humble`；未编译 ROS 后端时**整个键省略**（不是 `null`） |

平台侧用法：这是版本矩阵、灰度、回滚决策的唯一入口；建议按 `firmware_version` + `ros_profile` 建立兼容矩阵，不兼容时可以在登录阶段直接拒绝（`ok:false`），而不是等到业务帧失败。

### 6.3 `tunnel_login_ack`（平台 → 设备）

```json
{"op":"tunnel_login_ack","ok":true,"robot_id":"XSR3126470000168","uplink":"online"}
```

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `ok` | bool | 是 | `true` 继续；`false` 设备断开并退避重连 |
| `robot_id` | string | 否 | 回显，便于两侧日志对齐 |
| `uplink` | string | 否 | 设备当前不使用，可省略 |
| `ts_ms` | number | 否 | 仅观测 |

硬要求：登录后**第一行**、3 s 内、`ok:true` 用紧凑写法（见 5.2）。

### 6.4 `capability_manifest`（设备 → 平台）

```json
{"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588",
 "topics":[{"name":"/battery_state","type":"sensor_msgs/msg/BatteryState","dir":"read","scope":"state.subscribe","present":true}],
 "services":[{"name":"/stand_up","type":"std_srvs/srv/Trigger","scope":"body.stand","entry":"tunnel","present":null}],
 "extensions":[{"id":"motion","available":true},{"id":"nav","available":true},{"id":"voice","available":true},
               {"id":"charge","available":true},{"id":"skills","available":true}]}
```

| 字段 | 说明 |
| --- | --- |
| `schema` | 契约版本，当前 `1`。不兼容变更才递增，平台应据此分支 |
| `revision` | 对规范化条目序列的 FNV-1a 摘要，格式 `fnv1a:<16 hex>`；与条目顺序无关，内容变化即变化 |
| `profile` | 与 `tunnel_hello.ros_profile` 一致，不参与摘要 |
| `topics[].type` / `services[].type` | ROS 消息/服务类型；**可能缺省**（静态表未覆盖该名字时不猜测）。缺省时仍可订阅/调用，只是平台拿不到类型 |
| `topics[].dir` | `read`（设备推送）/ `write`（平台可发布） |
| `topics[].scope` / `services[].scope` | 该条目需要的能力位；多位用 `+` 连接，`-` 表示不需要能力 |
| `services[].entry` | `lan`（本机与隧道都可调）/ `tunnel`（仅隧道可调） |
| `present` | `true` 在场 / `false` 明确缺失 / `null` **未探测** |

`extensions` 固定 5 项，由 profile 推导：`motion` 恒 `true`；`nav` / `voice` / `charge` / `skills` 仅 `rk3588` 为 `true`。

平台侧用法：

- 把 `topics` / `services` 当作**可授权范围**的候选集，按租户/工单裁剪出 `granted`。
- `present:null` **不等于不可用**，只能当“暂无证据”，不要据此禁用能力或拒绝授权。
- `revision` 原样回显到 `capability_ack`，避免用旧清单的授权造成提权或降权错配。
- 摘要规则与演进记录见[能力清单与授权](capability-manifest.md)。

### 6.5 `capability_ack`（平台 → 设备）

```json
{"op":"capability_ack","revision":"fnv1a:84ae266a5b320200","granted":["state.subscribe","control.mode","body.stand"]}
```

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `revision` | string | 强烈建议 | 回显设备上报值；缺失时设备按当前清单装载并告警 |
| `granted` | string[] | 是 | 授予的 scope 名；必须是字符串数组 |

规则与拒绝语义见 5.4。scope 与操作的对应关系见 6.10。

> 注意：`granted` 是**能力位**，不是资源清单。授予 `motion.command` 不会自动放行任意话题；资源还必须在设备 profile 白名单内（见 7.2 的失败码矩阵）。

### 6.6 `auth.keys`（平台 → 设备，JWKS 下发）

```json
{"op":"auth.keys","jwks":"{\"keys\":[{\"kty\":\"EC\",\"crv\":\"P-256\",\"kid\":\"k1\",\"x\":\"...\",\"y\":\"...\"}]}"}
```

| 字段 | 类型 | 必填 | 说明 |
| --- | --- | --- | --- |
| `jwks` | string | 是 | **JSON 字符串**（转义后的 JWKS 文本），不是嵌套对象 |

平台必须遵守：

- 这是**全量替换**：设备用新集合整体替换信任密钥环，不支持增量合并。轮换时必须一次下发“当前 + 下一把”的完整集合。
- 至少包含 JWT 验签公钥；PoP 校验按 token 的 `cnf.jkt` 在同一环中查找。
- 只下发公钥成员；含 `d` 等私钥字段属于严重错误。
- 返回：成功 `status`（`data:{}`）；解析失败 `status{code:"unauthenticated",msg:"invalid jwks"}`，**原有集合保持不变**；缺 `jwks` 字段 `status{code:"unsupported_op",msg:"missing jwks"}`。
- 设备若开启 `wait_for_tunnel_keys`，在收到第一个有效 JWKS 之前，本机 LAN 的 JWT 鉴权**全部失败**（fail-closed）。因此首装流程必须先完成一次 JWKS 下发。

### 6.7 `auth.revoke_keys`（平台 → 设备，紧急吊销）

```json
{"op":"auth.revoke_keys"}
```

清空信任密钥：此后所有**新建**的 JWT 鉴权失败；已建立的 LAN 会话不会被立即切断（已验签通过的继续有效直到会话结束）。仅用于密钥泄露等紧急场景，恢复需重新下发 `auth.keys`。设备恒回 `status`（`data:{}`）。

> 这是“清空全部验签公钥”的粗粒度操作，**不等价于**逐 token / 单主体的撤销。生产需要单点撤销时应自建撤销列表并在 JWT 校验层实现。

### 6.8 `ping` / `pong`

```json
{"op":"ping","ts_ms":1795766400123}
{"op":"pong","ts_ms":1795766400124}
```

- 设备每个心跳周期主动发 `ping`（默认 15 s，可配 1–60 s），**并在同一时刻把积压的遥测写往 TLS**。
- 平台收到 `ping` 必须回 `pong`。`ts_ms` 可回填收到时刻；设备当前不校验该值。
- 平台回 `pong` 有一个副作用：**设备处理完这行入站帧后会再冲刷一次遥测队列**。所以及时回 `pong` 能让遥测尽快送达（见 8.2）。
- 设备不设“心跳丢失即断开”；链路失效只由读写错误触发。因此平台侧可以用连接读写异常 + 自己的业务超时来判断设备离线，不要等设备主动断。

### 6.9 `status`（设备 → 平台，业务应答）

```json
{"op":"status","level":"info","msg":"ok","id":"sub-1","data":{"topic":"/battery_state","throttle_ms":200}}
{"op":"status","level":"error","msg":"deny_scope","code":"deny_scope","id":"sub-1"}
```

| 字段 | 说明 |
| --- | --- |
| `level` | `info` 成功 / `error` 失败 |
| `msg` | 人类可读文本。**不要用它做判定**：业务拒绝时通常等于 `code`，但协议层错误用固定短语（见 7.7）、`capability_ack` 拒绝固定为 `capability ack rejected` |
| `code` | 仅 `error` 出现；稳定枚举，见第 10 节 |
| `id` | 回显请求 `id`；平台未带则省略 |
| `data` | 仅成功出现；结构随 op 不同（各 op 章节已给） |

### 6.10 scope → 操作映射

`granted` 中可被设备识别的 scope 名（其余一律按未知忽略）：

| scope | 放行的操作 |
| --- | --- |
| `state.subscribe` | `subscribe` / `unsubscribe` |
| `motion.command` | `publish /cmd_vel_limited`、`/cmd_vel/zero`、`/stop` |
| `motion.acquire` | `/control/lease/acquire`、`/control/lease/release` |
| `motion.speed` | 档位类服务（`/zsibot/speed/*`、`/path_follow/*`） |
| `control.mode` | `/control/mode` |
| `body.connect` / `body.stand` / `body.lie` / `body.skill` | `/connect`、`/stand_up`、`/lie_down`、技能类服务 |
| `nav.mission` | 导航任务写话题与 `pause/resume/cancel` |
| `nav.charge` | 充电相关服务 |
| `voice.control` | 语音服务 |
| `hmi.alarm` | 报警 / 按键服务 |
| `network.cellular` / `network.wifi` | 网络配置服务（设备当前恒回 `unsupported_op`） |
| `auth.revoke` | `/auth/revoke`（设备当前恒回 `unsupported_op`） |
| `state.read` | 当前**没有**任何 op 消费；授予与否不改变行为 |

---

## 7. 业务帧参考

业务帧与设备的本机入口同构（rosbridge v2.1.0 受限子集），平台只需实现这四类。

### 7.1 判定链（理解它才能读懂失败码）

```text
① op 分类        允许的只有 subscribe / unsubscribe / publish / call_service
② 推导所需 scope  由 topic / service 名字决定；查不到 → deny_scope
③ 授权闸门        granted 是否包含该 scope
④ 业务层          资源白名单 → 入口属性 → 模式 / 联锁 / 租约
```

两个层次的职责是分开的：②③只回答“你有没有这个能力位”，④才回答“这个资源此刻能不能动”。因此同一个请求可能先因③被拒（`deny_scope`），也可能越过③后在④被拒（`not_found` / `mode_locked` / `interlock` / `lease_invalid`）。

所需 scope 的推导：

| op | 所需 scope |
| --- | --- |
| `subscribe` / `unsubscribe` | `state.subscribe` |
| `publish` | 由目标话题决定（`/cmd_vel_limited` → `motion.command`） |
| `call_service` | 由目标服务决定（`/control/mode` → `control.mode`） |

### 7.2 失败码矩阵

| 失败原因 | `subscribe` | `publish` | `call_service` |
| --- | --- | --- | --- |
| 名字查不到所需 scope（未知话题/服务） | — | `deny_scope` | `deny_scope` |
| 名字在白名单外 | `not_found` | `deny_scope` | 有 scope 映射 → `not_found`；无映射 → `deny_scope` |
| scope 不足 / 入口不允许 | `deny_scope` | `deny_scope` | `deny_scope` |
| 模式禁止 | — | `mode_locked` | `mode_locked`（仅运动类服务） |
| 充电联锁生效 | — | `interlock`（仅 `/cmd_vel_limited`） | — |
| 订阅数超限 | `quota` | — | — |

由此得到三条实用结论：

- `publish` **永远不会**返回 `not_found`：名字写错和没权限都收敛成 `deny_scope`。遇到它要同时怀疑两件事，先对照 `capability_manifest` 再决定是改名还是申请授权。
- `subscribe` 的 `not_found` 只在**已有** `state.subscribe` 时才会出现；连该 scope 都没有时一律 `deny_scope`。
- `call_service` 的两个码含义不同：`not_found` = 这个服务设备没有实现（或不在该 profile 白名单）；`deny_scope` = 这个服务没有 scope 映射，或入口/角色不允许。

此外，上表只覆盖**判定层**的拒绝原因。三类 op 都可能返回 `internal`：目标话题/服务转发到 ROS 失败、或控制类操作审计落盘失败。它表示“设备内部出问题”，与权限无关，按 10.1 的处理方式记录并告警。

### 7.3 `subscribe` / `unsubscribe`

```json
{"op":"subscribe","id":"s1","topic":"/battery_state","throttle_rate":200}
{"op":"unsubscribe","id":"s2","topic":"/battery_state"}
```

| 字段 | 说明 |
| --- | --- |
| `topic` | 以 `/` 开头，≤256 字节，不含空白/控制字符 |
| `throttle_rate` | 请求的最小推送间隔（毫秒）。**只能被收紧**：实际值 = `max(请求值, 设备下限)`，设备下限默认 100 ms |

成功应答：

```json
{"op":"status","level":"info","msg":"ok","id":"s1","data":{"topic":"/battery_state","throttle_ms":200}}
{"op":"status","level":"info","msg":"ok","id":"s2","data":{"topic":"/battery_state","removed":true}}
```

平台需要知道的语义：

- 订阅面 = 白名单 ∩ 设备已实现的转发。订阅一个设备没实现的只读话题会得到 `not_found`，不会出现“订阅成功但永远没数据”。
- `unsubscribe` **不校验白名单**：只要有 `state.subscribe`，任意合法名字都返回 `ok`，`removed` 表示是否真的存在。清理阶段不会因改名而卡住。
- 单会话最多 16 个订阅，超出 `quota`。重复订阅同一话题只更新 `throttle_rate`，不叠加。
- 会话断开时订阅自动回收，平台无需显式清理。
- 订阅成功 ≠ 立即可收到数据：要等下一个遥测 tick（50 ms）+ 节流窗口 + 一次冲刷（见 8.2）。

### 7.4 `publish`：运动指令 `/cmd_vel_limited`

```json
{"op":"publish","id":"p1","topic":"/cmd_vel_limited","msg":{"linear":{"x":0.1},"angular":{"z":0.0},"generation":7}}
```

| 字段 | 说明 |
| --- | --- |
| `msg.linear.x` | 线速度（m/s），缺省 0；非数值按 0 处理 |
| `msg.angular.z` | 角速度（rad/s），缺省 0；非数值按 0 处理 |
| `msg.generation` | **必填**，租约代次，必须是**非负整数**（小数/字符串/负数都等同“缺失”）；缺失或过期 → `lease_invalid` |

成功应答：

```json
{"op":"status","level":"info","msg":"ok","id":"p1","data":{"topic":"/cmd_vel_limited","linear_x":0.1,"angular_z":0.0,"generation":7,"deadline_ms":500}}
```

必须理解的六条运动语义：

1. **模式**必须允许外部运动（`SHARED` / `SERVER_ONLY`），否则 `mode_locked`。但见 7.6 的租约规则——实际可用的只有 `SHARED`。
2. **充电联锁**生效时返回 `interlock`，不可绕过，只能等设备状态变化。
3. **数值必须有限**（NaN/Inf → `unsupported_op`）。
4. **每收到一条就立刻下发一次**，设备没有内部补发频率。平台要连续运动就必须按 **10–20 Hz** 持续发；低于 2 Hz 会被 watchdog 补零打断。
5. **指令有效期 500 ms**：超过 500 ms 没有新指令，设备补 3 帧零速（间隔 50 ms）。所以“发一条就停手”等价于 500 ms 后自动停车，不需要再调 `/cmd_vel/zero`。
6. **租约 5 s 到期、且没有续约接口**：单次连续运动上限约 5 s，详见 11.3。

### 7.5 `publish`：导航 / 位姿写路径（仅 `rk3588`）

`/navigation/mission/request`、`/navigation/move/web`、`/initialpose` 等按 `msg` 原样透传到设备话题，不走租约代次：

```json
{"op":"publish","id":"n1","topic":"/navigation/mission/request","msg":{"data":"{\"goal\":...}"}}
```

成功应答：`{"op":"status","level":"info","msg":"ok","id":"n1","data":{"topic":"/navigation/mission/request","ok":true}}`

约束：

- 需要 `nav.mission` scope。
- 模式必须是 `SHARED` 或 `LOCAL_ONLY`；`SERVER_ONLY` / `SAFE_STOP` 下回 `mode_locked`。
- `msg` 必须是 JSON 对象；顶层字符串/数组会被判为畸形帧。具体 payload 结构以[RK3588 网关映射](../reference/rk3588-gateway-mapping.md)为准。

### 7.6 `call_service`

```json
{"op":"call_service","id":"m1","service":"/control/mode","args":{"mode":"SHARED"}}
```

| 字段 | 说明 |
| --- | --- |
| `service` | 以 `/` 开头，≤256 字节 |
| `args` | 参数对象；缺省为 `{}`（不是 `null`） |

平台会用到的高层服务：

| 服务 | 所需 scope | 成功 `data` |
| --- | --- | --- |
| `/control/mode` | `control.mode` | `{"mode":"SHARED","generation":8}` |
| `/control/lease/acquire` | `motion.acquire` | `{"generation":8,"priority":100,"expires_at_ms":1795766405123}` |
| `/control/lease/release` | `motion.acquire` | `{"generation":9}` |
| `/cmd_vel/zero` | `motion.command` | `{"zero_frames":3}` |
| `/auth/revoke`、`/network/cellular_policy/set`、`/network/wifi/configure` | 各自 scope | 恒为 `unsupported_op`（设备未实现业务） |
| 其余白名单服务（`/stand_up`、`/lie_down`、`/connect`、`/stop`、充电、语音、报警等） | 由服务映射决定 | 透传设备服务返回的 JSON |

`/control/mode` 的 `args`：`{"mode": "<MODE>"}`，`MODE` 取 `LOCAL_ONLY` / `SHARED` / `SERVER_ONLY` / `SAFE_STOP`，**大小写均可**（`SHARED` 与 `shared` 等价）。`mode` 缺失或名字不认识 → `unsupported_op`（不是 `mode_locked`）。

**模式状态机**（非法迁移回 `mode_locked`）：

```text
LOCAL_ONLY ⇄ SHARED ⇄ SERVER_ONLY
     ╲          ╲           ╱
      ╲          ╲         ╱
       ╲         ▼        ▼
        ╲──── SAFE_STOP ─╱
              │
              └──▶ LOCAL_ONLY
```

合法边：

| 从 | 可到 |
| --- | --- |
| `LOCAL_ONLY` | `SHARED`、`SAFE_STOP` |
| `SHARED` | `LOCAL_ONLY`、`SERVER_ONLY`、`SAFE_STOP` |
| `SERVER_ONLY` | `SHARED`、`SAFE_STOP` |
| `SAFE_STOP` | `LOCAL_ONLY`（唯一出口） |

- `LOCAL_ONLY` 与 `SERVER_ONLY` 之间**不能直连**，必须经 `SHARED` 中转。
- **任何自环都不合法**（包括 `SAFE_STOP→SAFE_STOP`）：切到当前模式一律回 `mode_locked`。所以 `/control/mode` 不是幂等的“确保在某模式”，平台需要自己记录当前模式，或把 `mode_locked` 当作“可能已在该模式”的容忍信号。
- 每次成功迁移都自增 `generation` 并**作废旧租约**。
- `/control/mode` 本身不受模式限制，任何模式（含 `SAFE_STOP`）都可调用。

**租约规则**：

- TTL 5 s，**没有续约接口**。到期后仲裁器自动回收，并由 watchdog 补零，`generation` 作废。
- **实际只有 `SHARED` 能申领成功**：设备把租约类服务当运动服务，`SERVER_ONLY` / `SAFE_STOP` 下直接 `mode_locked`；`LOCAL_ONLY` 虽过策略层，但仲裁层因“外部运动不允许”同样回 `mode_locked`。
- 因此 **`SERVER_ONLY` 下外部运动链路当前不可达**：它允许外部运动，却不允许 acquire；而切模式又会作废租约。遥控必须在 `SHARED` 完成。
- 同优先级不可抢占，因此 **同一会话重复 acquire 会回 `lease_invalid`**（不是幂等续约，也不会刷新到期时间）。只有租约到期或被释放后，才能再次 acquire 拿到新 `generation`。
- 隧道会话优先级为 100，高于 LAN 在线客户端（50），所以隧道可以抢占 LAN 客户端持有的租约；抢占时会先撤销旧租约并补零，**本次申领直接返回 `mode_locked`**，需要等补零结束后重试一次（重试时旧租约已不存在，会成功）。
- `/control/lease/release` 只有持有者能调：非持有者 `lease_invalid` 且不改状态；成功后作废代次并补 3 帧零速。
- 控制类操作遵循“先审计、后生效”：`/control/mode` 与 `/control/lease/acquire` 在设备审计落盘失败时回 `internal`，并回退状态 + 停车（已撤销的租约不会恢复，需要重新申领）；`release` 属降权，审计失败不回滚。
- `/cmd_vel/zero` 不需要租约，但需要 `motion.command`，且只允许在 `SHARED` / `LOCAL_ONLY` 下调用（`SERVER_ONLY`、`SAFE_STOP` 回 `mode_locked`）。它只发首帧零速，其余 2 帧由设备 watchdog 每 50 ms 补齐。

完整服务清单与入口分级见[RK3588 网关映射](../reference/rk3588-gateway-mapping.md#服务分级)。

### 7.7 畸形帧与名字错误

| 情况 | 应答 | 是否带 `id` |
| --- | --- | --- |
| 帧超过 1 MiB | `{"op":"status","level":"error","msg":"malformed frame","code":"unsupported_op"}` | 否 |
| JSON 语法错误 / 顶层非对象 | 同上 | 否 |
| 缺少 `op` | `{"op":"status","level":"error","msg":"missing op","code":"unsupported_op"}` | 否 |
| `publish` 的 `msg` 不是对象 | `{"op":"status","level":"error","msg":"unsupported_op","code":"unsupported_op","id":...}` | 是（回显） |
| `subscribe` 的 `topic` 不是合法名字（有 scope 时） | 同上（`unsupported_op`） | 是 |
| `publish` / `call_service` 的名字不合法或查不到 scope | `deny_scope`（步骤②先失败，走不到名字校验） | 是 |

以上都**不中断会话**，也不计入鉴权次数。前三种由隧道层生成、不带 `id`；后三种由业务分派生成、会回显 `id`。

注意最后两行：判定的顺序决定了码。`publish` / `call_service` 会**先**用名字查所需 scope，查不到就直接 `deny_scope`；只有 `subscribe` 的 scope 是常量（`state.subscribe`），所以它的名字格式错误能走到解析层，得到 `unsupported_op`。

---

## 8. 遥测下行

### 8.1 帧形态

```json
{"op":"publish","topic":"/battery_state","msg":{"percentage":0.86}}
```

- 与 rosbridge `publish` 一致：单向、无 `id`、无需应答、不要回 `status`。
- 只有平台显式 `subscribe` 过的话题才会推送。
- 数组/几何类话题只报摘要（规模或关键分量），不放大流量。
- 带采样时间的条目会额外携带 `age_ms`（数据龄期）；没有真实样本的话题**不推送**，不会发占位值。

平台最常用的话题（`rk3588` profile，下表就是能力清单里 `dir=read` 的完整集合）：

| 话题 | 内容形态 | 典型用途 |
| --- | --- | --- |
| `/battery_state` | `{"percentage":0.86}`（0.0–1.0，由电量合成） | 电量 |
| `/zsibot/battery_power` | 数值 `{"data":78}` | 原始电量 |
| `/zsibot/battery_info_json` | 字符串 `{"data":"{...}"}` | 电池明细 JSON |
| `/zsibot/stand_status` | 布尔 `{"data":true}` | 站立/趴下状态 |
| `/zsibot/connection_status` | 布尔 `{"data":true}` | 上联状态 |
| `/cmd_vel/manual_mode` | 布尔 `{"data":true}` | 手柄是否接管（仅观测，不是闸门） |
| `/navigation/charge/status` | 字符串 `{"data":"idle"}` | 充电状态（同时是运动联锁来源） |
| `/alarm_docking/state` | 布尔 `{"data":true}` | 告警对接物理开关 |
| `/zsibot/odom` | `{"x","y","yaw"}` 摘要 | 位姿反馈 |
| `/cur_goal` | `{"x","y"}` | 当前目标点摘要 |
| `/global_path` | `{"points":128}` | 路径点数（不转发整段） |
| `/zsibot/ctrl_mode` | 数值 `{"data":...}` | 控制通道模式 |
| `/zsibot/speed_level` | `{"data":2,"age_ms":...}` | 档位 |
| `/zsibot/motor_temperature` | `{"data":[...],"age_ms":...}` | 温度（1–64 个有限值） |
| `/zsibot/speed_level_status` | 字符串 `{"data":"..."}` | 档位状态文本 |
| `/zsibot/version` | 字符串 `{"data":"..."}` | 软件版本（latched） |
| `/joint_states` | `{"count":12}` | 关节数（不转发数组） |
| `/localization` | `{"ok":true}` | 定位健康位 |
| `/navigation/move/status` | 字符串 `{"data":"..."}` | 移动任务状态 |
| `/navigation/mission/status` | 字符串 `{"data":"..."}` | 导航任务状态 |
| `/alarm/report` | 字符串 `{"data":"..."}` | 最近一次告警 |
| `/voice/tts_text` | 字符串 `{"data":"..."}` | 最近一次 TTS 文本 |

包装约定：`{"data": ...}` 是**单层**包装（字符串、布尔、数值、数组都这样），不要期望直接拿到原始 ROS 消息；几何/规模类话题改成扁平字段（`x/y/yaw`、`count`、`points`、`ok`）。`/zsibot/speed_level` 与 `/zsibot/motor_temperature` 在没有真实样本时**不推送**，不会发占位值。

`spike` profile 只开放 `/battery_state` 一个只读话题。

**唯一权威来源仍是 `capability_manifest.topics`**：上表是当前 `rk3588` 的实现集合，但它会随版本变化。只订阅清单里出现且 `dir=read` 的名字；凭 ROS 经验猜一个不在清单里的名字，`subscribe` 会得到 `not_found`。

### 8.2 投递与冲刷时机（决定平台能拿到多快的遥测）

设备按 50 ms 周期采样并投递到**每会话 16 槽**的出站队列，但真正写往 TLS 的时机只有两个：

1. 心跳 `ping` 写出的同时（每个 `heartbeat_ms`，默认 15 s）；
2. **处理完任意一行入站帧之后**（`capability_ack` 分支例外，它会跳过本轮冲刷）。

对平台的影响：

- **遥测延迟上限 ≈ 一个 `heartbeat_ms`**，不是 50 ms。默认 15 s 配置下，最坏情况要等 15 s 才看到新数据。
- **平台回 `pong` 会立刻触发一次冲刷**：`ping → pong` 是一问一答，所以“及时回 pong”实际上把遥测延迟压到了一次往返。想要更实时的数据，可以让设备侧调小 `heartbeat_ms`（下限 1 s），而不是靠平台狂发业务帧。
- 平台下发的**任意一行**都会触发冲刷（包括业务帧、`pong`，甚至畸形帧），可作为显式的“拉一把”。
- 队列只有 16 槽，一个周期内积压超过 16 条遥测时**多出的被丢弃**且不补发。因此订阅数量多 + 节流设得很低 + 心跳周期又长，会真的丢数据。控制订阅数量比压低 `throttle_rate` 更有效。

### 8.3 节流

- 实际推送间隔 = `max(平台请求值, 设备下限)`，设备下限默认 100 ms（`min_throttle_ms`）。
- 采样 tick 是 50 ms，所以 `throttle_rate` 小于 100 没有意义；设成 200 表示“最多每 200 ms 一条”。
- 设备的 `limits.publish_hz` 配置项目前**不参与**遥测节流，不要用它推算频率。

### 8.4 一个容易误判的点

设备**不在推送路径上复核 scope**：订阅建成后，即使随后 `capability_ack` 收回了 `state.subscribe`，已建立的订阅仍会继续收到推送，直到会话结束或平台主动 `unsubscribe`。

所以撤权流程必须包含“撤 ack + 逐个 unsubscribe”（或直接断开重连），只改 ack 不会立即停推。

---

## 9. 心跳与重连

### 9.1 参数

| 参数 | 设备默认 | 取值 | 平台侧要点 |
| --- | --- | --- | --- |
| 心跳周期 | 15 s | 1–60 s | 决定遥测冲刷粒度与 NAT 保活；建议 10–20 s（适配 NAT 30 s 老化） |
| 登录确认超时 | 3 s | 固定 | 平台必须在这之内回第一行 |
| 设备重连退避 | 500 ms 起 | 上限 30 s | 见 9.2，不要假设快速回连 |

### 9.2 设备重连行为（会影响平台的重连风暴评估）

退避序列是 `min(500 × 2ⁿ, 30000)` ms：

```text
500 → 1000 → 2000 → 4000 → 8000 → 16000 → 30000 → 30000 → …
```

但设备侧的失败计数**只在会话因停止信号正常返回时清零**，而那时重连循环本身已经退出。因此在实际运行中：

- `n` 在进程生命周期内单调递增。一条稳定跑了数小时的连接因网络中断结束后，**下一次重连仍按累计失败次数取退避**，不会从 500 ms 重来。
- 现场表现是“偶发断线后重连越来越慢，最终固定 30 s 一拍”。平台不能假设设备断线后会快速恢复；要快速恢复只能重启设备进程。
- 设备收到 `SIGTERM`/`SIGINT` 时不再重连。

对平台的设计含义：设备离线判定不要只看“几分钟没重连”，应按业务 SLA 单独定义；对长连接中断要能快速降级（例如把该设备的控制入口置灰），而不是等设备自己回来。

### 9.3 平台应做的三件事

1. **及时回 `pong`**（同周期内），既满足协议，也顺带冲刷遥测。
2. **自己判断离线**：连接读写出错、或超过若干心跳周期没有收到任何帧 → 标记设备离线，清理该设备的订阅与租约视图。
3. **重连后重走授权**：不要把旧连接的 `granted`、订阅、`generation` 带到新连接。

---

## 10. 错误处理与重试

### 10.1 `code` → 平台动作

| `code` | 含义 | 平台应做什么 | 不要做什么 |
| --- | --- | --- | --- |
| `unauthenticated` | 鉴权失败、验签失败、token 过期、PoP 不匹配、登录被拒 | 重新签发/获取凭证后再试 | 循环重放同一个旧 token |
| `deny_scope` | scope 不足、入口不允许、角色上限不满足 | 停止重试；走平台授权流程补 scope 后重新 ack | 改个名字反复试 |
| `mode_locked` | 当前模式禁止该操作，或模式迁移非法 | 先读/推进模式；把“切到当前模式”视为可能已达成 | 盲目重试同一请求 |
| `lease_invalid` | 租约缺失、过期、代次不符或被抢占 | 重新 acquire，用新 `generation`；并按安全要求确认已停车 | 用旧 `generation` 继续发 |
| `interlock` | 设备物理状态不允许（如充电中） | 等设备状态变化（订阅充电状态） | 绕过或强制下发 |
| `not_found` | 资源不在该 profile 白名单 | 对照 `capability_manifest` 重新选资源 | 猜服务名 |
| `unsupported_op` | 协议子集外 op、畸形帧、设备未实现的服务 | 修正帧格式，或改用受支持的接口 | 无限重发同一畸形帧 |
| `quota` | 订阅/会话/帧配额超限 | 收敛订阅数量与请求频率 | 加大请求量 |
| `internal` | `capability_ack` 的 `revision` 不一致、设备审计落盘失败、ROS 调用失败 | 记录并告警；`revision` 不一致时重读清单后重发 ack | 把它当临时错误狂重试 |
| `timeout` | 保留码 | 目前设备侧**没有任何路径**产生它，不要据此写分支 | 假设它会以特定频率出现 |

### 10.2 按操作的重试建议

| 操作 | 可重试 | 建议策略 |
| --- | --- | --- |
| `tunnel_login_ack` | 否 | 一次定生死；拒绝就关连接，等设备重连 |
| `capability_ack` | 是 | `internal`（revision 不一致）时隔几百 ms 重读清单后重发一次 |
| `subscribe` | 是 | `quota` 先退订再试；`not_found` 不重试 |
| `publish /cmd_vel_limited` | 谨慎 | `lease_invalid` 必须停手、重新 acquire；`interlock`/`mode_locked` 不可重试 |
| `call_service`（只读类） | 是 | 指数退避，最多 2–3 次 |
| `call_service`（动作类：站立/趴下/充电/导航） | 谨慎 | 先查询状态再决定；重复下发可能二次触发动作 |
| `auth.keys` | 是 | 解析失败时检查 JWKS 格式后重发；旧公钥不会被破坏 |

### 10.3 红线

- 不要通过反复重连、伪造 `entry`/`role` 字段或改名资源来绕过拒绝结果。设备侧策略是 fail-closed，绕过只会在审计里留下记录。
- 不要用 `msg` 文案做分支判断。
- 不要在收到 `lease_invalid` 后继续按原频率发运动指令——设备已经停车，继续发只会持续产生拒绝与审计噪音。

---

## 11. 端到端示例

### 11.1 上线与授权

```text
# TLS 建立，平台取到对端证书 SN = XSR3126470000168，Registry 状态 active
G→P {"op":"tunnel_hello","robot_id":"XSR3126470000168","firmware_version":"0.1.0","ros_profile":"rk3588","ros_distro":"humble"}
P→G {"op":"tunnel_login_ack","ok":true,"robot_id":"XSR3126470000168"}
G→P {"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588","topics":[...],"services":[...],"extensions":[...]}
# 平台按工单裁剪：该租户只允许看状态 + 遥控
P→G {"op":"capability_ack","revision":"fnv1a:84ae266a5b320200","granted":["state.subscribe","motion.acquire","motion.command","control.mode"]}
```

> `capability_ack` 装载成功时设备**不产生任何回包**（静默装载）；只有被拒时才回 `status{code:"unsupported_op"|"internal",msg:"capability ack rejected"}`。所以平台不要等 ack 的成功回执，应通过后续业务帧是否 `deny_scope` 来确认授权已生效。

### 11.2 订阅电池状态

```text
P→G {"op":"subscribe","id":"s1","topic":"/battery_state","throttle_rate":200}
G→P {"op":"status","level":"info","msg":"ok","id":"s1","data":{"topic":"/battery_state","throttle_ms":200}}
G→P {"op":"ping","ts_ms":1795766400123}
P→G {"op":"pong","ts_ms":1795766400124}          # 这一行会触发一次遥测冲刷
G→P {"op":"publish","topic":"/battery_state","msg":{"percentage":0.86}}
```

### 11.3 一次完整的 5 秒运动

```text
# 1. 进入 SHARED（幂等性注意：已经是 SHARED 时会回 mode_locked）
P→G {"op":"call_service","id":"m1","service":"/control/mode","args":{"mode":"SHARED"}}
G→P {"op":"status","level":"info","msg":"ok","id":"m1","data":{"mode":"SHARED","generation":8}}

# 2. 申领租约，拿到唯一可用的代次（TTL 5 s）
P→G {"op":"call_service","id":"l1","service":"/control/lease/acquire"}
G→P {"op":"status","level":"info","msg":"ok","id":"l1","data":{"generation":9,"priority":100,"expires_at_ms":1795766405123}}

# 3. 以 10–20 Hz 持续下发，全部带 generation=9
P→G {"op":"publish","id":"p1","topic":"/cmd_vel_limited","msg":{"linear":{"x":0.15},"angular":{"z":0.0},"generation":9}}
G→P {"op":"status","level":"info","msg":"ok","id":"p1","data":{"topic":"/cmd_vel_limited","linear_x":0.15,"angular_z":0.0,"generation":9,"deadline_ms":500}}

# 4. 租约满 5 s 前主动收尾（推荐），不要等它到期
P→G {"op":"call_service","id":"r1","service":"/control/lease/release"}
G→P {"op":"status","level":"info","msg":"ok","id":"r1","data":{"generation":10}}
#    设备随即补 3 帧零速（间隔 50 ms），并释放手动模式
```

以下任一情况设备都会自动停车（3 帧零速，间隔 50 ms）：

- 500 ms 内没有新指令（deadline 到期）
- 租约签发满 5 s（TTL 到期，仲裁器回收）
- 显式 `release` / `/cmd_vel/zero` / 切换模式 / 连接断开

必须记住的四件事：

1. `generation` 会因**任何**租约或模式变更而自增，永远用最近一次返回值。
2. **租约不能续期**：TTL 内重复 acquire 回 `lease_invalid`；到期后必须重新 acquire 拿新 `generation`。
3. 因此**单次连续运动上限约 5 s**。需要更长的运动要由平台切段：停车 → 重新 acquire → 继续，段间必然出现补零间隙。接入方若假设“一次申领可以长时间运动”，会周期性被打断。
4. `publish` 的成功只表示“指令已被接受并下发”，不代表机器人已执行到位。执行反馈走遥测（如 `/zsibot/odom`）。

### 11.4 撤权与紧急吊销

```text
# 降权：每次 ack 覆盖上一次，空数组等于全部吊销
P→G {"op":"capability_ack","revision":"fnv1a:84ae266a5b320200","granted":[]}
# 但已建立的订阅仍会继续推送 → 必须显式退订
P→G {"op":"unsubscribe","id":"u1","topic":"/battery_state"}
G→P {"op":"status","level":"info","msg":"ok","id":"u1","data":{"topic":"/battery_state","removed":true}}

# 密钥泄露：先让设备停止信任旧公钥，再下发新集合
P→G {"op":"auth.revoke_keys"}
G→P {"op":"status","level":"info","msg":"ok","data":{}}
P→G {"op":"auth.keys","jwks":"{\"keys\":[...新集合，含下一把...]}"}
G→P {"op":"status","level":"info","msg":"ok","data":{}}
```

### 11.5 断链恢复

```text
# 设备断线 → 平台标记离线，清理该设备的订阅视图与租约视图
# 设备按退避重连（可能需要等 30 s 量级，见 9.2）
G→P TCP + TLS
G→P {"op":"tunnel_hello",...}                     # 新连接 = 全新会话
P→G {"op":"tunnel_login_ack","ok":true,...}
G→P {"op":"capability_manifest",... "revision":"fnv1a:...不同值...}
P→G {"op":"capability_ack","revision":"...新 revision...","granted":[...]}
P→G {"op":"subscribe",...}                        # 旧订阅不会自动恢复
P→G {"op":"call_service","service":"/control/lease/acquire",...}  # 旧 generation 已作废
```

---

## 12. 平台侧实现骨架

以下是最小可用的 Python asyncio 骨架，覆盖 P1–P9。生产实现要补：Registry 查询、授权裁剪、审计、指标、连接池与限流。

```python
import asyncio, json, ssl

def dumps(obj) -> bytes:
    # 关键：紧凑分隔符，才能产出 "ok":true（设备按文本匹配登录帧）
    return (json.dumps(obj, separators=(",", ":"), ensure_ascii=False) + "\n").encode()

def send(writer, obj):
    writer.write(dumps(obj))

SN_ALPHABET = set("0123456789ABCDEFGHJKMNPQRSTVWXYZ")   # Crockford Base32，不含 I/L/O/U

def sn_normalize(raw: str) -> str:
    """与设备侧一致的归一化：大写、I/L→1、O→0、去分隔符。"""
    table = {"I": "1", "L": "1", "O": "0"}
    out = []
    for ch in raw.upper():
        if ch in table:
            out.append(table[ch])
        elif ch.isalnum():
            out.append(ch)
    return "".join(out)

def looks_like_sn(value: str) -> bool:
    """16 位、字符在 Crockford 字母表内、且 [5:9] 为 YYWW、[9:14] 为数字。"""
    return (
        len(value) == 16
        and all(ch in SN_ALPHABET for ch in value)
        and value[5:14].isdigit()
    )

def sn_from_cert(cert: dict) -> str | None:
    """从证书提取 SN；0 个或互相矛盾都返回 None（无法确认身份）。"""
    candidates = []
    for rdn in cert.get("subject", ()):                  # CN=sn:<SN> / CN=<SN>
        for key, value in rdn:
            if key == "commonName":
                candidates.append(value)
    for key, value in cert.get("subjectAltName", ()):     # URI:sn:<SN> / DNS:<SN>
        if key in ("URI", "DNS"):
            candidates.append(value)

    found = set()
    for raw in candidates:
        text = raw.strip()
        if text[:3].lower() == "sn:":
            text = text[3:]
        value = sn_normalize(text)
        if looks_like_sn(value):
            found.add(value)
    return found.pop() if len(found) == 1 else None

async def read_frame(reader, timeout: float) -> dict:
    line = await asyncio.wait_for(reader.readline(), timeout=timeout)
    if not line:
        raise ConnectionError("peer closed")
    return json.loads(line)

async def handle(reader: asyncio.StreamReader, writer: asyncio.StreamWriter):
    cert = writer.get_extra_info("peercert") or {}
    try:
        # 1) 读 hello
        hello = await read_frame(reader, timeout=10)
        robot_id = hello["robot_id"]

        # 2) 身份 + 注册 + 版本校验（P2/P3）
        if sn_from_cert(cert) != sn_normalize(robot_id) or not await is_active(robot_id):
            send(writer, {"op": "tunnel_login_ack", "ok": False})
            await writer.drain()
            return

        # 3) 登录确认：第一行 + 紧凑格式（P5）
        send(writer, {"op": "tunnel_login_ack", "ok": True, "robot_id": robot_id})
        await writer.drain()

        # 4) 等清单（期间可能有 ping 或本站下发的 auth.keys 应答）→ 裁剪 → 回 ack（P6）
        while True:
            msg = await read_frame(reader, timeout=30)
            if msg.get("op") == "ping":
                send(writer, {"op": "pong", "ts_ms": msg.get("ts_ms")})
                await writer.drain()
            elif msg.get("op") == "capability_manifest":
                manifest = msg
                break
        granted = await grant_for(robot_id, hello, manifest)   # 按租户/工单裁剪
        send(writer, {
            "op": "capability_ack",
            "revision": manifest["revision"],
            "granted": granted,
        })
        await writer.drain()

        # 5) 稳态循环（P7/P8/P9）
        pending: dict[str, asyncio.Future] = {}
        async def recv_loop():
            while True:
                raw = await reader.readline()
                if not raw:
                    raise ConnectionError("peer closed")
                msg = json.loads(raw)
                op = msg.get("op")
                if op == "ping":
                    send(writer, {"op": "pong", "ts_ms": msg.get("ts_ms")})
                    await writer.drain()          # pong 同时触发一次遥测冲刷
                elif op == "publish":
                    await on_telemetry(robot_id, msg["topic"], msg["msg"])
                elif op == "status":
                    if (fut := pending.pop(msg.get("id"), None)) and not fut.done():
                        fut.set_result(msg)
                # pong / tunnel_hello_ack 等忽略

        async def call(frame: dict, timeout: float = 5) -> dict:
            frame.setdefault("id", new_id())
            fut = asyncio.get_running_loop().create_future()
            pending[frame["id"]] = fut
            send(writer, frame)
            await writer.drain()
            return await asyncio.wait_for(fut, timeout)

        await asyncio.gather(recv_loop(), control_loop(robot_id, call))
    except Exception:
        pass
    finally:
        writer.close()

async def main():
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain("platform.crt", "platform.key")
    ctx.load_verify_locations("device-ca.pem")
    ctx.verify_mode = ssl.CERT_REQUIRED          # 必须：mTLS
    server = await asyncio.start_server(handle, "0.0.0.0", 9443, ssl=ctx)
    async with server:
        await server.serve_forever()
```

实现要点（按踩坑概率排序）：

1. **必须是 mTLS**：`verify_mode = CERT_REQUIRED`，否则证书身份校验无从谈起。
2. **登录帧用紧凑序列化**，并确保它是第一行（`drain()` 后再发别的）。
3. **`capability_ack` 成功没有回执**，别等；用后续业务帧的 `code` 验证授权是否生效。
4. **`status` 关联靠 `id`**：设备串行处理，回包顺序与请求一致，但遥测会穿插，务必用 `id`。
5. **慢调用会阻塞整条连接**：设备按行串行处理，一个耗时的 `call_service`（例如站立动作，设备侧最多等 3 s）会推迟后续行、心跳 `ping` 和遥测冲刷。不要把多个耗时动作流水线化下发。
6. **单行 ≤ 1 MiB**，导航 payload 要自己控制大小。
7. **订阅有 16 个上限**，`quota` 之后要退订。
8. **不要在 `publish` 之后假设机器人动了**，以遥测为准。

骨架里 `is_active` / `grant_for` / `on_telemetry` / `control_loop` / `new_id` 是需要按业务补全的占位函数：第一个查 Registry，第二个做授权裁剪，第三个把遥测写入你自己的消息总线，第四个是平台的控制逻辑，最后一个生成唯一 `id`。

---

## 13. 自测与上线检查

### 13.1 协议级自测（对着设备或 mock 都能跑）

1. 设备证书 SN 与 hello 的 `robot_id` 不一致 → 平台拒绝（`ok:false`）并关闭连接。
2. 登录帧用 `"ok" : true` 写法 → 设备断开重连；改为紧凑写法后正常。
3. 登录后 3 s 内不回 ack → 设备继续但零权限（可观测到后续业务帧 `deny_scope`）。
4. 不回 `capability_ack` → `subscribe` / `/control/mode` 均 `deny_scope`。
5. ack 的 `revision` 与设备上报不一致 → 设备回 `internal`，且授权不变（仍是旧值）。
6. ack 含未知 scope 名 → 其余授权照常生效。
7. 重发 `granted:[]` → 之后业务帧 `deny_scope`；但已建立的订阅仍在推（验证 8.4 的行为）。
8. 发一帧 > 1 MiB → `malformed frame`，会话继续。
9. 发顶层是数组的 JSON → `malformed frame`，会话继续。
10. 发 `advertise` / `auth` / `capability_manifest` → `unsupported_op`，会话继续。
11. 心跳周期内 `ping`/`pong` 往返正常；长时间无业务帧连接不掉。
12. 设备断网重连后，平台重新完成 hello → ack，新订阅生效，旧 `generation` 一律 `lease_invalid`。
13. 运动链路：`LOCAL_ONLY` 下 acquire → `mode_locked`；`SHARED` 下 acquire 成功；5 s 后不重新 acquire → 设备补零且旧 `generation` 报 `lease_invalid`；500 ms 不下发 → 设备补零。
14. `SERVER_ONLY` 下 acquire 与 `/cmd_vel/zero` 均 `mode_locked`，但 `/control/mode` 可用（能切回 `SHARED`）。
15. 重复 acquire（未 release）→ `lease_invalid`，且不影响现有运动的 `generation`。
16. 遥测：订阅后能收到推送；把 `heartbeat_ms` 调大后能观测到延迟随之变大（验证 8.2）。
17. `/control/mode` 带 `"mode":"shared"`（小写）→ 成功；带 `"mode":"FOO"` 或省略 `mode` → `unsupported_op`（不是 `mode_locked`）。
18. `publish` 的 `msg` 是字符串而非对象 → `unsupported_op` 且**回显 `id`**；把 `topic` 改成不存在的名字 → `deny_scope`（不是 `not_found`）。

### 13.2 上线前检查

- [ ] 生产环境使用设备信任的同一 CA 签发平台服务端证书，且证书链完整。
- [ ] `verify_mode=CERT_REQUIRED`，且证书 SN ↔ `robot_id` 的比对逻辑有单测覆盖（含大小写、分隔符、多载体冲突）。
- [ ] Registry 停用/注销的设备在登录阶段被拒绝。
- [ ] 授权裁剪逻辑与工单系统一致，`granted` 有审计记录，撤权有操作日志。
- [ ] `capability_ack` 成功无回执这一点已在代码里体现（没有等待超时的空转）。
- [ ] 平台侧维护“设备当前模式 + 当前 generation”，不依赖 `/control/mode` 的幂等性。
- [ ] 运动指令有频率保护（10–20 Hz）与超时停车逻辑，不低于 2 Hz。
- [ ] 断链时清理订阅视图、租约视图，并把控制入口置为不可用，而不是静默重发。
- [ ] 所有 `code` 都有对应的处置分支（至少落日志 + 指标），没有“默认忽略”。
- [ ] 不解析 `msg` 文案。

---

## 14. 兼容与变更

- 隧道层**没有独立的协议版本字段**。前向兼容依赖两条规则：字段层面忽略未知键；`op` 层面严格拒绝未知 op。因此**新增可选字段是兼容变更**，新增 `op` 或改变既有帧语义是**不兼容变更**。
- 能力清单有独立 `schema`（当前 `1`）与内容摘要 `revision`。不兼容变更必须递增 `schema`，平台按 `schema` 分支处理。
- 版本识别只能依赖 `tunnel_hello.firmware_version` + `ros_profile` + `ros_distro`；平台应把这三者纳入灰度与回滚条件。
- 新增 scope、隧道控制帧或改变 `capability_ack` 语义，需要平台与设备侧共同评审，并补齐正向、越权拒绝、密钥缺失、轮换与回滚用例。
- 联调证据（双方日志，不含秘密）应随变更留档；mock 通过不等价于真机安全验收。

---

## 附录 A：设备侧参数与已知边界

排查问题时需要，平台实现不必依赖。

### A.1 设备侧相关配置

| 字段 | 说明 | 对平台的影响 |
| --- | --- | --- |
| `tunnel.endpoint` | 平台地址 `host:port` | 平台监听地址；缺端口设备直接拒绝启动 |
| `tunnel.server_name` | SNI 与证书校验名，缺省取 `endpoint` 主机名 | 平台服务端证书 SAN 必须覆盖它 |
| `tunnel.heartbeat_ms` | 默认 15000，越界收敛到 1000–60000 | 决定遥测冲刷粒度 |
| `wait_for_tunnel_keys` | 未收到 JWKS 前拒绝全部 LAN 鉴权 | 首装流程必须先下发一次 `auth.keys` |
| `limits.max_subs_per_session` | 默认 16 | 对应 `quota` |
| `limits.min_throttle_ms` | 默认 100 | `throttle_rate` 的下限 |

### A.2 已知边界（都不是平台能绕过的）

| 边界 | 说明 |
| --- | --- |
| 租约无续约 | 单次连续运动上限约 5 s，段间必然补零 |
| `SERVER_ONLY` 运动不可达 | 允许外部运动但不允许 acquire；遥控只能用 `SHARED` |
| 模式切换非幂等 | 切到当前模式回 `mode_locked` |
| 重连退避单调递增 | 断线后可能固定 30 s 一拍，直到设备进程重启 |
| 遥测延迟受心跳约束 | 上限约一个 `heartbeat_ms`；队列 16 槽会丢帧 |
| 撤权不回溯订阅 | 收回 scope 后已建订阅仍推，必须显式退订 |
| 单行处理串行 | 慢服务调用会推迟心跳与遥测冲刷 |
| 无协议版本字段 | 只能靠 `schema` + 字段宽容规则协商 |

### A.3 网关实现锚点（维护者参考，平台可跳过）

| 层 | 位置 |
| --- | --- |
| 隧道客户端（建连/hello/心跳/退避/行分派/ack 装载） | `crates/gw-net/src/tunnel.rs` |
| 帧与 op 分类、`status` 形态 | `crates/gw-proto/src/frame.rs` |
| 能力清单组装与 `revision` | `crates/gw-bin/src/capability.rs`、`crates/gw-domain/src/capability.rs` |
| 策略与入口/角色判定 | `crates/gw-policy/src/lib.rs`、`crates/gw-net/src/server.rs` |
| 订阅/运动/服务/遥测编码 | `crates/gw-bin/src/handler.rs` |
| 模式与租约仲裁 | `crates/gw-arbiter/src/lib.rs`、`crates/gw-bin/src/handler.rs` |
| 证书 SN 自检 | `crates/gw-net/src/identity.rs` |
| 平台侧参考实现（mock 服务端） | `tests/platform_tunnel_mock.py` |

本机联调（需要仓库环境）：

```bash
python tests/platform_tunnel_mock.py gen-certs --out .spike-out/tunnel-certs
python tests/platform_tunnel_mock.py serve --certs .spike-out/tunnel-certs --scenario smoke --once
cargo run -p gw-bin -- --config config/p1-tunnel-mock.json --dev-mock
```

`--scenario` 可取 `smoke`（订阅 + 切 `SHARED`）、`stand`、`lie_down`、`interactive`（手工发 JSON）。该 mock 会“设备报什么就授什么”，仅用于验证协议通路，不代表真实授权策略。

---

相关文档：[后端接入要求](backend-integration-requirements.md) · [能力清单与授权](capability-manifest.md) · [RK3588 网关映射](../reference/rk3588-gateway-mapping.md) · [机载网关架构](../architecture/ros2-rust-gateway-architecture.md) · [设备 SN 分配与下发规范](../operations/sn-provisioning.md)
