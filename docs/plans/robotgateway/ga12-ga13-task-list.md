# GA-12 / GA-13 实施任务清单（隧道多副本会话亲和）

- 状态：**已实施**。`GA-12` 完成；`GA-13` 代码与离线验证完成，真实集群演练未执行（须单独验收）
- 实施结果与本清单的差异已在正文标注（续期须带连接令牌、客户端回退条件、admin fail-closed、删除缓存字段）；未按原样实现的地方都以「实现时发现」写明原因，不回填成原计划本来就这样
- 依据：[ADR-0023](../../adr/0023-robot-tunnel-session-affinity.md)（外置注册表 + Pod 直连）、[ADR-0021](../../adr/0021-robot-tunnel-internal-control-api.md)（内部通道与错误码）、[契约对齐规划](./contract-alignment-plan.md) `GA-12` / `GA-13`
- 定位：把 ADR-0023 的决策落成可逐条开工、可逐条验收的任务；**本文件不重新论证方案**，方案取舍以 ADR-0023 为准
- 触发条件：`workloads.tunnel.replicas > 1`，或单副本 CPU/连接数成为瓶颈。`replicas=1` 时本清单可整体不执行（现状可用）

## 〇、动手前必须先定的 5 条（否则实现会返工）

这 5 条是 ADR-0023 没有写到实现粒度的部分。每条都给出结论与理由，不必再讨论方案。

### D1 路由视图与排障视图分离：新增 `/route`，`/session` 不改语义

ADR-0023 §5 规定「注册表无记录 → `40900`」，但现有 `GET /internal/v1/robots/{id}/session` 在**本副本**无会话时返回 `40400`（`router.go` `handleSession`），且已被单测与运维文档引用。两者混用会导致：

- `/session` 若改成注册表语义，单副本排障时「本机没有」会变成「设备离线」，反而更难定位；
- `/session` 若保持本地语义，客户端无法用它做跨副本路由，两跳就起不来。

**结论：两个视图分开，各自语义单一。**

| 端点 | 语义 | 未命中 | 注册表故障 |
|---|---|---|---|
| `GET .../session`（既有） | **本副本**会话快照，排障用 | `40400` | 不受影响（只读内存） |
| `GET .../route`（新增） | **集群**会话位置，路由用 | `40900` | `50300` |

`/session` 额外增 `pod`（本副本 pod 名）与 `routable`（注册表是否指向本副本且未过期）两个字段。ADR-0023 §5 的表述以本表为准，需同步回写一行说明。

### D2 `generation` 用随机 token，不用自增序号

ADR-0023 写「每次登录 +1」。真正落地会卡在「拿不到刚写入的值」：`INSERT ... ON DUPLICATE KEY UPDATE generation = generation + 1` 之后必须再 `SELECT` 才能知道自己的代数，多一次往返；若各副本用进程内自增，跨副本会撞号（A、B 各自从 1 开始）。

删除条件只需要**相等比较**（`WHERE robot_id=? AND generation=?`），不需要大小关系。因此：

- `generation` 填 63 位随机整数（`crypto/rand`），列仍是 `BIGINT`，语义改为「连接令牌，仅用于相等比较」；
- 顺带解决同 Pod 重连：设备在 A 断连后立刻重连到 A，旧连接的迟到删除不会删掉新记录（token 不同）。

### D3 headless 地址必须显式注入，不靠拼 Service 名

客户端现有 env 只有 `ROBOT_TUNNEL_INTERNAL_URL=http://<fullname>-tunnel:80`。headless 名是 `<fullname>-tunnel-headless`、容器端口 `8091`，从 Service 名做字符串替换不可靠（chart 的 `serviceName` 可覆盖、端口映射可改）。

**结论：新增两个 env，缺失时视为「不支持两跳」并降级为 Service 直连 + 告警。**

- `ROBOT_TUNNEL_HEADLESS_HOST`：`<fullname>-tunnel-headless.<ns>.svc.cluster.local`
- `ROBOT_TUNNEL_INTERNAL_PORT`：`8091`（可直接由现有 URL 的端口推导，缺省 8091）

