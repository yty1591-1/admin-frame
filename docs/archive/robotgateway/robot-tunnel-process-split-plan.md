# 机器人网关隧道独立进程改造执行计划（Robot Tunnel Process Split）

> **归档说明（2026-11-30）**：任务已关闭，本文保留改造与验收记录；下文效力描述为执行时约定。现行进程边界见[架构总纲](../../architecture/overview.md)。

> **状态**：已完成（v1.0，2026-11-29）
> **触发**：`RG-03` 将隧道装配进 `biz-api`，偏离原规划「新增 `cmd/internal/tunnelruntime/`（或并入 biz-api）」中的推荐项；并存在「监听失败不 fail-fast」的实现缺陷
> **基线**：[`robot-gateway-implementation-plan.md`](./robot-gateway-implementation-plan.md)（RG-01～RG-09 已关闭，v1.0）
> **定位**：把 mTLS 设备隧道从 `biz-api` 拆出为独立可执行进程 `cmd/robot-tunnel`，同时修正 fail-fast 语义
> **效力**：本文件的验收标准与门禁对合入具有约束力；任务关闭须附验收命令与输出
> **执行方式**：每条 `RT` 独立提交，验收全绿 + 相关门禁通过 + 文档回写完成，方可标记关闭
> **最后更新**：2026-11-29（RT-01～RT-08 全部关闭）

---

## 一、动机

### 1.1 当前实现的三个结构性问题

| ID | 问题 | 证据 | 后果 |
| --- | --- | --- | --- |
| P-01 | 隧道与 HTTP 入口同进程，信任边界合并 | `cmd/biz-api/register.go` L51 在 `registerRoutes` 内启动隧道 | HTTP 侧的 goroutine 泄漏、连接打满、panic 会直接切断设备通道；`biz-api` 同时持有签名私钥与设备 CA |
| P-02 | 监听失败不 fail-fast | `cmd/biz-api/register.go` L189 把 `ListenAndServe` 丢进 `deps.Background`；`internal/platform/lifecycle/background.go` L50 对任务错误只打日志、不取消 ctx | 9443 被占用或 CA 加载失败时进程仍 healthy，设备全部连不上，`/readyz` 也不报错 |
| P-03 | 会话注册表是进程内 map | `internal/robotgateway/app/session.go` L24 `sessions map[string]SessionState` | 单副本下等于全局真相；扩副本后「设备在线」查询失真 |

### 1.2 设计层已划好边界，装配层又合回去了

`cmd/internal/robotgatewayruntime/runtime.go` L104-L113 的 `NewTunnel` 刻意不装配签名器与权限快照：

```104:110:cmd/internal/robotgatewayruntime/runtime.go
// NewTunnel 装配隧道监听运行时（仅设备通道），不需要 token 签发能力。
//
// 与 New 分开的意义：隧道进程既不需要签发私钥，也不需要权限快照——
// 设备的信任来自 mTLS 客户端证书而不是 IAM；把两者拆开可让隧道进程
// 不持有签名私钥（需求文档 §7：私钥只在签发侧）。
```

说明「隧道应有独立最小依赖集」的判断已经成立，缺的只是进程边界。

### 1.3 尚未满足的运维前提

`deploy/helm/admin-frame/values-prod.yaml` L211-L214 中 `biz` 的 `replicas: 3` 且 `statefulset.enabled: true`。隧道当前默认 `enabled: false`（全部 values 文件均未开启），因此 P-03 尚未在生产暴露；**一旦开启隧道，3 副本各自持有互不相通的部分会话视图**。这是拆分必须与「隧道单副本」约束同时落地的原因。

---

## 二、目标与不做的范围

### 2.1 目标

1. 新增 `cmd/robot-tunnel`，只装配 `NewTunnel`（设备 CA + 仓储 + 会话注册表），**不持有签名私钥、不需要 IAM 权限快照**。
2. `biz-api` 退回纯 HTTP 入口：保留 `POST /biz/v1/robots/token`，移除隧道启动代码。
3. 隧道监听 fail-fast：地址占用、CA 缺失/非法 PEM、空证书池一律启动失败。
4. 隧道监听状态进 `/readyz`，让「进程活着但设备连不上」可见。
5. 隧道进程单副本语义明确（StatefulSet + 独立 Service + NetworkPolicy 保持）。

