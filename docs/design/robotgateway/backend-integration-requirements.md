# 网关后端接入开发要求

**适用对象：** 平台后端、业务服务、客户端鉴权服务及联调测试人员
**目标：** 对接 `ros-gateway` 的设备 mTLS 隧道和机器人 WebSocket 业务入口，确保平台签发的细粒度 token 只能使用其明确授权的机器人能力。

## 1. 接入边界

系统包含两个用途不同的通道：

| 通道 | 发起方 | 认证方式 | 用途 |
| --- | --- | --- | --- |
| 设备管理隧道 | 机器人网关主动连接平台 | mTLS 设备证书；随后执行应用层登录 | 登录态、JWKS/公钥供给、撤销及平台对机器人控制 |
| 机器人业务 WebSocket | 客户端连接机器人网关 | 平台签发的 JWT + 持有者证明（PoP） | 订阅、发布及调用机器人白名单服务 |

平台负责持有 JWT 签发私钥，并按用户、设备、业务场景签发 scoped token，再通过相应业务流程交付给客户端。网关不签发 token，不持有签发私钥。网关通过隧道获得验签公钥/JWKS；隧道在线本身不构成任何 WS 业务授权。

新装且无有效验签公钥时，网关拒绝全部 WS 鉴权。不能以默认角色、隧道已连接、设备已登录或客户端身份字段代替 token scope 授权。

## 2. 平台与网关职责

平台后端必须：

- 认证隧道设备身份，校验证书绑定的设备与 `robot_id`，并维护设备登录/在线状态。
- 登录成功后向对应网关下发当前有效的 JWT 验签公钥集合；支持密钥轮换和全量撤销。
- 签发带机器人受众、有效期、唯一 `jti`、scope 数组和 PoP 绑定声明的 token。
- 授权时执行最小权限原则，不因用户拥有平台账号或设备在线而自动扩大机器人权限。
- 通过业务客户端控制通道将 token 交付给正确的客户端；不得把 JWT 签名私钥或仅供内部使用的管理凭据下发给设备/客户端。
- 对每个 token 记录签发主体、目标机器人、scope、有效期、`jti`、密钥版本和撤销状态，以支持审计与事件追踪。

网关负责：

- 验证 mTLS 设备证书与平台身份，执行隧道登录协议。
- 仅使用隧道下发的公钥验证 JWT 签名和 PoP；首装密钥未就绪时 fail-closed。
- 对每次 WS 操作校验 token scopes、角色上限、入口、资源白名单和仲裁模式。
- 未知 scope、未映射的服务/话题和非法 token 一律拒绝。

## 3. JWT Token 合约

Token 使用三段式 JWT。算法仅支持网关实现允许的 ES256 或 EdDSA；平台必须通过 `kid` 指明签名密钥版本。不得使用 `alg=none`。签发和验签算法、曲线及编码格式必须与网关兼容。

必需 claims：

| Claim | 要求 |
| --- | --- |
| `iss` | 非空签发方标识，用于平台审计和密钥治理 |
| `aud` | 必须精确等于目标网关配置的 `robot_id` |
| `sub` | 非空用户/操作员/服务主体标识 |
| `nbf` | 生效时间，Unix 秒 |
| `exp` | 失效时间，Unix 秒，必须大于 `nbf`；应使用短时效并按场景设定 |
| `jti` | 每个 token 全局唯一或至少对目标设备唯一，不能复用 |
| `scope` | 非空字符串数组；只包含本文件定义且此次操作所需的能力 |
| `cnf.jkt` | PoP 公钥的 RFC 7638 JWK thumbprint，必须对应客户端持有的私钥 |

示意 payload（仅作结构说明，签名与 PoP 必须真实生成）：

```json
{
  "iss": "https://platform.example",
  "aud": "XSR3126470000168",
  "sub": "operator-123",
  "nbf": 1795766400,
  "exp": 1795768200,
  "jti": "unique-token-id",
  "scope": ["state.subscribe", "body.stand"],
  "cnf": {"jkt": "<RFC7638-thumbprint>"}
}
```