### D4 写路径常开、读路径受开关控制

落地 ADR-0023「迁移与回滚」第 1 条：**配置了注册表仓储就始终写**（单副本也写，扩容时无需数据迁移、无需双写切换）；只有**读路径**受 `ROBOT_TUNNEL_AFFINITY`（`on`/`off`，默认 `off`）控制。

否则会陷入「扩容瞬间注册表是空的、要等一轮重连」的空窗。

### D5 Pod 身份来自 downward API

注册表要写 `pod_name` / `pod_ip`，进程内拿不到。用 downward API 注入 `POD_NAME`（`metadata.name`）与 `POD_IP`（`status.podIP`）；两者缺失时（本地 `go run`）退回 `os.Hostname()` 与空 IP，并且**只在 `affinity=off` 下允许**——`on` 时缺失必须启动即失败，否则会写出一批不可路由的记录。

---

## 一、数据契约

### 表结构（迁移 `000047`）

`000046` 已被 `GA-10` 占用，本任务取 `000047`。

```sql
CREATE TABLE IF NOT EXISTS robot_gateway_tunnel_session (
    robot_id   VARCHAR(128) NOT NULL COMMENT '设备 SN',
    pod_name   VARCHAR(253) NOT NULL COMMENT 'StatefulSet pod 名，ordinal 稳定',
    pod_ip     VARCHAR(64)  NOT NULL DEFAULT '' COMMENT 'DNS 解析失败时的直连兜底，空表示未采集',
    generation BIGINT       NOT NULL COMMENT '连接令牌（随机 63 位），仅用于相等比较',
    expires_at DATETIME(3)  NOT NULL COMMENT '最近一次心跳续期后的过期时刻',
    updated_at DATETIME(3)  NOT NULL COMMENT '最后写入时刻',
    PRIMARY KEY (robot_id),
    KEY idx_robot_gateway_tunnel_session_expires (expires_at),
    KEY idx_robot_gateway_tunnel_session_pod (pod_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='隧道会话位置注册表，每设备一行；过期记录由清理任务删除';
```

要点：

- **不建外键**：设备停用后注册表行仍要能被清理任务按 `expires_at` 自行回收，不该依赖设备表级联。
- `expires_at` 索引是清理任务的唯一入口；`pod_name` 索引用于「某 pod 上有多少会话」的运维查询。
- 不存 `keys_ready` / 能力位：这些随会话消失，且 ADR-0021 决策 8 禁止用库旁路会话状态。

### TTL 与续期

- `TTL = 60s`（4 个默认心跳周期，契约 §9.1），写入时 `expires_at = now + 60s`。
- 续期挂在 `ping` 上，但**节流到最小 30s 一次**：心跳 15s 一次，若每条都写，写放大是必要值的 4 倍且无收益（TTL 仍有 2 个周期余量）。
- 判定统一用 `expires_at > now()`，不依赖 `updated_at`。

---

## 二、GA-12 会话注册表与亲和路由

九个子任务，编号 `T1`～`T9`。`T1 → T2 → T3` 严格串行；`T5`、`T8` 可与 `T4` 并行；`T6` 依赖 `T5`；`T7` 依赖 `T3`/`T6`；`T9` 独立。

### T1 迁移 `000047`（会话注册表）

- **落点**：`migrations/000047_create_robotgateway_tunnel_session.{up,down}.sql`
- **验收**：`bash scripts/ci/check-migrations.sh` 通过（up/down 配对、编号连续、无自动迁移）；down 为 `DROP TABLE IF EXISTS`。
- **风险**：建表语句与 ADR 数据模型逐列对齐，尤其 `VARCHAR(253)`（pod 名上限）与 `DATETIME(3)`（毫秒精度，避免 60s TTL 被取整成秒级抖动）。

### T2 领域接口与两套仓储

- **落点**：
  - `internal/robotgateway/domain/tunnel_session.go`：`TunnelSessionRecord` + `TunnelSessionRepository`
  - `internal/robotgateway/infrastructure/memory/tunnel_session.go`
  - `internal/robotgateway/infrastructure/persistence/tunnel_session.go`