### 2.2 明确不做（非目标）

- 不改隧道协议（帧格式、`auth.keys` 版本协商、吊销流程保持现状）。
- 不改 token 签发链路与 `robot:*` 权限模型。
- 不做会话注册表的多副本共享（Redis / DB 化）——单副本语义下不需要，留作独立议题。
- 不引入新配置键；复用 `robotgateway.tunnel.*`。

---

## 三、约束与决策

### 3.1 进程 `channel` 选型（必须先定，阻塞 RT-01）

`internal/platform/config/validate.go` L29-L33 的 `channel` 是**封闭枚举**：`admin` / `biz` / `c` / `worker` / `internal`。隧道进程不是 HTTP 入口，`internal` 是唯一语义贴合且已放行的值（`validate_test.go` L44 `TestValidateAcceptsInternalChannel` 已覆盖）。

但 `internal` 会连带两条既有校验，必须在计划里正面处理：

| 校验点 | 位置 | 处理 |
| --- | --- | --- |
| `auth.expected_channel` 必须等于 `channel` | `internal/platform/config/validate.go` L38-L39 | 注入 `auth.expected_channel=internal`，与 `config-api` 同法（`cmd/internal/configboot/deploy.go` L20） |
| `auth.mode=jwt` 时 audience 须含 channel | `internal/security/jwt.go` L91-L95 | 隧道进程不挂 AuthMW，但仍会走平台 `Validate`；需在 values 里给出含 `internal` 的 audience，或确认隧道进程可不启用 `auth.mode=jwt`（见 RT-01 验收项） |
| IAM `channel=worker/c` 强制 `mode=off` | `internal/iam/config/validate.go` L107-L109 | `internal` 不在该限制内；仍需显式 `iam.mode=off` 以免误配 |

> **决策 D-01**：`channel=internal`，`service=robot-tunnel`，`addr=:8091`（仅承载探针，不挂业务路由）。若 RT-01 发现 `auth.mode=jwt` 的 audience 校验无法在不引入 JWT 依赖的前提下满足，则改为在 `internal` 分支下允许 `auth.mode=demo` 仅用于本地、生产仍须给出 audience——此路径需在 RT-01 内以测试固定，不允许留成「看环境碰运气」。

### 3.2 进程骨架：不走 `platform.Run`

`platform.Run` 会无条件启动 HTTP 监听（`internal/platform/bootstrap.go` L304-L315 `serve` → `httpserver.ListenAndServe`），并强制装配 `AuthMW`（L236）、限流、幂等等 HTTP 中间件。

**决策 D-02**：跟随 `cmd/worker` 的既有先例——不调用 `platform.Run`，自建最小装配（`cmd/worker/main.go` L62-L160）：`configboot.Load` → `appconfig.LoadFromValues` → logger → metrics → `platform.OpenDatabase` → `platform.NewIDGenerator` → 自建探针 HTTP（`/healthz` `/readyz` `/metrics`，见 `cmd/worker/main.go` L268-L315）。

依据：可观测性门禁 `scripts/ci/check-observability.sh` L58-L72 只对 `admin-api biz-api c-api` 强制 `platform.Run`，`worker` 已被排除，隧道进程同属「非 HTTP 入口」，纳入该豁免是自洽的；同时避免为了复用 `platform.Run` 而给隧道进程塞入 JWT / 限流 / 幂等这类无用且扩大攻击面的中间件。

### 3.3 单副本语义

**决策 D-03**：隧道 workload 固定 `replicas: 1` + `statefulset.enabled: true`，并在 Helm 里禁止 autoscaling。滚动发布采用 `maxUnavailable: 1`（或 `Recreate`），让设备在发布窗口内集中重连一次，而不是两份会话视图并存。