`scope` 必须是数组。网关当前对未知 scope 采取拒绝整个 token 的策略，不能依赖忽略未知字段来实现前向兼容。每次能力目录变更都应先与网关版本协商，再启用新 scope。

## 4. Scope 能力目录

scope 与资源的对应关系如下。最终授权仍由设备实际启用的 profile/白名单决定；表中列出的 scope 并不意味着每台机器人都支持该资源。

| Scope | 允许能力/典型资源 |
| --- | --- |
| `state.read` | 读取状态类数据（如网关实现的查询能力） |
| `state.subscribe` | 订阅网关只读白名单话题 |
| `motion.acquire` | `/control/lease/acquire`、`/control/lease/release` |
| `motion.command` | `/cmd_vel_limited`、`/cmd_vel/zero`、`/stop` |
| `motion.speed` | `/zsibot/speed/low`、`/zsibot/speed/medium`、`/zsibot/speed/high`、`/path_follow/speed_*` |
| `control.mode` | `/control/mode`，仅允许隧道入口 |
| `network.cellular` | `/network/cellular_policy/set`，仅允许隧道入口 |
| `network.wifi` | `/network/wifi/configure`，仅允许隧道入口 |
| `auth.revoke` | `/auth/revoke`，仅允许隧道入口；业务实现可因版本返回不支持 |
| `body.connect` | `/connect`、`/disconnect`、`/zsibot/set_control_channel`；仅允许隧道入口 |
| `body.stand` | `/stand_up` |
| `body.lie` | `/lie_down` |
| `body.skill` | `/jump`、`/front_jump`、`/backflip`、`/crawl_enter`、`/crawl_exit`、`/look_up`、`/shake_hand`、`/push_up` 等；仅允许隧道入口 |
| `body.general_mode` | `/general_mode`（独立 scope，与 `body.skill` 分离） |
| `body.stair_enter` | `/stair_enter`（独立 scope，与 `body.skill` 分离） |
| `nav.mission` | 导航任务请求/移动写话题与任务暂停、继续、取消 |
| `nav.charge` | 充电开始、取消、退出及电源控制；仅允许隧道入口 |
| `voice.control` | `/voice/wake`、`/voice/end_session`、强制唤醒/重载（后两者仅隧道） |
| `hmi.alarm` | 告警静音/按钮控制；受入口策略限制 |

> 当前平台目录为 **19** 个 scope（上表）；以 [`capability.go`](../../../internal/robotgateway/domain/capability.go) 与
> [platform-api-surfaces.md](./platform-api-surfaces.md) 为准。如需新增机器人能力，平台与网关团队必须共同评审
> scope 粒度、资源映射、入口限制、模式限制、角色上限和回归测试；不得将未知资源映射到 `motion.command`
> 或空权限 `Scope::NONE` 以图快速放行。

## 5. WS 接入协议

### 5.1 连接与 challenge

客户端连接配置的 WS 地址，路径通常为 `/rosbridge`。完成 HTTP Upgrade 后，网关先发 challenge：

```json
{"op":"status","level":"error","msg":"auth_required","challenge":"<nonce>","code":"unauthenticated"}
```

在认证成功前，只能提交 `auth`，不能创建订阅、发布消息或调用服务。LAN WS 当前为明文 `ws://`，必须部署在受控隔离网络；不要通过不可信公网裸露该入口。

### 5.2 PoP 与认证帧

客户端用与 JWT `cnf.jkt` 对应的私钥，对网关本次连接发出的 challenge 原文签名，并将签名字节以项目约定的 base64url 编码放入 `sig`：

```json
{"op":"auth","voucher":"<JWT>","sig":"<base64url-signature-of-challenge>"}
```

该 PoP 私钥应由客户端安全保存，不应与平台 JWT 签发私钥混用。challenge 每连接变化；签名不得跨连接重放。网关同时校验 JWT 签名、受众、时效、scope、`jti` 重放和 PoP。