- **接口**（语义即契约，注释写清）：

| 方法 | 语义 |
|---|---|
| `Upsert(ctx, rec) error` | 覆盖写入；`generation` 由调用方生成，仓储不加工 |
| `Renew(ctx, rec) (bool, error)` | **条件续期**：`WHERE robot_id=? AND generation=?`，不执行 upsert；返回是否命中 |
| `InsertIfAbsent(ctx, rec) (bool, error)` | **仅补缺**：记录不存在才插入，存在则返回 false（绝不抢占别副本的登记） |
| `Delete(ctx, robotID string, generation int64) (bool, error)` | `WHERE robot_id=? AND generation=?`；返回是否真的删了一行（用于识别迟到删除） |
| `Lookup(ctx, robotID string, now time.Time) (TunnelSessionRecord, error)` | 未命中 → `ErrSessionRecordNotFound`；`expires_at <= now` → `ErrSessionRecordStale`（**两者必须可区分**，否则 `hit/miss/stale` 三态指标做不出来） |
| `SweepExpired(ctx, before time.Time, limit int) (int, error)` | 批量删过期行，带 `limit` 防止长事务 |

- **验收**：内存与 MySQL 两套实现同一组用例
  - `generation` 不匹配的 `Delete` 返回 `false` 且记录仍在（迟到删除不生效）
  - 过期记录 `Lookup` 报 `ErrSessionRecordStale`，未过期报 `ErrSessionRecordNotFound`
  - `SweepExpired` 遵守 `limit`，只删 `expires_at < before`
  - MySQL 版 `Upsert` 必须是单条 `INSERT ... ON DUPLICATE KEY UPDATE`（沿用 `GA-10` 台账的假驱动测试手法）
- **风险**：`Lookup` 不要顺手更新 `updated_at`（读路径写库会让每次调用都产生写事务）。

### T3 应用层亲和服务

- **落点**：`internal/robotgateway/app/affinity.go`
- **结构**：

```go
type SessionAffinity struct {
    repo    domain.TunnelSessionRepository
    sessions *TunnelSessionRegistry // 只用于 /session 的 routable 判定
    podName string
    podIP   string
    ttl     time.Duration           // 默认 60s
    renewEvery time.Duration        // 默认 30s
    now     func() time.Time
    mu      sync.Mutex
    lastRenew map[string]time.Time  // 节流
}
```

- **方法**：`Register(ctx, robotID) (int64, error)`（生成 token 并写库）、`RenewGeneration(ctx, robotID string, generation int64) error`（节流，**必须携带当前连接的令牌**）、`Unregister(ctx, robotID string, generation int64) error`（吞掉「已不是自己的记录」）、`Lookup(ctx, robotID) (Routing, error)`。
- **续期必须带令牌的原因（实现时发现）**：只按 `robot_id` 续期时，同一 pod 上「旧连接」的心跳会把 `expires_at` 续到新连接的记录上——旧连接已死但记录看起来活着，平台会一直往一个没有会话的副本发请求。带上令牌后条件更新自然失配，旧连接续不动新记录。
- **验收**：
  - `Register` 写失败时**仍返回可用 token 与 nil 之外的错误**，由调用方决定不阻断登录——即 `Register` 返回 `(token, err)`，`token` 一定非零，便于断开时仍能尝试删除。
  - `Renew` 在 30s 窗口内不触发仓储调用（fake repo 计次断言）。
  - `Unregister` 对 `Delete` 返回 `false` 只记 debug，不报错。
  - `Lookup` 把 `ErrSessionRecordNotFound` / `ErrSessionRecordStale` 原样上抛，不在这里翻译成 HTTP 码。

### T4 隧道接入点：登录写、心跳续、断开删