> 该选择把 P-03 从「必须实现分布式会话」降级为「约束副本数即可」，属有意取舍，需在 RT-06 的文档里写明：**若未来必须多副本，前置条件是会话注册表外置**。

---

## 四、任务分解

### RT-01 新增 `cmd/robot-tunnel` 骨架与配置装载

**范围**：`cmd/robot-tunnel/main.go`、`cmd/internal/appconfig`（如需新增加载入口，不加新键）

**内容**：

- `configboot.Load` 拉取快照；`appconfig.LoadFromValues` 装载，注入进程身份证 `ProcessIdentity{Service: "robot-tunnel", Channel: "internal", Env: boot.Env, Addr: ":8091"}`
- `values["iam.mode"] = "off"`、`values["auth.expected_channel"] = "internal"`
- 强制 `robotgateway.tunnel.enabled=true`（该进程存在的唯一目的就是监听隧道；若配置未开则启动失败，而不是静默退出）
- `configboot.RequireComplete("robot-tunnel", values)` fail-fast
- 装配 logger / metrics / `platform.OpenDatabase` / `platform.NewIDGenerator`，构造 `platform.Deps`
- 自建探针 HTTP：`/healthz`（204）、`/readyz`（DB ping + 隧道监听就绪）、`/metrics`；`addr` 取 `cfg.Addr`

**约束**：不得 import `security` / `iamruntime` / `identityruntime`；不得读取 `robotgateway.signing.private_key`。

**验收**：

- `go build ./cmd/robot-tunnel` 通过
- `rg "signing.private_key|iamruntime|identityruntime" cmd/robot-tunnel/` 无命中
- 单测：缺 `tunnel.enabled=true` 时启动失败；`channel=internal` + `auth.expected_channel=internal` 通过 `Validate`；`iam.mode=off` 通过 IAM 校验
- `go vet ./cmd/robot-tunnel/...`

---

### RT-02 隧道装配与 fail-fast 监听

**范围**：`cmd/robot-tunnel/main.go`、`cmd/internal/robotgatewayruntime/runtime.go`、`internal/robotgateway/transport/tunnel/server.go`

**内容**：

1. **同步取 listener**：在 `tunnel.Server` 增加 `Listen(address string) (net.Listener, error)`，把 `tls.Listen` 从 `ListenAndServe` 里提出来；`ListenAndServe` 改为接收已建好的 listener（保持向后兼容的 `ListenAndServe(ctx, addr)` 可保留为薄封装或直接移除并同步改测试）。
2. 装配顺序：`secretruntime.NewFromEnv` → `ResolveRobotGatewayClientCA` → `NewTunnel` → `Listen`（**任一步失败即 `return err`**）→ 把 listener 交给 accept 循环。
3. accept 循环放进自管 goroutine，返回错误时取消进程 ctx（而不是仅打日志），使探针立即转 not-ready 并由部署侧重启。
4. 注册 `/readyz` 检查项 `robotgateway_tunnel`：listener 已建立且未退出；反例（地址占用 / CA 空池）在启动阶段即失败，不进 readyz。

**验收**：

- `go test ./internal/robotgateway/transport/tunnel/... -count=1`
- 新增单测：`Listen` 在端口已占用时返回错误；`ListenAndServe` 在 ctx 取消后返回 `nil`（沿用现有语义）
- 集成测试：先占住 `127.0.0.1:<port>` 再启动隧道，断言进程装配返回错误（不是「启动成功」）
- `deps.Background` 不再用于隧道监听（`rg "deps.Background" cmd/robot-tunnel/` 无命中）

---

### RT-03 `biz-api` 摘除隧道

**范围**：`cmd/biz-api/register.go`、`cmd/biz-api/main.go`、`cmd/biz-api/register_test.go`

**内容**：

- 删除 `registerRoutes` 中的隧道启动分支（L49-L55）与 `startRobotGatewayTunnel` 整个函数（L164-L198）
- 删除 `main.go` 中对 `appCfg.RobotGateway.TunnelEnabled()` 的引用与相关 import（`crypto/tls`、`secretruntime.ResolveRobotGatewayClientCA` 等）
- 保留 `registerRobotGatewayToken` 与签名私钥解析：签发链路仍在 `biz-api`
- 保留 `config_spec_coverage_test.go` 中对 `robotgateway.tunnel.*` 的排除项（配置键仍存在于快照，只是本进程不用）

