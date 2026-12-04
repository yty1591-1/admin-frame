# 剩余工作规划（Remaining Work Plan）

> **状态**：规划生效（v1.0，2026-12-01）；基线 `a6a7195` / tag `v1.5.0`（2026-11-30）  
> **定位**：把 `v1.5.0` 之后仍然开放的工作收敛为**可执行、可验收、可回滚**的任务包；只承接既有计划与已发现缺口，不新增业务域功能  
> **效力**：本文件的任务范围、验收标准与门禁对合入具有约束力；关闭条目须回写「八、状态跟踪」并附验收命令与输出  
> **适用范围**：`cmd/`、`internal/`、`pkg/`、`.github/`、`scripts/ci/`、`deploy/`、`frontend/`、`docs/`  
> **不适用范围**：`ENT-25` ABAC/组织树（已定暂缓，先立 ADR）；已闭环的 configcenter M1–M3、filestore、identity 领域整改  
> **关联**：[生产就绪实施规划](./platform/production-readiness-implementation-plan.md)、[前端整改计划](./frontend/frontend-remediation-plan.md)、[契约对齐规划](./robotgateway/contract-alignment-plan.md)、[后端接入要求](../design/robotgateway/backend-integration-requirements.md)、[CI 规范](../standards/ci-standards.md)、[Git 规范](../standards/git-standards.md)、[发布自检](../release/CHECKLIST.md)、[规范路线图](../standards/standards-roadmap.md)  
> **执行方式**：每个 `RW-*` 任务包独立 MR；验收标准全绿 + 对应门禁通过 + 文档回写完成，方可标记关闭；P0 关闭须附命令与输出  
> **最后更新**：2026-12-01（新建；纳入 Trivy 暖库收口、robot-gateway 契约对齐、前端取证与触发式 P2）  
> **变更方式**：调整范围、优先级或验收标准须同步「八、状态跟踪」与「九、风险登记」，经架构 Owner Review

---

## 目录

