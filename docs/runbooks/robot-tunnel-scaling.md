# 机器人隧道扩缩容与滚动演练（GA-12 / GA-13）

适用范围：`cmd/robot-tunnel` 的 StatefulSet、共享 MySQL 会话注册表与平台两跳路由。关联 [ADR-0023](../adr/0023-robot-tunnel-session-affinity.md)。负责人：机器人网关值班与部署值班；出现持续设备不可路由、注册表写入失败或业务错误率上升时停止后续变更并升级域负责人。

## 症状

- 设备完成 `tunnel_hello` 与密钥协商后反复断开；内部 `/route` 持续返回 409/40900（设备未连接或不可路由）。
- 会话注册表 hit/miss/stale 与 write failures 上升，同一设备在不同副本间被反复判定为不可路由。
- 扩容、滚动或缩容窗口内业务错误率、设备重连耗时与遥测上报间隔明显恶化。

## 影响

- 受影响设备在断连期间无法接收下行指令，订阅与遥测需重新建立；内存态不随 Pod 迁移。
- 多副本若未在 StatefulSet、headless Service 与共享 MySQL 会话注册表前提下运行，两跳路由可能指向不持有会话的副本。
- 缩容会直接删除 Pod 上的既有连接；PDB 不保证滚动或 scale 操作不中断业务。

## 前置条件

- 已应用迁移 `000047`，各副本共享 MySQL；持有设备会话的进程持续写入、续期并按连接令牌删除注册记录。
- `workloads.tunnel.enabled=true`、`robotTunnelAffinity.mode="on"`、`workloads.tunnel.statefulset.enabled=true`、内部 HTTP Service 已启用，且 `autoscaling.enabled=false`。Chart 对多副本缺亲和、非 StatefulSet、缺 Service、非 MySQL 及 HPA 配置拒绝渲染。
- admin 与 tunnel 使用相同 `ROBOT_TUNNEL_AFFINITY`。admin 显式取得 `ROBOT_TUNNEL_HEADLESS_HOST` 与容器内部端口 `ROBOT_TUNNEL_INTERNAL_PORT`；Pod 的 `POD_NAME`、`POD_IP` 来自 downward API。开启亲和后缺少 headless 或端口非法时拒绝路由，不降级到随机副本；客户端端口未配置时按契约默认8091，Chart始终显式注入容器端口。
- 设备仍连接原设备 Service；不改设备入口、不广播调用。NetworkPolicy 放行 admin 到 tunnel 的 HTTP 容器端口，以及 CronJob 到 config-api 与 MySQL 的依赖访问。
- 设备已支持断线退避、重走 hello、密钥与能力协商。订阅和遥测内存状态不会在 Pod 间迁移。

## 离线校验（默认）

```bash
bash scripts/ops/robot-tunnel-drill.sh
bash scripts/ops/robot-tunnel-drill.sh --offline
```

脚本不访问集群，校验 1/2/3 副本模板、headless/downward API/有界 CronJob 和非法组合被拒绝。`helm template` 只输出期望的 `spec.replicas`，不会生成真实 Pod 列表、真实 Pod IP 或已解析的 Pod DNS；出现 headless Service 模板也不证明运行环境 DNS 可达。

单独渲染多副本：

```bash
helm template drill deploy/helm/admin-frame \
  --namespace robot-drill \
  --set workloads.tunnel.enabled=true \
  --set workloads.tunnel.replicas=2 \
  --set config.db.driver=mysql \
  --set-string robotTunnelAffinity.mode=on \
  --set robotSessionSweep.enabled=true
```

该命令只验证资源结构，真实部署仍需配置中心、密钥、MySQL DSN、证书及固定镜像版本。

## 真实演练（只在已授权环境执行）

脚本必须显式带 `--live --execute --context --namespace --resource`。它固定操作一个具名 StatefulSet，验证 headless 与开启亲和后才变更；不使用默认 context、不自动缩容恢复。下面的 context、命名空间和资源名均为演示名称，执行前替换成演练环境的实际名称。

```bash
# 扩容至3：存量连接不迁移，新Pod可能保持0会话，这是预期行为。
bash scripts/ops/robot-tunnel-drill.sh --live --execute \
  --context staging-drill --namespace robot-drill \
  --resource statefulset/drill-admin-frame-tunnel --action scale --replicas 3

# 滚动：现有Pod上的设备会断开并重连，必须采集业务证据。
bash scripts/ops/robot-tunnel-drill.sh --live --execute \
  --context staging-drill --namespace robot-drill \
  --resource statefulset/drill-admin-frame-tunnel --action rolling

# 缩容至2：被删Pod的设备重连到剩余副本，不保证零中断。
bash scripts/ops/robot-tunnel-drill.sh --live --execute \
  --context staging-drill --namespace robot-drill \
  --resource statefulset/drill-admin-frame-tunnel --action scale --replicas 2
```