**验收**：

- `go test ./cmd/biz-api/ -count=1` 全绿（现有 3 类私钥场景测试保持不变）
- `rg "TunnelEnabled|ListenAndServe|ResolveRobotGatewayClientCA" cmd/biz-api/` 无命中
- 反例：`biz-api` 启动时不再监听 9443（本地起进程后 `netstat` 断言，或单测断言 mux 无隧道分支）

---

### RT-04 部署：新增 `robot-tunnel` workload

**范围**：`deploy/helm/admin-frame/values*.yaml`、`templates/deployment-robot-tunnel.yaml`、`templates/service.yaml`、`templates/service-robot-tunnel.yaml`、`templates/networkpolicy.yaml`、`templates/_helpers.tpl`、`templates/_workload.tpl`、`scripts/ci/check-deploy.sh`

**内容**：

1. `values.yaml` 新增 `workloads.tunnel`（键名待定，建议 `tunnel`）：
   ```yaml
   tunnel:
     enabled: false
     serviceName: robot-tunnel
     channel: internal
     nodeID: 6
     image:
       repository: robot-tunnel
     port: 8091            # 探针端口
     replicas: 1
     statefulset:
       enabled: true
     tunnel:               # 复用现有 tunnel 端口/S-N 逻辑
       enabled: true
       port: 9443
       allowedCIDRs: []
       service:
         enabled: true
         type: ClusterIP
   ```
   > 注意 `workload.tunnel` 与原有 `workloads.biz.tunnel` 的语义重叠：`_helpers.tpl` L73-L80 的 `appConfig` 依赖 `$w.tunnel.enabled` 写入 `listen_addr`/`client_ca_ref`，该逻辑可直接复用。
2. `values-dev/staging/prod/canary` 同步新增该段；**prod 里把 `biz.tunnel` 整段删除或置 `enabled: false`**，避免两个进程争抢 9443。
3. `deployment-robot-tunnel.yaml` 一行渲染（与 `deployment-biz.yaml` 同构）。
4. `service.yaml`：探针 Service 走通用模板即可；`service-robot-tunnel.yaml` 已按 `$w.tunnel` 渲染，只需确认 range 覆盖到 `tunnel`（现模板 L1 已 `range .Values.workloads`，天然适用）。
5. `_workload.tpl`：隧道端口的 condition（L60-L66）已按 `$w.tunnel.enabled`，无需改；确认探针路径用 `http` 端口名指向 `port: 8091`。
6. `networkpolicy.yaml`：隧道入口策略（L1-L40）已按 `$w.tunnel` 生成，需确认 `allowedCIDRs` 为空时仍为 `ingress: []`；新增一条允许 `admin/biz/c` → `tunnel:8091` 的探针访问（若 Prometheus 走 ServiceMonitor 则还需放行监控命名空间）。
7. `check-deploy.sh` L22-L27 的模板存在性清单：追加 `deployment-robot-tunnel.yaml`。

**验收**：

- `bash scripts/ci/check-deploy.sh` 通过（含 3 个 env 的 `helm template`）
- `helm template` 渲染结果中 9443 只出现在 `robot-tunnel` Pod 上，`biz-api` 不再暴露 9443
- `bash scripts/ci/check-oncall.sh`、`check-alerts.sh` 无新增告警缺失（若引入新指标见 RT-05）

---

### RT-05 可观测性接入

**范围**：`scripts/ci/check-observability.sh`、`deploy/observability/**`、`cmd/robot-tunnel/main.go`

**内容**：