1. [基线与结论](#一基线与结论)
2. [任务全景](#二任务全景)
3. [P0 立即收口](#三p0-立即收口)
4. [P1 契约对齐（robot-gateway）](#四p1-契约对齐robot-gateway)
5. [P1 前端取证](#五p1-前端取证)
6. [P2 触发式与挂账](#六p2-触发式与挂账)
7. [工程卫生与文档](#七工程卫生与文档)
8. [状态跟踪](#八状态跟踪)
9. [风险登记与回滚](#九风险登记与回滚)
10. [门禁与验收命令](#十门禁与验收命令)
11. [变更记录](#十一变更记录)

---

## 一、基线与结论

### 1.1 基线

| 项 | 取值 |
|---|---|
| 代码基线 | tag `v1.5.0`，HEAD `a6a7195`（2026-11-30 20:19），`main` 与 `gitea/main` 同步 |
| 工作区 | 3 个未提交文件（Trivy 多源与暖库改造），`git diff --check` 通过 |
| 最近全量门禁 | 2026-11-30 17:17 `make ci` 全绿（WSL，45 个迁移 applied，六进程二进制产出） |
| 代码规模 | Go 1403 文件 / 486 个测试文件；`pkg/` 45 包；迁移 45 个；ADR 20 篇；TODO/FIXME = 0 |
| 远端可核实性 | 当前会话不可核实：`gitea` 无凭据（`SEC_E_NO_CREDENTIALS`），GitHub 443 不可达 |

### 1.2 进度快照

| 领域 | 完成度 | 剩余 |
|---|---|---|
| 平台生产就绪 | `ENT-01`～`ENT-19` 完成（19/25） | `ENT-20`～`ENT-24` 均为有触发条件的 P2；`ENT-25` 暂缓 |
| 配置中心 | M0–M3 完成 | 仅按需 M4（规模化），暂无触发 |
| 文件存储 | FS-R01～R08 关闭，计划闭环 | 只剩 staging 演练类运维挂账 |
| 前端 | 33 项中 26 项完成 | 5 项进行中（FE-G-01/FE-S-02/FE-T-04/FE-D-01/FE-D-02）、2 项未开始（FE-B-06/FE-D-03） |
| 机器人网关 | 控制面已对齐 0.1.0（`GA-02`～`GA-08` 关闭） | 数据面 `GA-09`（业务帧/遥测）、`GA-06b`（吊销 HTTP 通道） |
| CI/工程治理 | 40+ 门禁、CI-01～CI-18 全量落地 | Trivy 暖库改动未提交且触发 CI-16，见第三节 |

### 1.3 结论

1. **主干无阻塞**：`v1.5.0` 已可发布，`go build ./...` 与 `go test ./internal/... ./pkg/...` 当前全绿。
2. **唯一活跃改动需要先收口**：Trivy 暖库新增了 `trivy-db` job 但未在 `check-ci-parity.sh` 登记，`make ci` 与 Gitee `arch` 会红（CI-16）。
3. **网关契约风险已收敛**：旧草案与 0.1.0 的差异（`capability_manifest/ack`、`ping/pong`、`auth.keys` 回执、`auth.revoke_keys` 方向）已按[机器人网关契约对齐开发规划](./robotgateway/contract-alignment-plan.md) `GA-02`～`GA-08` 修正并补测；剩余"控不了"部分由数据面 `GA-09` 承接。
4. **共同阻塞是 staging**：前端 4 项取证、`ENT-07/17/18/19` 挂账全部等 staging 集群与凭据，应作为 M2 的统一前置。

---

## 二、任务全景

| 优先级 | 主题 | 任务 | 触发/依赖 |
|---|---|---|---|
| P0 | CI 收口 | `RW-01` Trivy 暖库 + CI-16 | 无（改动已在工作区） |
| P0 | 仓库卫生 | `RW-02` stash / coverage / 工作区 | 无 |
| P0 | 发布留痕 | `RW-03` v1.5.0 发布记录 | 无 |
| P1 | 网关契约 | `RW-11`～`RW-17` | `RW-10` 固件版本确认 |
| P1 | 前端取证 | `RW-20`～`RW-25` | 远端 CI + staging |
| P2 | 平台规模化 | `RW-30`～`RW-34` | 各自触发条件 |
| P2 | staging 挂账 | `RW-35` | staging 就绪 |
| P2 | 新增平台面 | `RW-36` configcenter M4、`RW-37` Registry/SN/CA | 放量 / 量产 |

关键路径：`RW-01` → 推送并观察 image pipeline → `RW-10` →（若固件 ≥0.1.0）`RW-11`～`RW-16` → 真机联调；`RW-20`～`RW-25` 与 `RW-35` 并行等待 staging。

---

## 三、P0 立即收口

### RW-01 Trivy 暖库与多源回退收口

- **目标**：让"8 路矩阵并发冷拉 Trivy DB 撞 ECR Public 配额"的修复可合并、可验证。
- **现状**：`.github/workflows/image.yml` 新增 `trivy-db` job 并改为多源列表；`scripts/ci/check-image-scan.sh`、[CI 规范](../standards/ci-standards.md) 已同步；均未提交。
- **落点**：`scripts/ci/check-ci-parity.sh` 的 `PARITY` 表补 `[trivy-db]="image-scan"`（或新建专用 make 目标并登记）；`.github/workflows/image.yml`、`docs/standards/ci-standards.md`、`scripts/ci/check-image-scan.sh` 提交。
- **验收**：
  1. `make check-ci-parity` 绿，且 `bash scripts/ci/check-ci-parity.sh` 对 `image.yml` 无 `CI-16` 输出。
  2. 推送后 image pipeline 8 路任务日志无 `TOOMANYREQUESTS: Data limit exceeded`。
  3. `trivy-db` job 日志显示缓存命中或 DB 下载一次成功，matrix job 复用同一 `TRIVY_CACHE_DIR`。
- **风险**：暖库 key（`cache-trivy-<UTC 日期>`）与 trivy-action@0.36 内置缓存 key 是否对齐只能靠首跑验证；不对齐不破坏功能，但限流问题等于未解。

### RW-02 仓库卫生与构建产物

- **目标**：消除会误导后续排查的残留状态。
- **落点**：
  - 4 个 stash（`feat/filestore` 与 `feat/robot-gateway-integration` 残留）逐一 `git stash show -p` 确认已并入 HEAD，确认后删除。
  - 删除仓库根 `coverage.out`（2026-11-30 产物，已 gitignore 且引用了已迁移的 `scripts/tools/configcenter-drill` 包，`go tool cover -func` 报 `no required module provides package`），改由 `make test-ci` 重新生成并核对可解析。
- **验收**：`git stash list` 为空；`go tool cover -func=coverage.out` 退出码 0 并能输出 total；`git status --porcelain` 仅剩本计划等预期新增。

### RW-03 v1.5.0 发布记录

- **目标**：补齐"有 tag 无版本化发布记录"的缺口。
- **落点**：`docs/release/` 下新增 `v1.5.0.md`（tag、commit、镜像 tag/digest、SBOM 与签名状态、回滚点）；[发布自检](../release/CHECKLIST.md) 勾选留痕。
- **验收**：记录中的 commit 与 `git rev-list -n1 v1.5.0` 一致；镜像 digest 可被 `crane digest` 复核（有 registry 凭据时）；CHECKLIST 对应项有结论而非空白。

---

## 四、P1 契约对齐（robot-gateway）

> 依据：上游 `ros-gateway` 0.1.0 与[后端接入要求](../design/robotgateway/backend-integration-requirements.md) / [契约对齐规划](./robotgateway/contract-alignment-plan.md)。本仓库现状：`internal/robotgateway/`、`cmd/robot-tunnel`、[隧道服务](../../internal/robotgateway/transport/tunnel/server.go)。

### RW-10 固件版本与契约判定（前置）

- **目标**：在动代码前确定现场固件是否已带 `capability_manifest`。
- **落点**：设备侧确认 `firmware_version`；若 ≥ 0.1.0（manifest 于 2026-11-29 落地）执行 `RW-11`～`RW-16`；若仍为旧固件，在本计划记录兼容矩阵并只做 `RW-11`、`RW-17`。
- **验收**：结论写入本计划「九、风险登记」并回写[后端接入要求](../design/robotgateway/backend-integration-requirements.md)；附设备实际 `tunnel_hello` 首帧原文。

### RW-11 `tunnel_hello` 字段与版本台账

- **现状**：只解析 `op`/`robot_id`/`version`，`firmware_version`/`ros_profile` 全仓库无引用。
- **落点**：解析并校验 `firmware_version`（三段式）、`ros_profile`（`spike`/`rk3588`）、可选 `ros_distro`；缺失按"未知版本"记录而非拒绝；写入设备台账供灰度决策。
- **验收**：e2e 覆盖三例——缺字段仅记录、非法 semver 记录、未知 profile 记录；均不阻断登录。

### RW-12 `capability_manifest` / `capability_ack`

- **现状**：全仓库无该 op；登录后只等 `auth.keys.ack`。
- **落点**：新增帧类型与状态；按租户/工单裁剪 `granted`；校验 `revision`（不一致回 `internal` 且不装载）；`granted` 为空等价吊销；`ack` 静默不等待回执。
- **验收**：mock 设备发清单→平台 ack→业务帧通过；不发 ack→全 `deny_scope`；`revision` 不符→`internal` 且授权不变；越权 `granted` 被裁剪。

### RW-13 心跳 `ping` / `pong`

- **现状**：会话循环不回应任何入站帧，`ping` 被静默丢弃。
- **落点**：入站 `ping` 回 `pong`（带 `ts_ms`）；补单测。
- **验收**：真机/模拟器心跳窗口内无断连；会话存活 ≥ 10 个心跳周期。

### RW-14 `auth.keys` 回执语义兼容

- **现状**：平台等 `auth.keys.ack{version}` 才 `MarkProvisioned`；0.1.0 只回 `status`，无 ack。
- **落点**：以 `status` 为成功回执激活，同时保留 `auth.keys.ack` 兼容窗口（两路都置激活，幂等）。
- **验收**：两种回执均能激活；重复回执不重复激活；无回执超时保持 fail-closed。

### RW-15 `auth.revoke_keys` 方向纠正

- **现状**：按"设备→平台"处理并回 `auth.revoke_keys.ack`；契约要求平台→设备。
- **落点**：改为平台主动下发，设备清空信任密钥并回 `status`；关闭旧入站分支或降级为告警。
- **验收**：下发后新 token 鉴权全部失败；重新下发 `auth.keys` 后恢复；旧设备发来的 `auth.revoke_keys` 不再被当作吊销授权。

### RW-16 契约用例补齐

- **落点**：把上游隧道协议 §13 的 18 条用例（见[契约对齐规划](./robotgateway/contract-alignment-plan.md) / [后端接入要求](../design/robotgateway/backend-integration-requirements.md)）落成 e2e 表，纳入 `make test-ci` 覆盖范围。
- **验收**：18 条全绿；其中至少 3 条能在旧实现上失败（证明用例有效）：无 ack 零权限、revision 不符、紧凑 `"ok": true` 断链。

### RW-17 文档基线同步

- **落点**：[后端接入要求](../design/robotgateway/backend-integration-requirements.md) 替换为与 0.1.0 对齐的基线（`tunnel_hello` 示例补 `firmware_version`/`ros_profile`，新增 manifest 章节）；scope 表与 `internal/robotgateway/domain/capability.go` 双向对账。
- **验收**：`bash scripts/ci/check-doclinks.sh docs/design/robotgateway` 绿；`grep -R "SN-ROBOT-001" docs/design/robotgateway` 无残留；scope 名单与代码一一对应。

---

## 五、P1 前端取证

> 依据：[前端整改计划](./frontend/frontend-remediation-plan.md) §八 状态表。以下 6 项均只差"证据"，不再新增实现。

| ID | 任务 | 验收（证据形态） |
|---|---|---|
| `RW-20` | FE-G-01 frontend job 首跑与红灯取证 | 在 `.vue` 造 lint 错、在 `main.ts` 造类型错各一次，PR 均为红；截图或 run URL 归档 |
| `RW-21` | FE-S-02 安全头实机核验 | staging `curl -sI` 含 5 个安全头且 CSP 为 Report-Only；观察期无阻断性违规 |
| `RW-22` | FE-T-04 E2E nightly 核实 | GitHub Actions nightly 最近一次结果 + 失败重跑策略记录 |
| `RW-23` | FE-D-01/02 规范转正 | 转正条件（安全脚本、覆盖率门槛、首跑红灯）全部满足后置"生效"，进 L1 表 |
| `RW-24` | FE-B-06 staging 发布+回滚演练 | 发布、回滚各一次，产物 git SHA 与镜像 tag 可追溯 |
| `RW-25` | FE-D-03 ARCHITECTURE 指针 | 架构总纲指向前端专文，链接进入 `check-doclinks` |

---

## 六、P2 触发式与挂账

| ID | 任务 | 触发条件 | 备注 |
|---|---|---|---|
| `RW-30` | `ENT-20` WAF/网关/mTLS/安全头 | 公网暴露或等保要求 | 与 `RW-21` 有重叠，先做前端侧 |
| `RW-31` | `ENT-21` CODEOWNERS + 分支保护 + 文档站点 | 协作人数增加 | 分支保护需管理员勾选，非代码可完成 |
| `RW-32` | `ENT-22` 容量模型与成本治理 | 放量前 | 需先有 staging 真实负载数据 |
| `RW-33` | `ENT-23` 读副本/多区域 | 明确可用性目标 | 依赖数据库拓扑决策 |
| `RW-34` | `ENT-24` CDC/数仓/报表 | 运营分析需求立项 | 不做实时链路，优先批处理 |
| `RW-35` | staging 挂账包 | staging 集群与凭据就绪 | 含 `ENT-07` 云 KMS/不停机轮换、`ENT-17` 集群凭据与 `RELEASE_ENABLED`、`ENT-18` 实战演练与 pager Webhook、`ENT-19` keyless 首跑/referrers/SLSA provenance |
| `RW-36` | configcenter M4 | 规模化触发 | 当前无触发，保持按需 |
| `RW-37` | Registry / SN / CA 服务 | 首批量产设备前 | 依据上游 Registry OpenAPI 草案与本仓 [platform-api-surfaces](../design/robotgateway/platform-api-surfaces.md) 分级落地，先出 ADR |

> `ENT-25` ABAC/组织树保持"暂缓"，只有出现跨租户细粒度授权的真实需求时才立 ADR，不进入本计划。

---

## 七、工程卫生与文档

1. **计划登记**：[docs/plans/README.md](./README.md) 增加本计划与 [契约对齐规划](./robotgateway/contract-alignment-plan.md) 入口。
2. **过期文档**：归档计划中"隧道完成但未装配"的表述已过时（`cmd/robot-tunnel` 已装配），在归档文件只读前提下，由 `RW-17` 在新基线中改正，不改归档正文。
3. **固定检查**：新增/改名 workflow job 必须同 MR 在 `check-ci-parity.sh` 登记（[CI-16](../standards/ci-standards.md)）；新增文档必须过 `check-doclinks`。

---

## 八、状态跟踪

| ID | 任务 | 优先级 | 触发/依赖 | 状态 | 证据 |
|---|---|---|---|---|---|
| `RW-01` | Trivy 暖库 + CI-16 收口 | P0 | 无 | 进行中 | 待 `make check-ci-parity` 与 pipeline 首跑 |
| `RW-02` | stash / coverage / 工作区 | P0 | 无 | 待开始 | — |
| `RW-03` | v1.5.0 发布记录 | P0 | 无 | 待开始 | — |
| `RW-10` | 固件版本与契约判定 | P1 | 设备侧确认 | 已完成（裁决） | 现场固件不可核实，改服务端双版本兼容；见[对齐规划](./robotgateway/contract-alignment-plan.md) §1.3 |
| `RW-11` | hello 字段与版本台账 | P1 | `RW-10` | 已完成 | `GA-02`：`protocol/hello.go`、`app/ledger.go`，e2e 2 条 |
| `RW-12` | manifest / ack | P1 | `RW-10` | 已完成 | `GA-03`：`protocol/manifest.go`、`app/capability.go`，e2e 3 条 + 单测 11 条 |
| `RW-13` | ping / pong | P1 | `RW-10` | 已完成 | `GA-04`：e2e `TestTunnelAnswersPing`（10 周期） |
| `RW-14` | auth.keys 回执兼容 | P1 | `RW-10` | 已完成 | `GA-05`：`status` 与 `ack` 两路均激活且幂等 |
| `RW-15` | auth.revoke_keys 方向 | P1 | `RW-10` | 已完成（隧道层） | `GA-06`：平台下发 + 入站降级；HTTP 通道见 `GA-06b` |
| `RW-16` | 契约 18 条用例 | P1 | `RW-12`～`RW-15` | 部分完成（12/18） | `GA-07`：控制面 12 条全绿；13～18 归 `GA-09` |
| `RW-17` | 文档基线同步 | P1 | `RW-10` | 已完成 | `GA-08`：`docs/design/robotgateway` §6 重写，scope 17/17 对账 |
| `RW-20`～`RW-25` | 前端取证 | P1 | staging / 远端 CI | 待开始 | — |
| `RW-30`～`RW-34` | `ENT-20`～`ENT-24` | P2 | 各自触发 | 待触发 | — |
| `RW-35` | staging 挂账包 | P2 | staging 就绪 | 待触发 | — |
| `RW-36` | configcenter M4 | P2 | 规模化 | 待触发 | — |
| `RW-37` | Registry / SN / CA | P2 | 量产 | 待触发 | — |

---

## 九、风险登记与回滚

| ID | 风险 | 影响 | 处置 / 回滚 |
|---|---|---|---|
| R1 | 暖库缓存 key 与 trivy-action 内置 key 不一致 | 限流问题未真正解决 | 首跑观察 DB 下载次数；必要时改为在 matrix job 内复用 `actions/cache` 显式路径 |
| R2 | 契约无版本字段，双版本设备并存 | 新旧固件行为不同，难以灰度 | 以 `firmware_version` + `ros_profile` + `ros_distro` 建灰度矩阵；服务器端同时兼容两种回执 |
| R3 | `capability_ack` 静默，ack 失败只能靠业务帧报错发现 | 排障成本高 | 平台侧对"已登录但持续 `deny_scope`"打告警；落库 revision |
| R4 | `auth.revoke_keys` 为全局吊销 | 误用会导致所有设备失联 | 仅紧急场景使用；日常撤销走 `POST /api/v1/tokens/{jti}/revoke`（`RW-37`） |
| R5 | staging 长期不可用 | P1 前端取证与 `ENT-07/17/18/19` 全部挂起 | 明确 staging 责任人与时间点；不可用期间只做本地可验证项 |
| R6 | Registry/SN/CA 范围蔓延 | 过度设计拖慢量产 | 先出 ADR 分级：发号/签证/吊销/激活/token/JWKS 为一期，其余延后 |
| R7 | 文档双份基线（`docs/design` 与 `docs/plans/ros-gateway`） | 下一位实现者按旧示例编码 | `RW-17` 单向收口到 `docs/design`，`docs/plans/ros-gateway` 定位为上游只读快照 |

回滚原则：`RW-01` 回滚为单源 `public.ecr.aws`；`RW-11`～`RW-15` 以配置开关控制新协议分支，默认走旧路径，灰度验证后切换；`RW-12` 的授权裁剪结果可整体清空（等价吊销），不涉及数据迁移。

---

## 十、门禁与验收命令

| 场景 | 命令 | 说明 |
|---|---|---|
| 全量本地门禁 | `make ci` | `CI_STRICT=1 bash scripts/ci/ci-run.sh ci-gates`，需 Linux/WSL 与 Docker |
| job 一致性 | `make check-ci-parity` | `RW-01` 必过；新增 job 必须登记 |
| 前端门禁 | `make frontend-check` | 14 步；`RW-20`～`RW-23` 的证据来源 |
| 文档链接 | `bash scripts/ci/check-doclinks.sh docs` | 新增/修改文档必过（DOC-01） |
| 单包测试 | `go test ./internal/robotgateway/... ./cmd/internal/robotgatewayruntime/...` | 隧道改动的最小回归 |
| 契约 e2e | `go test ./internal/robotgateway/transport/tunnel/ -run Tunnel` | `RW-16` 用例 |
| Gitee 对齐 | `make gitee-job JOB=arch` | 与 Gitee `arch` step 同入口 |

> Windows 开发机若 `bash`/Docker 不可用，以 WSL 或 CI 结果为准；不得以"本机跑不了"作为关闭依据。

---

## 十一、变更记录

| 日期 | 版本 | 变更 | 依据 |
|---|---|---|---|
| 2026-12-01 | v1.0 | 新建；承接 v1.5.0 后的 CI 收口、网关契约对齐、前端取证与触发式 P2 | 进度扫描、Trivy 暖库工作区改动、上游 `ros-gateway` 0.1.0 契约对齐 |