脚本仅检查控制器 rollout 就绪。它不模拟设备、不采集业务延迟、不把就绪等同于设备可用。每步前后保留时间范围、镜像版本、实际 Pod 名/IP/Ready、各副本会话数、路由命中和失败计数。已有连接不会因扩容自动均衡；本期无 drain 工具，不手工删除注册表来迁移连接。

PDB 只约束使用 Eviction API 的自愿驱逐，**不保证 StatefulSet 滚动升级或 scale 操作安全**，不能阻止控制器重建或删除 Pod。默认单副本不启用 tunnel PDB，避免 `minAvailable=1` 阻止节点维护；多副本可显式设置预算，但仍需检查剩余容量、单 Pod 更新节奏、设备退避和业务中断窗口。不要并发执行滚动与扩缩容。

## 排查

1. 先看会话注册表 hit/miss/stale、write failures、pod unreachable 与路由失败计数，区分注册表故障与设备真实离线。
2. 核对 Pod 身份（`POD_NAME`/`POD_IP`）、headless DNS、NetworkPolicy，以及 admin 与 tunnel 的 `ROBOT_TUNNEL_AFFINITY` 是否一致。
3. 取一个失败设备 ID，在内部 `/session` 与 `/route` 上查实际持有者 Pod，与注册表记录对照；真机侧按本机冒烟的握手顺序复核密钥与能力协商。
4. 变更窗口内逐副本记录 `robotgateway_tunnel_sessions`，区分新连接增加与存量迁移；不以 Pod Ready 代替设备可用。

## 业务验收与证据

| 观测项 | 采集与判定 |
|---|---|
| 连接分布 | 记录 `robotgateway_tunnel_sessions` 的逐 Pod 值，区分新连接增加与存量迁移 |
| 路由 | 采样内部 `/route` 与 `/session`，记录设备所在 Pod、可路由状态与 `X-Robot-Tunnel-Replica`；定位请求与真实持有者相符 |
| 注册表 | 检查 lookup hit/miss/stale、write failures、pod unreachable 指标；故障不能被误报为设备离线 |
| 重连 | 记录原连接断开到新 hello/密钥/能力协商完成的实际时间；订阅重新建立，遥测重新上报 |
| 延迟 | 从真实请求样本分别统计变更前/中/后的 p50/p95，带采样数、时间窗口和错误数；没有样本则写“未采集” |
| 配置失败 | 亲和开启且 Pod 身份/数据库/headless 配置不足时拒绝启动或渲染；不要静默退回随机 Service |

本次仓库验证记录：离线模板与 worker 测试属于本地证据；真实集群扩容、缩容、滚动、设备重连及业务延迟 p50/p95 **未采集**，未在本次开发会话执行真实集群变更。

## 过期注册表清理

开启 `robotSessionSweep.enabled=true` 后，CronJob 默认每5分钟运行一次 `worker -robot-session-sweep`，使用 worker ConfigMap、配置中心引导、Secret 挂载及 worker 镜像；`concurrencyPolicy=Forbid`、Job 截止120秒。进程固定本轮截止时刻，默认每批500行、最多10批、清理总超时1分钟，成功或失败后退出，不启动 Relay 或常驻清理器。

```bash
# 本地具备有效配置与共享MySQL时；该命令实际删除，不是dry-run。
go run ./cmd/worker -robot-session-sweep \
  -robot-session-sweep-batch-size=500 \
  -robot-session-sweep-max-batches=10 \
  -robot-session-sweep-timeout=1m
```

读路径自行判过期，清理延迟不应影响路由正确性。删除复用仓储 `SweepExpired`，再次带过期条件，避免删除选取后已续期的记录。看 Job 成败及日志 `deleted`、`batches`，达到批数上限可由下一轮继续；数据库错误或超时返回非零，不输出成功假象。批大小限制1..10000、批数1..1000、进程超时最大15分钟，CronJob截止最大900秒；配置错误直接失败。本任务没有 dry-run 模式。

## 本机冒烟（进程级）

演练栈已接入 robot-tunnel，可在本机完成协议级冒烟，不接触集群。