- `check-observability.sh` L58 的 `for cmd in admin-api biz-api c-api` 显式加入豁免说明（隧道进程不走 `platform.Run`，理由写进脚本注释），或改为「HTTP 入口进程」白名单并注明 `worker` / `robot-tunnel` 属非 HTTP 入口
- 新增指标（若需要）：隧道在线会话数 `robotgateway_tunnel_sessions`、监听就绪 `robotgateway_tunnel_listening`、帧错误计数。至少保证 `/metrics` 已挂载且 `metrics.New` 采集基础运行时指标
- ServiceMonitor：`servicemonitor.yaml` 按 Service 选择器抓取，需确认新 workload 被选中（否则隧道指标永远不进 Prometheus）；若不希望抓取，显式在 values 里关闭并写明原因

**验收**：

- `bash scripts/ci/check-observability.sh` 通过
- `bash scripts/ci/check-alerts.sh` 通过
- 本地起进程后 `curl :8091/metrics` 出现 `robotgateway` 前缀指标（若新增）

---

### RT-06 构建与 CI 接入

**范围**：`Dockerfile`、`Makefile`、`.github/workflows/image.yml`、`.github/workflows/release.yml`、`scripts/ci/check-observability.sh`（同 RT-05）、`docs/ARCHITECTURE.md`

**内容**：

1. `Dockerfile` 追加 `FROM runtime AS robot-tunnel`（L36-L42 处），保持单 builder + `--build-arg CMD=robot-tunnel`
2. `Makefile`：`build` 目标追加 `build-robot-tunnel`；`docker` 目标追加一条；`docker-push` 的 `for cmd in ...`（L479）追加 `robot-tunnel`
3. `image.yml` matrix（L70-L79）追加 `- cmd: robot-tunnel`；L456 / L496 的 `for cmd in` 同步
4. `release.yml` L179 的 `for pair in` 与 L237 的镜像清单追加 `robot-tunnel`（需同步 release 变量 `D_TUNNEL` 之类，或确认按 digest 映射机制自动覆盖）
5. `docs/ARCHITECTURE.md`：进程清单（L294-L298）新增 `cmd/robot-tunnel`；架构图（L85-L105）补一行 `cmd/robot-tunnel --> app（mTLS 设备通道，不挂 HTTP transport）`

**验收**：

- `make build` 产出 7 个二进制（含 `robot-tunnel`）
- `docker build --target robot-tunnel --build-arg CMD=robot-tunnel -t t:local .` 成功
- `bash scripts/ci/check-observability.sh`、`check-deploy.sh` 通过
- `python scripts/ci/doclink_check.py docs/` 无新增失效链接
- 工作流语法：`actionlint`（若本地可用）或 `check-ci-parity.sh` 通过

---

### RT-07 测试补齐

**范围**：`cmd/robot-tunnel/*_test.go`、`internal/robotgateway/transport/tunnel/*_test.go`

**内容**：

- 装配测试（沿用 `cmd/internal/robotgatewayruntime/tunnel_test.go` 的 `testDeps` + 自签 CA 模式）：
  - CA 缺失 → 启动失败
  - CA 非法 PEM → 启动失败
  - 空证书池 → 启动失败
  - `tunnel.enabled=false` → 启动失败（该进程不允许静默空转）
  - 端口占用 → 启动失败
- 生命周期测试：ctx 取消后 accept 循环退出、listener 关闭、进程返回 nil
- 端到端：复用 `tunnel_e2e_test.go` 的 8 个场景，验证独立进程装配路径下行为一致（至少覆盖「无证书被拒」「provision→ack 激活」「吊销」三条）

**验收**：

- `go test ./cmd/robot-tunnel/... ./internal/robotgateway/... -count=1` 全绿
- 覆盖率：`cmd/robot-tunnel` ≥ 70%（与 `cmd/biz-api` 同口径）；`transport/tunnel` 不低于当前 69.7%
- `bash scripts/ci/check-test-gates.sh` 通过

---

### RT-08 文档与基线回写

**范围**：`docs/robot-gateway-implementation-plan.md`、`docs/backend-integration-requirements.md`（如需）、`docs/README.md`、本文件

**内容**：