- **落点**：`internal/robotgateway/transport/tunnel/server.go`
  - `Options` 增 `Affinity *app.SessionAffinity`
  - `server.go` 的 `track()`：连接替换、本地状态初始化与 `Register` 在**同一把 `s.mu`** 内完成，保证「`s.conns` 的当前连接」与「注册表里的当前记录」是同一次登记；失败只 `Warn` + 计 `affinity_write_failures_total`，**不 return**
  - `untrack()` 只在 `s.conns[robotID] == sc` 时才清会话态与订阅：旧连接退出不得清掉新连接的状态
  - 心跳调 `RenewGeneration(ctx, robotID, sc.generation)`，令牌来自本连接
  - `defer` 顺序：`defer Unregister(robotID, generation)` 必须在 `defer s.sessions.Disconnected()` **之前**注册（LIFO 决定它先执行），否则内存状态已清，`Register`/`Unregister` 的 routable 判定会读到空
  - `handlePing` 内追加 `s.affinity.Renew(ctx, robotID)`（自身节流，失败只 Warn）
- **验收**（e2e，新增到 `tunnel_e2e_test.go`）：
  - 登录后 `repo.Lookup` 能查到，`pod_name` 等于注入值
  - 断开连接后记录被删（等删除异步完成）
  - 连发 3 次 `ping`，仓储 `Upsert` 只发生 1 次（节流生效），且 `expires_at` 前移
  - `Affinity=nil` 时零写入，既有用例全绿（单副本无回归）
- **风险**：注册发生在 `Connected` 之后、`tunnel_login_ack` 之前会拖慢登录成功时间。注册必须**异步或超短超时**（建议 500ms 上下文超时），设备不应为平台的路由表付延迟。

### T5 内部 API：`/route` 新增，`/session` 增两字段

- **落点**：
  - `internal/robotgateway/transport/internalapi/router.go`：`Tunnel` 接口增 `Route(ctx, robotID) (Routing, error)`；新增 `GET /internal/v1/robots/{robot_id}/route`；`sessionResponse` 增 `pod`、`routable`
  - 所有内部响应统一加 `X-Robot-Tunnel-Replica: <pod_name>` 头
- **错误映射**（`respondError` 扩展）：

| 情况 | HTTP / 业务码 | 备注 |
|---|---|---|
| `/route` 未命中 | `409` / `40900` | 设备不在任何副本 |
| `/route` 记录过期 | `409` / `40900`（文案含 `stale`） | 与未命中同码，文案区分 |
| `/route` 仓储故障 | `503` / `50300` | **不得复用 40900**（ADR-0023 §5） |
| `/session` 本副本无会话 | `404` / `40400` | 语义不变 |

- **验收**（`router_test.go`）：四态各一条；`/session` 在 affinity off 时 `pod` 有值、`routable=false`。

### T6 客户端两跳与回退

- **落点**：`cmd/internal/robottunnelclient/client.go`
- **改造点**：
  - 新增 `endpoints(ctx, robotID) ([]string, error)`：`affinity=on` 时 `GET /route` → 候选列表为 `[http://<pod>.<headlessHost>:<port>, http://<pod_ip>:<port>]`
  - **回退条件必须可判定为「请求未发送」**：用 `httptrace` 的 `GotConn` / `WroteRequest` 标志，仅当「未取得连接 + 未写出请求 + 非超时/取消 + 错误是 DNS 或 dial」才回退地址。把「连接失败」笼统当作可回退会把「连上了但响应丢失」也算进去，导致运动指令执行两次
  - 所有既有方法（keys / subscriptions / publish / services:call / telemetry / session）统一走 `resolveEndpoint`，**不允许个别方法直连 Service**（漏一个就会出现「有时通有时不通」）
  - 新哨兵：`ErrAffinityUnreachable`（→ 40900 文案 `affinity_unreachable`）、`ErrRegistryUnavailable`（→ 50300）
  - 缓存：**一期不做**（ADR-0023 负面第 1 条）。不保留 `affinityCacheTTL` 之类未使用字段——死字段会让下一位实现者以为缓存已存在，只是没打开