```bash
make prod-start                                  # 依赖 + 五进程
# 隧道需要额外两件事：把设备 CA 以文件形式给到进程，以及开启隧道开关。
# 前者由 compose 注入 ROBOT_TUNNEL_CLIENT_CA_FILE=/certs/ca.crt；
# 后者是配置中心的值，默认 false，需发布一个包含以下键的配置版本：
#   robotgateway.tunnel.enabled=true
# 
# 注意：发布必须包含 robotgateway 命名空间下的全部键。只发布被改动的那一个
# 会让快照缺 tokens 的 issuer/kid/max_ttl，隧道会在 RequireComplete 阶段失败。

# 设备侧需要一个在 robot_gateway_device 里注册过、且证书指纹匹配的设备：
#   POST /admin/v1/robots/devices
#   POST /admin/v1/robots/devices/{id}/keys   （预置 JWKS）
# 首版预置即 active（下发只取 active）；轮换版本才是 provisioning，等设备回执。

docker compose -f deploy/compose/prod-rehearsal.yml up -d --build robot-tunnel
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8091/readyz      # 204
curl -s -H 'X-Service-Identity: admin-api' \
  http://127.0.0.1:8091/internal/v1/robots/<robot_id>/route                # 未连接时 409/40900
```

设备握手用任一支持 mTLS 的客户端连 `127.0.0.1:9443`（ServerName 用 `localhost`，
证书取 `var/prod-mtls/client-robot-tunnel.*`），按行发 JSON：

`tunnel_hello` → `tunnel_login_ack` → `auth.keys` → 回 `status` → `capability_manifest`
→ `capability_ack` → `ping` → `pong`。

## 已知缺陷（冒烟时实测，尚未修复）

1. **首次预置的密钥集无法下发**（已修复）。原状：`StageKeys` 只写
   `provisioning`，而 `FrameForAuthenticatedSession` 只取 `active`；转正的唯一
   入口是收到设备 `auth.keys` 回执后的 `MarkProvisioned`，设备又要先收到密钥才
   能回执 —— 真机首次接入会卡在 `tunnel_login_ack` 之后被静默断开（该分支无日志）。
   修法：管理面预置时若该设备没有任何 `active` 版本（含全量吊销后重建信任根），
   预置后立即激活；轮换版本仍保持 `provisioning` 等设备回执。响应里的状态改为
   从库回读，不再硬编码 `provisioning`——否则调用方会以为还要手工激活。
   没有改仓储 `Put` 的语义：`TestKeySetRepositoryActivationAndRotation` 断言的是
   仓储层「预置不等于激活」，那层语义保留，只在管理面用例里区分首版与轮换。

   随访修复（本地冒烟时发现）：首版已是 `active` 后设备回执仍会触发
   `ActivateAfterProvision`，而 MySQL 的 `RowsAffected` 返回的是「实际改变的行数」
   ——把 active 再改成 active 不产生变更、返回 0，被当成「版本不存在」，于是每次
   回执都记一条 `tunnel key activation failed` ERROR。改为在 `RowsAffected=0` 时
   回查一次状态：仍是 `active` 就算成功，只有查不到或状态为 `revoked`/`retired`
   才报 not found（后者不允许靠回执把作废密钥复活）。

2. **隧道在 prod 下曾被 `auth.jwt.secret` 非空约束拦在启动期**。隧道既不签发
   也不校验 JWT，而该密钥按设计只能来自密钥子域、不进快照。现在注入一次性随机
   值来满足约束（不可用于签发，也没有第二份副本）。这是绕过共用校验，根治应让
   配置校验按进程实际依赖裁剪。

## 缓解与恢复

遇到注册表不可用或大量命中后不可达，停止继续滚动/缩容，核对目标 Pod、DNS、NetworkPolicy 与数据库，不通过广播或清表掩盖故障。恢复已知镜像前确认迁移兼容性；设备断连造成的内存订阅/遥测需要重新建立。

回退为无亲和模式时，先显式恢复到单副本、等待设备重连并检查业务，再将 `robotTunnelAffinity.mode="off"` 并发布对应镜像。仍有多副本时不能先关亲和。CronJob可通过 `robotSessionSweep.suspend=true` 暂停后续调度，已有 Job 单独观察结束；不要删除活动注册记录。

## 升级

出现持续设备不可路由、注册表写入失败或业务错误率上升且按上述排查无法在 10 分钟内定位时，停止后续变更并升级机器人网关值班与部署值班；涉及数据库、证书或密钥子域的问题同时升级对应域负责人。升级时附变更窗口、镜像版本、实际 Pod 名/IP/Ready、会话注册表指标、路由命中与失败计数及设备回执与错误日志摘录。

## 相关链接

- [ADR-0023：机器人隧道会话亲和](../adr/0023-robot-tunnel-session-affinity.md)
- [ROS 网关后端接入要求](../design/robotgateway/backend-integration-requirements.md)
- [Runbook 规范](../standards/runbook-standards.md)
- [CI 规范](../standards/ci-standards.md)
- [告警目录](./ALERTS.md)