- 在 `robot-gateway-implementation-plan.md` §一/§四/§六 追加「RG-03 后续：隧道拆分为独立进程」的记录，说明与原规划「或并入 biz-api」的偏离及最终选择
- 本文件状态从「待启动」改为「已完成」，并在 §六 执行记录逐条回写
- 若 `backend-integration-requirements.md` 描述了进程拓扑，同步（当前调研未见，需确认）
- `docs/README.md` 目录树新增本文件条目（若建立时未加）

**验收**：

- `python scripts/ci/doclink_check.py docs/` 无新增失效链接
- `bash scripts/ci/check-doclinks.sh`（若存在同类脚本）通过

---

## 五、执行顺序与依赖

```text
RT-01 ──► RT-02 ──► RT-03 ──► RT-04 ──► RT-05 ──► RT-06 ──► RT-07 ──► RT-08
  │          │          │
  └ 骨架     └ fail-fast └ 摘除旧路径
```

1. **RT-01 必须先定 `channel` 与骨架**：`channel=internal` 牵动 `auth.expected_channel` / `audience` / `iam.mode` 三条校验，先跑通空进程再谈装配。
2. **RT-02 先于 RT-03**：先让新进程能正确监听并 fail-fast，再摘除 `biz-api` 的旧路径，避免中间态「两边都不监听」。
3. **RT-03 与 RT-04 之间有部署窗口**：同一 release 内完成摘除与新增，`values-prod.yaml` 的 `biz.tunnel` 必须与 `workloads.tunnel` 互斥，禁止同时 enabled（否则 9443 抢占导致 CrashLoop）。
4. **RT-05 / RT-06 可并行**，但都依赖 RT-04 的 workload 键名定稿。
5. **RT-07 跟随 RT-02/RT-03**；**RT-08 最后**。

---

## 六、风险与回滚

| 风险 | 缓解 |
| --- | --- |
| `channel=internal` 触发未预料的校验（audience / expected_channel / IAM） | RT-01 用单测固定三条校验的期望行为，先跑通空进程；不接受「靠环境差异通过」 |
| 拆分期间设备入口中断 | RT-03/RT-04 同一 release 提交；发布窗口前用 `helm template` 断言 9443 归属唯一；灰度环境先验证 |
| 两个进程同时 `tunnel.enabled=true` 争抢 9443 | `check-deploy.sh` 增加断言：全部 values 中 `tunnel.enabled=true` 的 workload 数量 ≤ 1 |
| 隧道单副本成为可用性瓶颈 | 明确取舍（D-03）；文档写明多副本前置条件是会话注册表外置；配 PDB `minAvailable: 1` 与快速重启 |
| 新进程漏挂 `/metrics` 导致监控盲区 | RT-05 验收强制 `curl /metrics`；`check-observability.sh` 增加存在性断言 |
| CI 镜像矩阵漏配导致不发版 | RT-06 覆盖 4 处硬编码清单（Makefile ×2、image.yml ×2、release.yml ×2），并逐条 grep 断言 |

**回滚**：

- 整体回滚：回退 RT-04 的 values 变更 + RT-03 的摘除提交，`biz-api` 恢复承载隧道（旧实现仍在 git 历史中）。
- 部分回滚：仅把 `workloads.tunnel.enabled=false` 且 `workloads.biz.tunnel.enabled=true`，可退回单进程形态，无需回滚代码。
- 无数据库迁移，无数据回滚需求。

---

## 七、验收总表

| ID | 任务 | 优先级 | 状态 | 验收命令 |
| --- | --- | --- | --- | --- |
| RT-01 | 新增 `cmd/robot-tunnel` 骨架与配置装载 | P0 | 已完成 | `go build ./cmd/robot-tunnel` |
| RT-02 | 隧道装配与 fail-fast 监听 | P0 | 已完成 | `go test ./internal/robotgateway/transport/tunnel/...` |
| RT-03 | `biz-api` 摘除隧道 | P0 | 已完成 | `go test ./cmd/biz-api/` |
| RT-04 | 部署：新增 `robot-tunnel` workload | P0 | 已完成 | `bash scripts/ci/check-deploy.sh` |
| RT-05 | 可观测性接入 | P1 | 已完成 | `bash scripts/ci/check-observability.sh` |
| RT-06 | 构建与 CI 接入 | P1 | 已完成 | `make build` + 镜像构建 |
| RT-07 | 测试补齐 | P1 | 已完成 | `go test ./cmd/robot-tunnel/...` |
| RT-08 | 文档与基线回写 | P2 | 已完成 | `python scripts/ci/doclink_check.py docs/` |