成功后网关返回 `status`，`msg` 为 `authenticated`，`data` 包含 `role` 与凭证生效的 `scopes` 数组。客户端应以该数组更新本地能力展示；它不是资源支持情况的替代品，具体操作仍可能因模式、入口或白名单返回拒绝。

### 5.3 业务帧

协议只接受 `subscribe`、`unsubscribe`、`publish`、`call_service` 的实现子集。例如：

```json
{"op":"call_service","id":"req-1","service":"/stand_up","args":{}}
```

```json
{"op":"subscribe","id":"sub-1","topic":"/zsibot/stand_status","throttle_rate":200}
```

```json
{"op":"publish","id":"pub-1","topic":"/cmd_vel_limited","msg":{"linear":{"x":0.1},"angular":{"z":0.0},"generation":2}}
```

发布运动前必须先按协议申领租约并使用返回的 generation；不得仅凭 `motion.command` 绕过租约与仲裁模式。具体话题、服务和字段以设备 profile 的白名单及网关版本为准。

### 5.4 错误处理

调用方应按 `id` 关联 status 响应，并依据稳定 `code` 处理：

| Code | 含义 | 客户端处理 |
| --- | --- | --- |
| `unauthenticated` | token、签名、PoP、audience、有效期或会话认证失败 | 重新向平台获取凭证；不能循环重放旧 token |
| `deny_scope` | token scope、入口或角色上限不满足 | 停止重试，向平台申请经授权的能力 |
| `mode_locked` | 当前仲裁模式不允许操作 | 查询模式并由有权限主体按流程调整 |
| `lease_invalid` | 租约缺失、过期、代次不匹配或被抢占 | 重新 acquire，并按安全要求停车 |
| `not_found` | 资源不在当前 profile 白名单 | 查询设备能力目录/版本，不应猜测服务名 |
| `unsupported_op` | 当前网关协议子集不支持该操作 | 使用受支持接口或升级协商 |
| `quota` | 会话/订阅/帧等配额超限 | 收敛订阅和请求频率 |

禁止通过不断重连、换角色字段或更改资源名称来绕过拒绝结果。

## 6. 隧道登录、能力授权与密钥供给

本章基线为 `ros-gateway` **0.1.0**（上游只读快照与对齐范围见 [契约对齐规划](../../plans/robotgateway/contract-alignment-plan.md)；平台四层边界见 [platform-api-surfaces](./platform-api-surfaces.md)）。与旧草案的差异集中在四处：`tunnel_hello` 新增版本字段、新增能力清单与授权回执、`auth.keys` 回执语义、`auth.revoke_keys` 方向。

### 6.1 `tunnel_hello`（设备 → 平台）

设备通过 mTLS 建连后立即发送一行 JSON：

```json
{"op":"tunnel_hello","robot_id":"XSR3126470000168","firmware_version":"0.1.0","ros_profile":"rk3588","ros_distro":"humble"}
```

| 字段 | 必填 | 说明 |
| --- | --- | --- |
| `robot_id` | 是 | 设备 SN，与证书身份同源；平台必须与证书指纹绑定的设备记录比对 |
| `firmware_version` | 是 | 网关软件版本，三段式；0.1.0 之前的固件可能整体缺省该键 |
| `ros_profile` | 是 | `spike` 或 `rk3588`；旧固件可能缺省 |
| `ros_distro` | 否 | `humble` / `jazzy`；未编译 ROS 后端时**整个键省略**（不是 `null`） |

平台处置顺序：校验证书 → 校验设备状态为 `active` → 校验 `robot_id` 与设备记录一致 → 记录版本矩阵 → 回登录确认。版本字段**不参与**登录判定：缺失或非法只写台账（`internal/robotgateway/app/ledger.go`）与日志，不拒绝登录，否则旧固件会被整体踢下线且无法灰度。

### 6.2 `tunnel_login_ack`（平台 → 设备）

```json
{"op":"tunnel_login_ack","ok":true,"robot_id":"XSR3126470000168","uplink":"online"}
```