- **验收**（`client_test.go`，httptest 起两个假 pod + 假 registry）：
  - 命中时请求打到 pod 的 host 而非 Service
  - `pod_ip` 回退路径可达（DNS 名故意不可解析）
  - pod 全不可达（建连即被拒）→ `ErrAffinityUnreachable`，且只发出一次业务请求
  - **已发送后断连 / 响应截断 / 超时** → `RequestError{ResultUnknown: true}`，`errors.Is(ErrOutcomeUnknown)` 为真，只发一次，不误计 pod 不可达
  - 每逻辑写请求使用独立随机幂等键；DNS→IP 回退沿用同一键（否则回退会被服务端当成两个请求）
  - 禁止自动跟随 redirect、禁用 Transport 连接复用与 `GetBody` 自动重放；身份头不外泄
  - `/route` 返回的 pod / pod_ip / 端口非法 → `ErrInvalidRoute`，不拼出畸形 URL
  - `/route` 返 50300 → `ErrRegistryUnavailable`，不降级成直连（降级会掩盖故障）
  - affinity off → 全部请求仍打 Service（对照用例，防止开关失效）

### T7 开关、身份与装配

- **落点**：`cmd/internal/robotgatewayruntime/runtime.go`、`cmd/robot-tunnel/main.go`、`cmd/admin-api/register.go`
- **配置**：

| 变量 | 进程 | 缺省 | 说明 |
|---|---|---|---|
| `ROBOT_TUNNEL_AFFINITY` | 两端 | `off` | `on` 时读路径走注册表 |
| `POD_NAME` / `POD_IP` | tunnel | 空 | downward API；`affinity=on` 且为空 → 启动失败 |
| `ROBOT_TUNNEL_HEADLESS_HOST` | admin | 空 | `affinity=on` 且缺失 → 配置错误：请求明确失败并记 Error，**不静默降级为 Service**（降级在多副本下会随机 40900） |
| `ROBOT_TUNNEL_INTERNAL_PORT` | admin | `8091` | 可省 |

- **验收**：`go build ./...`；三类组合各一条用例（tunnel `on` 缺 POD_NAME 启动失败、admin `on` 缺 headless 请求明确失败并记 Error、全 `off` 无行为变化）。

### T8 指标

- **落点**：`internal/robotgateway/observability/tunnel.go`（`RegisterTunnel`）+ `client.go` 侧不注册指标（客户端属调用方进程，用日志计数，避免两边口径打架）
- **指标**（标签集锁定）：

| 指标 | 标签 | 语义 |
|---|---|---|
| `robotgateway_affinity_lookup_total` | `result=hit\|miss\|stale\|error` | 注册表查询结果 |
| `robotgateway_affinity_write_failures_total` | 无 | 登录写失败（ADR-0023 决策 6 的告警依据） |
| `robotgateway_affinity_pod_unreachable_total` | 无 | 命中但连不上 pod |

- **验收**：`observability` 单测断言四个标签值都能被 `testutil.ToFloat64` 取到；`refreshTunnelSessionMetrics` 无需改动（`robotgateway_tunnel_sessions` 已按副本采集）。
- **风险**：不要把 `pod` 做标签（ordinal 会随扩缩容变化，序列数不可控）；pod 维度靠 `X-Robot-Tunnel-Replica` 头与日志。

### T9 过期记录清理任务

- **落点**：`cmd/worker/robot_session_sweep.go`（照 `certification_sweep.go` 的「一次性模式 + flag」写法）、`cmd/worker/main.go` 增 `-robot-session-sweep`、`deploy/helm/admin-frame/templates/cronjob-robot-session-sweep.yaml`（照 `cronjob-certification-sweep.yaml`）
- **为什么是 CronJob 而不是常驻定时器**：与既有 `-certification-sweep` 一致——一次性进程的成败直接体现在 Job 状态，且不会在多副本 API 间重复执行。
- **验收**：`-robot-session-sweep` 在本机 dry-run 输出删除行数；CronJob 渲染通过 `helm template`；`SweepExpired` 单测覆盖 `limit`。

---

## 三、GA-13 多副本部署与演练

四个子任务，`T10`～`T13`。`T10`/`T11` 可并行；`T12` 依赖全部 GA-12 任务。

