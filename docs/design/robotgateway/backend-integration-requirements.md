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
  "aud": "SN-ROBOT-001",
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
| `nav.mission` | 导航任务请求/移动写话题与任务暂停、继续、取消 |
| `nav.charge` | 充电开始、取消、退出及电源控制；仅允许隧道入口 |
| `voice.control` | `/voice/wake`、`/voice/end_session`、强制唤醒/重载（后两者仅隧道） |
| `hmi.alarm` | 告警静音/按钮控制；受入口策略限制 |

如需新增机器人能力，平台与网关团队必须共同评审 scope 粒度、资源映射、入口限制、模式限制、角色上限和回归测试；不得将未知资源映射到 `motion.command` 或空权限 `Scope::NONE` 以图快速放行。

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

## 6. 隧道登录与 JWKS 供给

设备首先通过 mTLS 建立 TCP/TLS 连接，随后发送一行 JSON：

```json
{"op":"tunnel_hello","robot_id":"SN-ROBOT-001"}
```

平台需校验设备证书身份与 `robot_id` 一致后，返回成功登录确认：

```json
{"op":"tunnel_login_ack","ok":true,"robot_id":"SN-ROBOT-001","uplink":"online"}
```

拒绝登录时必须返回 `ok:false`，不得继续按已登录设备发送管理命令或密钥。登录确认成功后可发送 JWKS 供给帧：

```json
{"op":"auth.keys","jwks":"{\"keys\":[{...JWK...}]}"}
```

当前网关协议将 JWKS 作为 JSON 字符串放在 `jwks` 字段；发送前应确保内容可被网关支持的 JWK 解析器接受。JWKS 至少需要包含 JWT 验签公钥和 PoP 验证公钥（PoP key 可由 token `cnf.jkt` 匹配）；禁止包含 `d` 等私钥成员。收到有效材料后网关返回 status；无效材料不能被视为已配置。

全量吊销/清空网关当前信任密钥可发送：

```json
{"op":"auth.revoke_keys"}
```

该操作会使之后的新 WS token 鉴权全部失败，应仅用于紧急停用；随后需下发新的有效 `auth.keys` 恢复服务。生产平台应实现独立、审计化的单 `jti`/主体撤销流程；在网关协议明确支持前，不得假设它等价于逐 token 撤销。

协议目前没有协商版本字段。平台与网关升级应按兼容矩阵灰度，至少验证字段、JWKS 格式、签名算法、scope 目录和失败行为后再推广。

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
9. JWKS 轮换后新旧 key 窗口符合约定；执行 `auth.revoke_keys` 后新认证失败，重新 provision 后恢复。
10. 测量连接并发、订阅/节流、慢客户端、断网重连和密钥更新期间的服务可用性。

## 9. 交付物与变更流程

平台接入交付物至少包括：接口实现说明、设备证书/`robot_id` 绑定规则、JWKS 与 JWT 测试向量、scope 授权矩阵、token 生命周期/轮换/撤销方案、错误码处理、联调报告和安全审计方案。

新增 scope、服务、话题、隧道控制帧或 JWT claim 时，必须提交平台与网关共同评审的兼容性变更；附正向、越权拒绝、密钥缺失、轮换和回滚测试。未经评审不得将 `Scope::ALL` 发给普通业务客户端，也不得把零权限默认状态改为放行。

## 10. 相关资料

本仓库只覆盖平台侧实现，网关（设备端）的能力清单、ROS 2 话题/服务目录与网关总体架构由网关仓库维护，不在本仓库内。平台侧对接所需的落地文档如下：

- [机器人网关接入实施规划](../../archive/robotgateway/robot-gateway-implementation-plan.md) — 差距清单（GAP-01～09）与任务包（RG-01～09）、验收命令与状态跟踪
- [IAM 权限点目录](../../iam/PERMISSIONS.md) — `robot:*` 共 21 条权限码（17 条 B 端 scope 授权码 + 4 条 A 端治理码）
- [B 端签发接口契约](../../../api/openapi/paths/biz/robotgateway.yaml) — `POST /biz/v1/robots/token`
- [A 端设备与公钥管理契约](../../../api/openapi/paths/admin/robotgateway.yaml) — 设备注册/查询/停用、keyset 预置/查询/全量吊销
- [审计事件目录](../../audit/EVENTS.md) — `robot.token.issue`、`robot.device.*`、`robot.keys.*`

> 平台侧的 scope 白名单与资源映射以 [`internal/robotgateway/domain/capability.go`](../../../internal/robotgateway/domain/capability.go) 为唯一真相；本文档 §3～§6 与代码不一致时以代码与单测为准并同步修订本文。