硬要求：登录后**第一行**、3 s 内、紧凑单行。设备对原始行做文本匹配（判据是 `tunnel_login_ack` 与 `"ok":true`/`"ok": true`，冒号后最多一个空格），美化输出、`ok" : true`、`True` 一律被判为登录失败。拒绝登录必须 `ok:false`，不得继续下发密钥或命令。

### 6.3 `capability_manifest` / `capability_ack`（能力授权）

设备登录成功后立即上报一次清单：

```json
{"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588",
 "topics":[{"name":"/battery_state","type":"sensor_msgs/msg/BatteryState","dir":"read","scope":"state.subscribe","present":true}],
 "services":[{"name":"/stand_up","type":"std_srvs/srv/Trigger","scope":"body.stand","entry":"tunnel","present":null}],
 "extensions":[{"id":"motion","available":true}]}
```

平台必须按三步裁剪后回 ack：

1. **候选集** = 清单条目声明的 scope（`+` 连接、`-` 表示无需能力）∩ 平台已知目录（`internal/robotgateway/domain/capability.go`）。未登记的 scope 丢弃并记问题，不整组拒绝。
2. **策略裁剪** = 候选集经 `CapabilityPolicy`（租户/工单维度）。当前默认策略为「候选集全量下发」，工单系统接入时只替换该实现。
3. **会话写入** = 结果覆盖写入会话授权；结果为空也写入，等价全部吊销。

```json
{"op":"capability_ack","revision":"fnv1a:84ae266a5b320200","granted":["state.subscribe","control.mode","body.stand"]}
```

- `revision` 必须**原样回显本次清单**的值；回显旧摘要会让设备判为 `internal` 并保持旧授权。
- `granted` 必须是字符串数组；空授权输出 `[]` 而不是 `null`，否则设备判为 `unsupported_op`。
- ack 是**静默**的：设备成功后不回任何帧，平台不得等待回执或空转超时。
- **未收到清单即零权限**：会话授权状态由 `TunnelSessionRegistry.HasScope` 统一判定，业务入口不得绕开它去读清单候选集。
- `present:null` 表示未探测，不等于不可用，不能据此禁用能力。

平台实现的落点：`internal/robotgateway/protocol/manifest.go`（解析与候选集）、`internal/robotgateway/app/capability.go`（策略与协商）、`internal/robotgateway/transport/tunnel/server.go`（分派与回帧）。指标：`robotgateway_tunnel_manifest_total{result}`。

### 6.4 `auth.keys` 与回执语义

登录确认后可发送 JWKS 供给帧（`jwks` 是**转义后的 JSON 字符串**，不是嵌套对象）：

```json
{"op":"auth.keys","version":"v1","jwks":"{\"keys\":[{\"kid\":\"k1\",\"kty\":\"EC\"}]}"}
```

- 全量替换：设备的信任密钥环被整体替换，轮换时必须一次下发「当前 + 下一把」的完整集合。
- 只允许公钥成员；含 `d`、`p`、`q` 等私钥字段属于严重错误，必须在下发前拦截。
- **回执有两种，平台都要认**：0.1.0 固件回 `status{level:"info",msg:"ok",data:{}}`（无 `id`）；旧固件回 `auth.keys.ack{version}`。两路都视为激活成功，且必须幂等（同一会话重复回执不重复激活）。
- 无回执时密钥保持未就绪，业务入口按 `ErrKeysNotReady` 全拒（fail-closed）。

### 6.5 `auth.revoke_keys`（平台 → 设备）

```json
{"op":"auth.revoke_keys"}
```

- **方向只能是平台→设备**。设备发来的同名帧不产生任何吊销效果，平台只回 `status{level:"error",code:"unsupported_op",msg:"auth.revoke_keys is platform-initiated"}` 并告警。
- 平台侧入口是隧道服务的 `RevokeKeys` / `ProvisionKeys`：前者下发吊销并把会话置为密钥未就绪，后者重新下发 `auth.keys` 走恢复路径。
- 该操作是「清空全部验签公钥」的粗粒度动作，等价不了逐 token 撤销；单点撤销仍走 `POST /api/v1/tokens/{jti}/revoke`。
- 已知边界：`admin-api` 与 `robot-tunnel` 是不同进程，`DELETE /admin/v1/robots/{id}/keys` 目前只做库侧吊销；把平台下发接到 HTTP 入口需要内部 RPC 通道与鉴权，须先出 ADR（规划 `GA-06b`）。