### T10 chart 放开副本与 PDB

- **落点**：`deploy/helm/admin-frame/values.yaml`（`workloads.tunnel`）、必要时 `templates/_workload.tpl`
- **现状**：`replicas: {{ $w.replicas }}` 与 StatefulSet 分支已模板化，`serviceName: <fullname>-tunnel-headless` 已生成，**无需改模板**；缺的是：
  - `tunnel.replicas` 默认仍为 1（保留），注释从「会话态禁止扩缩」改为「扩容前须先 GA-12」
  - `tunnel.pdb.enabled: true`、`minAvailable: 1`（`replicas>1` 时才有意义；单副本时 PDB 会阻塞节点排水，需在注释里写明）
  - 可选：`podAntiAffinity` 软反亲和（`topologyKey: kubernetes.io/hostname`, `weight: 100`），避免两副本同节点——节点故障会同时掉两个
- **验收**：`helm template --set workloads.tunnel.enabled=true --set workloads.tunnel.replicas=2` 渲染出 2 副本 StatefulSet + headless Service + PDB；`helm lint` 0 failed。

### T11 headless 与 NetworkPolicy 复核（结论：不改规则）

- **核查**：`networkpolicy.yaml` 的 `allow-tunnel-probes` 按 **pod 选择器**（`component: tunnel`）+ 端口 `8091` 放行 `admin/biz/c/worker/config`。直连 `<pod>.<headless>:8091` 与访问 Service 在 L3/L4 上无差别，**现有规则已覆盖**，无需新增。
- **需要补的**：`values.yaml` 注入 `ROBOT_TUNNEL_HEADLESS_HOST`（`{{ fullname }}-tunnel-headless.{{ .Release.Namespace }}.svc.cluster.local`）与 `POD_NAME`/`POD_IP`（downward API），并在 `_workload.tpl` 里按 `tunnel.enabled` 守卫。
- **验收**：渲染产物 grep 断言——admin 有 headless host、tunnel 有 `POD_NAME`（`fieldRef: metadata.name`）与 `POD_IP`（`fieldRef: status.podIP`）；`replicas=1` 时不注入 `POD_IP` 也可（写空）。

### T12 缩容 / 滚动演练脚本

- **落点**：`scripts/ops/robot-tunnel-drill.sh`（照 `game-day-drill.sh`：`set -euo pipefail`、离线自检 + `--json --artifact`）
- **两种模式**：
  - `--offline`：只核对前提（注册表表存在、CronJob 存在、PDB `minAvailable`、`ROBOT_TUNNEL_AFFINITY` 已注入、headless Service 存在）
  - `--live`：需 kubeconfig，执行「记录会话数 → 缩容 2→1 → 计时等设备重连 → 再记录」，输出对比表
- **必须记录的三个数**（ADR-0023 验收口径）：缩容前各 pod 会话数、断连后退避重连耗时（P50/P95）、恢复后会话分布。
- **验收**：`--offline` 在 CI 与本地均可跑并通过；`--live` 的产物 JSON 落到 `docs/incident/drills/artifacts/`。

### T13 运维说明与容量口径

- **落点**：`docs/runbooks/robot-tunnel-scaling.md`（照 `docs/runbooks/_TEMPLATE.md`），并在 `docs/runbooks/README.md` 登记
- **必须写清的 4 条**（都是会让人误判的语义）：
  1. **扩容只增加新连接容量**，存量设备不会迁移；扩容后分布不均衡属预期，不要当成故障。
  2. **不要按 CPU 配 HPA**：会话态进程 CPU 与驻留连接数不成正比，HPA 会在设备数稳定时反复扩缩，每次都是一轮重连。按连接数人工扩容。
  3. **缩容前先看注册表**：`SELECT pod_name, COUNT(*) ... GROUP BY pod_name` 给建议；单副本时记得 PDB 会阻塞排水。
  4. **`40900` 与 `affinity_unreachable` 的排查方向不同**：前者查设备，后者查 pod（`kubectl logs <pod>`、headless DNS、NetworkPolicy）。