---

## 八、执行记录

| 日期 | 任务 | 结果 |
| --- | --- | --- |
| 2026-11-29 | 建档 + 差距核实 | 完成；确认 P-01/P-02/P-03 与三个决策点（D-01 `channel=internal`、D-02 不走 `platform.Run`、D-03 单副本）。核实依据：`cmd/biz-api/register.go` L49-L55/L164-L198、`internal/platform/lifecycle/background.go` L48-L53、`internal/platform/config/validate.go` L29-L39、`internal/security/jwt.go` L91-L95、`internal/iam/config/validate.go` L107-L109、`scripts/ci/check-observability.sh` L58-L72、`deploy/helm/admin-frame/values-prod.yaml` L211-L214、`Dockerfile` L36-L42、`Makefile` L452-L496、`.github/workflows/image.yml` L70-L79/L456/L496、`.github/workflows/release.yml` L179/L237 |
| 2026-11-29 | RT-01 | 完成；新增 `cmd/robot-tunnel`：`channel=internal`、`iam.mode=off`、探针 `:8091`、缺 `tunnel.enabled` 启动失败。验收：`go build` / `go vet` / 6 项单测通过；目录级 `rg` 无 `signing.private_key`/`iamruntime`/`identityruntime` 命中 |
| 2026-11-29 | RT-02 | 完成；`tunnel.Server` 拆出同步 `Listen`/`Serve`；`cmd/robot-tunnel` 装配 CA→服务端证书→Listen→accept，失败即退出；`/readyz` 挂 `robotgateway_tunnel`；补服务端证书环境变量（Go 1.26 `tls.Listen` 硬要求）。验收：tunnel / runtime / secretruntime / robot-tunnel 单测通过；`rg deps.Background cmd/robot-tunnel/` 无命中 |
| 2026-11-29 | RT-03 | 完成；删除 `startRobotGatewayTunnel` 与 `registerRoutes` 隧道分支；保留 token 签发。验收：`go test ./cmd/biz-api/` 通过；`rg TunnelEnabled\|ListenAndServe\|ResolveRobotGatewayClientCA cmd/biz-api/` 无命中 |
| 2026-11-29 | RT-04 | 完成；新增 `workloads.tunnel`（单副本 StatefulSet、探针 :8091、设备 :9443）；biz.tunnel 强制 false；TLS Secret 挂载与 NetworkPolicy 探针放行；`check-deploy` 增加互斥断言与 9443 归属校验 |
| 2026-11-29 | RT-05 | 完成；新增 `robotgateway_tunnel_listening` / `robotgateway_tunnel_sessions`；`check-observability` 将 `robot-tunnel`/`worker` 列为非 HTTP 入口并断言探针端点。验收：`bash scripts/ci/check-observability.sh` 通过 |
| 2026-11-29 | RT-06 | 完成；Dockerfile/`Makefile`/`image.yml`/`release.yml`/`gitee-job` 纳入 `robot-tunnel`；`ARCHITECTURE.md` 补进程表与架构图。验收：`make build` 含 `bin/robot-tunnel` |
| 2026-11-29 | RT-07 | 完成；装配成功/失败、密钥桩、`runWithApp` 取消退出与会话指标刷新用例。验收：`cmd/robot-tunnel` 覆盖率 72.5%；`transport/tunnel` 81.6% |
| 2026-11-29 | RT-08 | 完成；本文件状态改为已完成；`robot-gateway-implementation-plan.md` 追加「RG-03 后续：隧道拆分为独立进程」记录；`docs/README.md` 目录项已存在无需新增 |