### 6.6 心跳 `ping` / `pong`

```json
{"op":"ping","ts_ms":1795766400123}
{"op":"pong","ts_ms":1795766400123}
```

- 设备每个心跳周期（默认 15 s）主动发 `ping`，平台**必须**回 `pong`，`ts_ms` 可原样回填。
- 回 `pong` 会触发设备冲刷一次遥测队列，因此及时回 `pong` 直接决定遥测延迟（最坏情况等于一个心跳周期）。
- 设备不因心跳丢失主动断链；平台读超时应覆盖多个心跳周期（当前实现 75 s），不要设成单周期，否则空闲会话会被平台自己踢掉。
- 指标：`robotgateway_tunnel_ping_total`。

### 6.7 版本识别与灰度

隧道层**没有独立的协议版本字段**。版本识别只能依赖 `tunnel_hello.firmware_version` + `ros_profile` + `ros_distro`，三者应纳入灰度与回滚条件。兼容规则：新增可选字段是兼容变更，新增 `op` 或改变既有帧语义是不兼容变更；能力清单另有 `schema`（当前 `1`），不兼容变更时递增并由平台分支处理。

平台侧台账见 `DeviceFirmwareLedger`，指标见 `robotgateway_tunnel_hello_total{profile,firmware_known}`；固件持久化与分布统计留待规划 `GA-10`。

## 7. 密钥、安全与运维要求

- JWT 签发私钥必须由平台 KMS/HSM 或等效密钥设施保护，按 `kid` 轮换；绝不进入网关镜像、设备文件系统、日志或客户端。
- JWKS 只包含公钥。使用 TLS 隧道传输并校验 mTLS 双向身份；生产环境还应限制可下发该设备密钥包的平台服务身份。
- JWKS 轮换应先发布新公钥、再用新私钥签发 token，等待最长 token 生命周期及缓存窗口后再移除旧公钥。紧急泄露时应立即停发并撤销旧公钥。
- 生产配置关闭 `dev_mock`，不得将 `MockVerifier` 或 `--dev-mock` 当作生产鉴权。
- 开发/首装等待密钥配置使用 `wait_for_tunnel_keys=true` 并开启出站 `tunnel`；该配置下 JWKS 到达前所有 WS 鉴权拒绝。
- 日志不得记录 JWT、PoP 签名、私钥、完整 JWKS（除受控密钥审计系统）或可重放凭证。记录 `jti` 的散列/受控标识、主体、资源、结果码和关联请求 ID。
- 对发放、轮换、撤销、设备身份失败和异常拒绝建立告警及审计；同步设备时钟，监控 `nbf`/`exp` 失败率。
- WebSocket 与设备隧道应有连接、帧大小、会话时长、订阅数和请求速率限制；平台侧不要因重试风暴放大设备负载。

## 8. 联调与验收清单

上线前至少完成以下测试，并保存平台与网关双方日志（不得包含秘密）：