- **验收**：`check-doclinks` 通过；`docs/runbooks/README.md` 有入口。

---

## 四、验收矩阵（一张表交底）

| 场景 | 期望 | 覆盖任务 |
|---|---|---|
| 设备登录（affinity 任意） | 注册表有记录，`pod_name` 正确 | T4 |
| 注册表写失败 | 登录成功；`affinity_write_failures_total` +1；`/session.routable=false` | T3/T4/T5 |
| 心跳续期 | 30s 内重复 ping 只写一次；`expires_at` 前移 | T3/T4 |
| 设备断开 | 记录被删（token 匹配才删） | T2/T4 |
| 旧连接迟到删除 | 新记录存活 | T2 |
| `/route` 命中 | 200 + `pod`/`pod_ip` | T5 |
| `/route` 未命中 / 过期 | 40900（过期文案含 `stale`） | T5 |
| `/route` 仓储故障 | 50300 | T5/T6 |
| Pod 不可达 | 40900 + `affinity_unreachable`，不重发业务帧 | T6 |
| affinity `off` | 全部请求走 Service；注册表零读取（写入仍进行） | T6/T7 |
| `affinity=on` 且缺 `POD_NAME` | 进程启动失败 | T7 |
| `replicas=2` 渲染 | 2 Pod + headless + PDB | T10 |
| 缩容 2→1 | 演练记录含三个数 | T12 |

## 五、提交切分

按「可独立回滚」切三段，每段自带测试：

1. `feat(robotgateway): 会话注册表与登录写入` — T1、T2、T3、T4（+ T8 的写失败指标）。单副本下无行为变化，可先合。
2. `feat(robotgateway): 亲和路由与两跳客户端` — T5、T6、T7（+ T8 其余指标）。读路径由开关控制，默认 `off` 即等价旧行为。
3. `chore(deploy): 隧道多副本与演练` — T9、T10、T11、T12、T13。`replicas` 默认仍为 1，仅放开能力。

**回滚顺序相反**：缩容到 1 → `ROBOT_TUNNEL_AFFINITY=off` → 回滚镜像。表保留不读（ADR-0023 迁移与回滚第 3 条）。

## 六、门禁命令

```bash
go build ./...
go test ./internal/robotgateway/... ./cmd/internal/robottunnelclient/ ./cmd/robot-tunnel/... ./cmd/worker/... -count=1
golangci-lint run ./internal/robotgateway/... ./cmd/internal/robottunnelclient/ ./cmd/robot-tunnel/... ./cmd/worker/...
bash scripts/ci/check-migrations.sh
bash scripts/ci/check-layering.sh
bash scripts/ci/check-doclinks.sh docs
bash scripts/ci/check-openapi.sh          # 若改了内部契约
helm template af deploy/helm/admin-frame --set workloads.tunnel.enabled=true --set workloads.tunnel.replicas=2
bash scripts/ops/robot-tunnel-drill.sh --offline
```

## 七、不做的事（明确排除，避免被当成遗漏）

- **drain 工具**（主动踢设备触发迁移）：ADR-0023 未决 3，出现「扩容后长期不均衡」的实际诉求再做。
- **注册表迁 Redis**：ADR-0023 未决 2，设备数 > 2000 或需要跨集群共享时再评估。
- **跨集群 / 多可用区路由**：ADR-0023 未决 4，需与网络拓扑决策一并立 ADR。
- **客户端结果缓存**：默认关闭，先观测真实 `/route` QPS 再决定。
- **`/session` 改为集群视图**：见 D1，两个视图分离。

## 八、变更记录

| 日期 | 版本 | 变更 | 依据 |
|---|---|---|---|
| 2026-12-01 | v1.0 | 新建；把 `GA-12`/`GA-13` 拆成 `T1`～`T13`，含 5 条动手前裁决、数据契约、验收矩阵与提交切分 | [ADR-0023](../../adr/0023-robot-tunnel-session-affinity.md)、[契约对齐规划](./contract-alignment-plan.md) |