1. 无 JWKS/首装时，合法格式 token 仍不能完成 WS 鉴权；设备日志显示等待平台公钥。
2. mTLS 证书不匹配 `robot_id`、登录返回 `ok:false`、证书过期或 CA 不可信时，不下发密钥/命令，隧道重连按退避执行。
3. 登录成功后下发有效 JWKS，使用正确 ES256/EdDSA JWT 与匹配 PoP 可认证；错误 `kid`、错误算法、签名篡改、错误 PoP、错误 `aud`、未生效/过期 token 均失败。
4. 只有 `state.subscribe` 的 token 能订阅已允许状态话题，但调用 `/stand_up` 必须返回 `deny_scope`。
5. 只有 `body.stand` 的 token 可尝试 `/stand_up`；该 token 调 `/lie_down`、`/jump`、`/connect` 必须按对应 scope/入口策略拒绝。
6. scope 正确但资源未在白名单、LAN 调用隧道专属服务、模式不匹配时分别验证 `not_found`、`deny_scope`、`mode_locked`。
7. `/cmd_vel_limited` 验证 token scope、Shared/ServerOnly 模式、租约与 generation；释放/断连后确认安全停车行为。
8. 重复使用同一 `jti` 的 token 被拒绝；每个设备/客户端新会话应使用平台新签发 token。
9. JWKS 轮换后新旧 key 窗口符合约定；由**平台**下发 `auth.revoke_keys` 后设备新认证失败，重新下发 `auth.keys` 并回执后恢复；设备发来的同名帧不产生吊销。
10. 测量连接并发、订阅/节流、慢客户端、断网重连和密钥更新期间的服务可用性。
11. 设备上报 `capability_manifest` 后平台回 ack 且 `revision` 原样回显；不发清单或 `granted:[]` 时业务帧全部 `deny_scope`；`schema` 不受支持时不回 ack、只回 `unsupported_op`，会话继续。
12. 心跳周期内 `ping` 均得到 `pong`，会话跨越 10 个周期不断开；`tunnel_hello` 缺 `firmware_version`/`ros_profile` 时登录仍成功、台账记录为未知版本。

## 9. 交付物与变更流程

平台接入交付物至少包括：接口实现说明、设备证书/`robot_id` 绑定规则、JWKS 与 JWT 测试向量、scope 授权矩阵、token 生命周期/轮换/撤销方案、错误码处理、联调报告和安全审计方案。

新增 scope、服务、话题、隧道控制帧或 JWT claim 时，必须提交平台与网关共同评审的兼容性变更；附正向、越权拒绝、密钥缺失、轮换和回滚测试。未经评审不得将 `Scope::ALL` 发给普通业务客户端，也不得把零权限默认状态改为放行。

## 10. 相关资料

本仓库只覆盖平台侧实现，网关（设备端）的能力清单、ROS 2 话题/服务目录与网关总体架构由网关仓库维护，不在本仓库内。平台侧对接所需的落地文档如下：

- [平台四层接口目标态](./platform-api-surfaces.md) — admin / biz / tunnel / internal 边界与封闭动作目录
- [安装 Bootstrap 契约规划](../../plans/robotgateway/install-bootstrap-contract-plan.md) — 引导器全流程、混合发版选型与目标态 API（bootstrap/manifest/progress/redeem）
- [机器人网关接入实施规划](../../archive/robotgateway/robot-gateway-implementation-plan.md) — 差距清单（GAP-01～09）与任务包（RG-01～09）、验收命令与状态跟踪
- [IAM 权限点目录](../../iam/PERMISSIONS.md) — `robot:*` 权限码（含 B 端 scope 授权码与 A 端治理码；与 19 scopes 对齐）
- [B 端签发接口契约](../../../api/openapi/paths/biz/robotgateway.yaml) — token 签发 / jti 吊销 / capabilities
- [A 端设备与控制面契约](../../../api/openapi/paths/admin/robotgateway.yaml) — 设备生命周期、install-links、控制动作与 A-stream
- [隧道 internal 契约](../../../api/openapi/internal-robotgateway.yaml) — 含 `session:disconnect`
- [隧道 install 契约](../../../api/openapi/robot-tunnel-install.yaml) — bootstrap / manifest / progress（目标态）+ redeem 末环
- [审计事件目录](../../audit/EVENTS.md) — `robot.token.issue`、`robot.device.*`、`robot.keys.*`

> 平台侧的 scope 白名单与资源映射以 [`internal/robotgateway/domain/capability.go`](../../../internal/robotgateway/domain/capability.go) 为唯一真相；本文档 §3～§6 与代码不一致时以代码与单测为准并同步修订本文。
