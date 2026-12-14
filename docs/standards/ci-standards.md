# 工程化 CI 流水线规范（硬约束）

> **状态**：生效中（Normative）
> **效力**：与 `docs/architecture/overview.md` 同等；违反则 MR **不得合并**
> **适用范围**：本仓库全部合入路径（PR → `main` / 默认保护分支）
> **执行方式**：见下文「多平台」；本地统一 `make ci`
> **最后更新**：2026-11-30（§3.4.3 补漏洞库出口：`govulncheck` 拉 `vuln.go.dev` 与 `GOPROXY` 无关，2026-11-30 本地 `make ci-full` 实测 `unexpected EOF`，同刻 `curl` 连续 `200` 但耗时 5.2～8.7s，判为传输抖动；`check-vuln.sh` 增加仅针对传输错误的指数退避重试（`VULN_FETCH_RETRIES` / `VULN_FETCH_DELAY`）并支持 `GOVULNDB`，判定口径与白名单不变。§5.1 补 `ci-full` 必须注入 `MIGRATE_DSN` 才能让 MG-07 真正执行，以及 `$(go env GOPATH)/bin` 未在 PATH 时 `golangci-lint` 报 `No such file or directory` 的环境坑。CI-24：新增 `scripts/ci/check-runner-proxy.sh` —— `github.com` 不可达时 runner 会在 `Prepare all required actions` 阶段成片 TLS 超时，该失败发生在业务代码执行前，极易被误判成「本次改动弄坏了 CI」；脚本对每个 action 验 `info/refs` 与 `archive` 双路径 + gzip magic，并补 §3.4.2.1 的判定表与排查顺序，记下 `ghproxy.net` 从 000 变为 200 的漂移与 PowerShell `$env:` 不传 bash 的坑）
> **变更方式**：修改本规范须同步更新各平台流水线文件与 `ARCHITECTURE.md` §18.3，经架构 Owner Review

---

## 1. 目标

1. **可强制**：格式、静态分析、测试、漏洞扫描在合并前自动阻断。
2. **可复现**：本地 `make` 目标与 CI 步骤一一对应，避免「只在我机器过」。
3. **平台无关门禁**：GitHub / Gitee 语法不同，但 **CI-03～CI-09 检查项必须一致**。
4. **最小权限**：流水线默认只读仓库；不写 secrets 到日志。

---

## 2. 硬约束一览（MUST）

| ID | 约束 | 门禁 |
|----|------|------|
| CI-01 | 默认保护分支的 PR **必须**通过本仓库 CI（全部必跑 job/步骤）方可合并 | 分支保护 + 平台流水线 |
| CI-02 | 每次 PR 与 push 到 `main`/`master` **必须**触发 CI；禁止跳过必跑项（见例外） | 触发器配置 |
| CI-03 | 必跑：格式检查（`gofmt`/`goimports` 无 diff） | job `fmt` |
| CI-04 | 必跑：`golangci-lint`（与本地 `.golangci.yml` 一致） | job `lint` |
| CI-05 | 必跑：单元测试（含 `-race`）且失败即失败 | job `test` |
| CI-06 | 必跑：`govulncheck ./...`；已知高危未缓解则阻断 | job `vuln` |
| CI-07 | 必跑：`go mod tidy` 后 `go.mod`/`go.sum` 无未提交 diff | job `mod` |
| CI-08 | 必跑：全量 `go build` 所有 `cmd/*` | job `build` |
| CI-09 | 必跑：禁止跨端 transport 互引（admin/biz/c） | job `arch` |
| CI-10 | 凭证与权限最小化；写权限按需显式授予；禁向日志打印 token | 流水线审查 |
| CI-11 | 同一 PR 的新推送应取消或取代进行中的旧构建（平台支持时必须开启） | concurrency / 等价配置 |
| CI-12 | 禁止在 CI 中使用生产密钥 / 生产数据源；测试仅用 fixture 或 ephemeral | Review + 本规范 |
| CI-13 | 工具与镜像版本**钉扎**；禁止无说明的浮动 `latest` | 流水线 YAML |
| CI-14 | Job/阶段必须有超时或平台默认超时；禁止无限跑 | 流水线配置 |
| CI-15 | 门禁脚本自身引用的仓库内路径必须存在；文件迁移/重命名须同步 `scripts/ci/*.sh`（路径失效会让断言直接报错或以「grep 无匹配」静默放行） | `make check-ci-paths` |
| CI-16 | 每个 workflow job 必须有本地可执行入口；新增/改名 job 须同 MR 在 `check-ci-parity.sh` 登记，指向的 make 目标必须存在（防「本地没有这个 job 的入口」导致长期绿红不一） | `make check-ci-parity` |
| CI-17 | 本地对齐必须与远端判定等价：门禁因缺依赖而跳过即失败；禁止维护「允许跳过」白名单；`make ci` 默认严格，`make ci-full` 负责补齐 MySQL 等依赖 | `make ci` / `make ci-full` |
| CI-18 | 前端（`frontend/`）改动**必须**通过前端必跑门禁：`pnpm audit --prod --audit-level=high`（npmjs registry）、`pnpm lint`、`check-frontend-security.sh`（XSS 出口）、`check-frontend-headers.sh`（安全响应头 + CSP Report-Only）、`check:cspell`、`check:dep`、`check:circular`、`check:type`、`test:unit`（根 + web-admin + web-biz + web-config，apps 覆盖率阈值 30%）、`check-frontend-gates.sh`、`check-frontend-dockerfile.sh`（镜像三 target 与 build arg 白名单，FE-B-02）、`build:admin`、`build:biz`、`build:config`、`check-frontend-build-meta.sh`（SHA/版本/构建时间 meta，FE-B-01），任一步非 0 即阻断；job 不设 paths 过滤（required check 被 skip 等于门禁失效） | job `frontend` / Gitee step `frontend` / GitLab job `frontend` / `make frontend-check` |
| CI-19 | 非 GitHub 平台上**禁止**让 `setup-go` 在自建 runner 上尝试下载：两个平台必须用 `if` 二选一（GitHub 走 `setup-go`，自建 runner 走 `scripts/ci/install-go-toolchain.sh`），随后统一用 `Verify Go toolchain` 断言。**不得**用 `continue-on-error` + 失败后兜底：`setup-go` 内部对 `aborted` 自带重试，实测单这一步耗 9~10 分钟，会把 `timeout-minutes: 10` 的 job 整体拖超时（2026-11-28 run #29 的 fmt/mod 即如此，兜底步骤没机会执行） | `scripts/ci/install-go-toolchain.sh`；门禁为各 job 的 `Verify Go toolchain` |
| CI-20 | 非 GitHub 平台上 `setup-node` 同样必须 `if` 二选一，**禁止给 `setup-node` 传 `mirror`**（该 action 无此输入，会被原样回显且不求值，下载仍走 github.com）。自建 runner 分支执行 `scripts/ci/install-node-toolchain.sh`，脚本支持主版本号（如 `20`）并先用 `index.json` 解析为完整版本；安装到独立目录而非 `/usr/local`（act runner 用 PATH 里的 node 执行 action，覆盖会伤及 harness） | `scripts/ci/install-node-toolchain.sh`；门禁为各 job 的 `Verify Node toolchain` |
| CI-21 | **禁止让 `trivy-action` 自带安装 trivy**：其 `Install Trivy` 步骤在二进制缓存未命中时会 clone `github.com/aquasecurity/trivy` 源码，而 Gitea 的 `GITHUB_TOKEN` 对 github.com 无权限，必然 `could not read Username` → exit 128。必须先用 `scripts/ci/install-trivy.sh` 装好二进制，再对 `trivy-action` 传 `skip-setup-trivy: "true"`；版本由 workflow 级 `TRIVY_VERSION` 单点定义并三处对账（env / action `version` 输入 / 脚本 `DEFAULT_VERSION`）。二进制安装必须先验官方 `checksums.txt` 的 sha256，取不到即失败——扫描器二进制不得靠体量判断完整性 | `scripts/ci/install-trivy.sh`；门禁为 `Verify Trivy`（PATH + 版本对账） |
| CI-22 | 多架构构建中，**产物与目标架构无关的编译/打包阶段必须固定 `FROM --platform=$BUILDPLATFORM`**，否则 buildx 会用 QEMU 模拟目标架构把整个构建再跑一遍（前端 vite 构建因此在 45 分钟 job 预算内跑不完）。运行阶段不指定平台，由 buildx 按 `TARGETARCH` 解析。`$BUILDPLATFORM` 是 Dockerfile 内置自动 ARG，**不得**再写 `ARG BUILDPLATFORM`。判据：`--progress plain` 日志里 `[linux/arm64 build N/M]` 必须一条都没有 | `scripts/ci/check-frontend-dockerfile.sh`（ARG 白名单）+ 构建日志审查 |
| CI-23 | 以 alpine 为基础的**运行镜像必须 `apk upgrade --no-cache`**：基础镜像 tag 的重发布节奏落后于 alpine 仓库的补丁节奏，不升级就会带着已知高危进生产（run #39 实测 `nginx:stable-alpine` 内 `libxml2-2.13.9-r3` 命中 5 个 HIGH，而仓库已有 `-r5`）。多 target 共用基座时抽出中间阶段承载升级。**禁止**用 `apk add pkg=<精确版本>` 钉补丁号 | `image` job 的 Trivy 扫描（CRITICAL,HIGH + ignore-unfixed + exit 1）；本地复核 `docker run --rm <image> apk version -l '<'` |
| CI-24 | 自建 runner 必须配 `github_mirror`，且**改前先用脚本实测**：`github.com` 在国内环境常常完全不可达，runner 会在 `Prepare all required actions` 阶段成片 TLS 超时——该失败发生在任何业务代码执行之前，日志里看不到构建步骤，极易被误判成「本次改动弄坏了 CI」。镜像地址写在 `deploy/ci/gitea-runner.config.sample.yaml`，判据是对 workflow 里每个 action 的 `info/refs` **与** `archive/*.tar.gz` 双路径都通且内容为 gzip，不能只看状态码。镜像可用性会漂移，**禁止照抄历史结论** | `scripts/ci/check-runner-proxy.sh`（CI-24） |

**安全门禁（SECURITY_STANDARDS，与上表一并必跑）：** job/step `secrets`（gitleaks + 调试端点，SEC-01/SEC-08）；`lint` 内启用 gosec（SEC-09）。

**API 门禁（API_STANDARDS，与上表一并必跑）：** job/step `openapi`（oasdiff validate + 分端 breaking，API-01/07/08）。

**测试门禁（TESTING_STANDARDS，并入 job `test`）：** `-race` + `coverage.out` + `scripts/ci/check-test-gates.sh`（domain 覆盖率 ≥70%、B/C 必测、禁 test 步注入 secrets）。

**依赖门禁（DEPENDENCY_STANDARDS，并入 job `vuln`）：** `govulncheck` + `scripts/ci/check-deps.sh`（go.sum、replace、许可证）。

**配置门禁（CONFIG_STANDARDS，并入 job `secrets`）：** `scripts/ci/check-no-static-config.sh`（禁止跟踪运行时静态配置、样例只减不增、DSN 占位符策略）+ gitleaks。

**数据 / 可靠性 / 可观测门禁（DATA / REL / OBS，并入 job `arch`）：** `check-migrations.sh` + `check-reliability.sh` + `check-observability.sh`。

**Git / 发布 / Runbook / 审计门禁（GIT / RELS / RB / AUD，并入 job `arch`）：** `check-git.sh` + `check-release.sh` + `check-runbooks.sh` + `check-oncall.sh`（ENT-18：分级矩阵 / P1 路由 / 复盘模板 / 行动项 / 演练 / 交接）+ `check-audit.sh`。

**许可证 / 代码生成 / 性能门禁（LIC / GEN / PERF，并入 job `arch`）：** `check-license.sh` + `check-codegen.sh` + `check-perf.sh`（微基准抽检）+ `check-load-baseline.sh`（ENT-16：压测登记表 ↔ 执行器 ↔ 产物对账，**不重跑压测**；全链路压测本身按 PERF-06 仍为手动 / nightly）。

**发布流水线（ENT-17，`.github/workflows/release.yml`，GitLab 见 `.gitlab/ci/release.yml`）**：tag `v*` 或手动触发；`preflight` 先跑迁移门禁（`check-migration-gate.sh` 的 expand-only / append-only / dirty 检查），`staging` 与 `production` 均为环境保护（GitHub Environment / GitLab Environment），金丝雀阶段由 `release-canary-gate.sh` 校验流量下限与 5xx/p95，失败由 `rollback` job 自动卸载金丝雀并 `helm rollback`。缺凭据时显式失败，`RELEASE_ENABLED` 未开启时由 `notice` job 写明未部署原因。

**发版镜像（不在 PR 必跑，见 §3.5）**：`image` job 在 push `main`/`master` 与 `v*` tag 时构建多架构镜像、推送并用 Trivy 扫描；命中 `CRITICAL/HIGH` 即失败，该 digest 不得上生产。

**部署制品门禁（ENT-05/ENT-06）**：job `deploy` 安装 Helm + promtool，执行 `check-deploy.sh`（`helm lint`、三套 values `helm template`、明文密钥与 digest 断言）与 `check-alerts.sh`（告警目录 ↔ 规则 ↔ runbook ↔ 看板一致性）。

**尚未纳入必跑、但已规划**：集成测试容器常态化。启用后须更新本表与各平台流水线。

---

## 3. 多平台（GitHub / Gitee / GitLab）

> **重要**：各平台只识别自己的流水线文件，彼此**不会**互相执行。多份 YAML 并存时，**CI-03～CI-09 / CI-18 检查项必须一致**。

| 平台 | 配置位置 | 引擎 | 命令入口 |
|------|----------|------|----------|
| **GitHub** | [`.github/workflows/ci.yml`](../../.github/workflows/ci.yml) | GitHub Actions | 各 job 内联 / Action |
| **Gitee** | [`.workflow/`](../../.workflow/)（`PRPipeline.yml` / `MasterPipeline.yml` / `BranchPipeline.yml`） | Gitee Go | [`scripts/ci/gitee-job.sh`](../../scripts/ci/gitee-job.sh) |
| **GitLab** | [`.gitlab-ci.yml`](../../.gitlab-ci.yml) 与 [`.gitlab/ci/`](../../.gitlab/ci/) | GitLab CI/CD | [`scripts/ci/gitee-job.sh`](../../scripts/ci/gitee-job.sh)；镜像/发布见 `gitlab-image.sh` / `gitlab-release.sh` |
| **本地** | `Makefile` | 开发者机器 | `make ci` |

### 3.1 检查项映射（必须保持同步）

| 检查 | GitHub job | Gitee step | GitLab job | 本地目标 |
|------|------------|------------|------------|----------|
| CI-03 | `fmt` | `fmt` | `fmt` | `make fmt-check` |
| CI-07 | `mod` | `mod` | `mod` | `make tidy-check` |
| CI-04 | `lint` | `lint` | `lint` | `make lint` |
| CI-05 + TEST-01～05 | `test` | `test` | `test` | `make test-ci` |
| ENT-16 集成切片 | `integration` | — | `integration` | `make test-integration` |
| CI-06 + DEP-01/03～05 | `vuln` | `vuln` | `vuln` | `make vuln` + `make check-deps` |
| CI-09 + DATA…AUD + LIC/GEN/PERF | `arch` | `arch` | `arch` | `make check-transport` + 各 standards 检查脚本（见 gitee-job arch） |
| SEC-01/08 + CFG-01/02/06 | `secrets` | `secrets` | `secrets` | `make secrets` + `make check-debug` + `make check-no-static-config` |
| API-01/07/08 | `openapi` | `openapi` | `openapi` | `make openapi` |
| API 契约产物（§3.2，非合并门禁） | `openapi-docs` | —（Gitee 待接入） | `openapi-docs`（`allow_failure`） | `make openapi-artifacts` |
| CI-08 | `build` | `build` | `build` | `make build` |
| ENT-05/06 部署门禁 | `deploy` | — | `deploy` | `make check-deploy` + alerts/release |
| CI-18 + FE-25～28 | `frontend` | `frontend` | `frontend` | `make frontend-check` |
| CI-15 / CI-16 | 并入 `arch` | `arch` | `arch` | `make check-ci-paths` + `make check-ci-parity` |
| RELS-01/03/06 + 镜像产物 | `image`（非合并门禁，见 §3.5） | —（Gitee 待接入） | `trivy-db` + `image-build` + `release-assets`（见 §3.5，非合并门禁） | `make image-scan`（构建 + Trivy）+ `make docker-push` + `make check-release` |
| CI-17（本地判定等价） | —（本地专用） | — | — | `make ci` / `make ci-full` |

变更任一平台的检查命令时，**必须同 MR** 更新：其余平台 YAML、`gitee-job.sh`（若改逻辑）、`Makefile`（若改本地），并更新本表。

**服务依赖（CI-05 补充）**：`tests/integration/iam` 与 IAM 总覆盖率门禁需要 MySQL 8.0。GitHub Actions 与 GitLab CI 的 `test` job 均声明 `services.mysql`（`mysql:8.0`）并注入 `IAM_TEST_MYSQL_DSN` / `TENANT_TEST_MYSQL_DSN`（GitLab 经 `scripts/ci/test-mysql-env.sh`，主机名为 service alias `mysql`）；Gitee/Gitea 无等价 service 声明，**必须**在控制台配置同名环境变量，未配置时 `gitee-job.sh test` 直接失败（CI-17，禁止静默跳过）。本地用 `make ci-full` 拉起 compose，或自行 export DSN。详见 `docs/design/iam/rbac-iam.md` §13.6。

**并发约束（CI-05 补充）**：注入 DSN 后 `go test ./...` 会并行执行多个集成包，而每个包启动时都会 `reset` 清表，**并行必然互踩**（表被清空、固定 bootstrap 账号争抢唯一键），失败与被测代码无关。`scripts/ci/run-tests.sh` 因此固定 `-p 1` 串行执行包，与 `run-integration-tests.sh` 的既有约定一致；新增集成包沿用同一前提，不得依赖「runner 核数少所以不撞」。

**工具依赖（CI-05 补充）**：`check-oncall.sh` 的 OC-03 通过 `scripts/ops/paging_probe.py` 解析 Alertmanager 路由，该脚本依赖 PyYAML。版本钉在 `scripts/ci/requirements.txt`（`pyyaml==6.0.3`），各平台的 `arch` job 在运行门禁前执行 `make ci-deps` 安装。`ci-deps.sh` 优先用已有解释器，其次 `uv venv`，否则创建仓库内 `.venv`（避免污染受 PEP 668 管理的系统 Python；仅当无法创建 venv 时才回退 `--break-system-packages`，供一次性 runner 使用）；`check-oncall.sh` 会优先使用 `.venv` 解释器，并在缺少 PyYAML 时直接提示修复命令，不再以笼统的汇总结论失败。**禁止**在 workflow 里直接 `pip install`：Debian 12 / Ubuntu 24.04 会把系统 Python 标记为 externally-managed，裸 pip 必然被拒（2026-11-26 Gitea `arch` job 实测）。

### 3.2 GitHub Actions

- 触发：`push` / `pull_request` → `main`、`master`
- 并行 job + `concurrency` 取消旧 run
- `permissions: contents: read`
- Go 版本：`actions/setup-go` 读取 `go.mod`
- `arch` job 通过 `make ci-deps` 安装 `pyyaml==6.0.3`（优先仓库内 `.venv`），供 `check-oncall.sh`（OC-03）的 `paging_probe.py` 解析 Alertmanager 路由；不得用裸 `pip install`（PEP 668）
- `openapi-docs` job（非合并门禁）：Node 20 + `actions/setup-go`（`make openapi-artifacts` 需要 Go）+ `make openapi-artifacts` 产出文档 / TS 类型 / changelog，并上传 `openapi-artifacts`；契约门禁仍由 `openapi` job 负责
- `frontend` job（CI-18 / FE-CI-01）：`pnpm/action-setup@v4` 读取 `frontend/package.json` 的 `packageManager`，`setup-node@v4` 用 `frontend/.node-version`（24.16.0）与 pnpm cache（键 `frontend/pnpm-lock.yaml`），执行 `bash scripts/ci/frontend-check.sh`（14 步，第 2 步为 `pnpm audit`、第 4 步为 XSS 出口巡检、第 5 步为安全响应头；脚本在 build 前把 `git rev-parse HEAD` 导出为 `VITE_APP_GIT_SHA`，该变量已纳入 turbo `globalEnv` 缓存键，避免缓存产物 SHA 过期）；与 `make frontend-check`、Gitee step 同源，禁止三处各写一套命令

### 3.3 Gitee Go

- 目录约定：仓库根目录 `.workflow/`（开通 Gitee Go 后由平台识别）
- 触发：
  - `PRPipeline.yml`：PR 目标为 `main`/`master`
  - `MasterPipeline.yml`：push 到 `main`/`master`
  - `BranchPipeline.yml`：其它分支 push（排除主干，避免重复）
- 插件：`build@golang`（后端 job）+ `build@nodejs`（`frontend` step，`nodeVersion` 以控制台可用列表为准，pnpm 由 corepack 按 `packageManager` 固定为 11.16.0）；阶段 `strategy: fast`（一失败则快速失败）
- 代理：默认 `GOPROXY=https://goproxy.cn,direct`
- **Go 版本**：YAML 中 `GO_VERSION` / `golangVersion` 须改为控制台**当前可用最高版本**，且须满足 `go.mod`。若云端插件版本低于 `go.mod`：
  1. 优先使用企业自建构建环境 / Agent，安装匹配 Go 后执行 `make ci`；或
  2. 升级组织提供的 Golang 构建镜像；
  **禁止**为迁就过旧插件而擅自降低 `go.mod` 语言版本（除非 ADR 批准）。

开通清单：

1. 仓库启用 Gitee Go
2. 确认 `.workflow` 三个文件生效（或控制台从代码库导入）
3. 调整 `golangVersion`
4. 确认 Node 构建插件可用，并把 `frontend` step 的 `nodeVersion` 调成控制台实际提供的版本（目标 24.x）
5. 开启「合并前流水线通过」类保护（名称以 Gitee 控制台为准）

详见 [`.workflow/README.md`](../../.workflow/README.md)。

### 3.3.1 GitLab CI/CD

- 配置：仓库根目录 [`.gitlab-ci.yml`](../../.gitlab-ci.yml)，镜像/发布/E2E 在 [`.gitlab/ci/`](../../.gitlab/ci/)
- 触发：MR 事件、任意分支 push、Web 或 API 手动跑、以及 schedule（只跑 `frontend-e2e`）
- 手动变量：`PIPELINE=image` 只跑镜像，`PIPELINE=release` 只跑发布，`PIPELINE=e2e` 只跑前端 E2E；功能分支普通 push 仍只跑合并门禁
- 取消旧流水线：`workflow.auto_cancel.on_new_commit: interruptible`（CI-11）。镜像与发布 job 设 `interruptible: false`
- 命令入口：合并门禁统一 `bash scripts/ci/gitee-job.sh <job>`；镜像 `gitlab-image.sh`；发布 `gitlab-release.sh`
- `test`：`services.mysql` + `TEST_MYSQL_HOST=mysql` + `MYSQL_REQUIRED=1`
- `integration` / `image`：要求 Runner 挂载宿主 `docker.sock`（推荐；不要为 image job 再加 `docker:dind`）
- `image-build`：使用 `docker:27-cli`（模板 `.docker_sock_cli`），**不要**改合并门禁里的 `build` job
- `openapi-docs`：非合并门禁，`allow_failure: true`
- 镜像与发布已接入，规则见 §3.5。GitHub 的 `.github/workflows/image.yml` 与 `release.yml` 仍保留，静态检查会解析它们
- `frontend-e2e`：对标 `.github/workflows/frontend-e2e.yml`，不进合并门禁。在 CI/CD → Schedules 建每天 03:17 UTC（`17 3 * * *`）的计划任务；手动跑时设 `PIPELINE=e2e`

开通清单：

1. 项目启用 CI/CD，注册可跑 `ubuntu` 镜像的 Runner；`image-build` / `integration` 所用 Runner 须挂载 `/var/run/docker.sock`
2. 确认 `.gitlab-ci.yml` 被识别；功能分支 push 只跑合并门禁
3. 在 Settings → Merge requests 开启「Pipelines must succeed」类保护
4. 镜像推送需要 CI 变量 `IMAGE_REGISTRY`、`IMAGE_REGISTRY_USERNAME`、`IMAGE_REGISTRY_PASSWORD`（密码 Masked）。不要用 GHCR 默认令牌
5. **同机 Runner 与 Harbor**：禁止 CI 推 `https://harbor.xiaosu.org.cn`（会绕公网 OpenResty→FRP 回环，大层易 502）。应设内网直推，例如 `IMAGE_REGISTRY=172.16.120.97:18081` 与 `IMAGE_REGISTRY_INSECURE=true`；宿主 `dockerd` 的 `insecure-registries` 须包含该地址。公网域名只给外网客户端；公网入口另补大超时并加固 FRP
6. 正式发布另需 `RELEASE_ENABLED=true`，以及 `KUBE_CONFIG_STAGING` / `KUBE_CONFIG_PRODUCTION`（base64）、`STAGING_BASE_URL`、`CANARY_BASE_URL`、`PROD_BASE_URL`、`PROM_URL`、`PROM_TOKEN`。签名用 `COSIGN_KEY_SIGNING=true` 与 `COSIGN_PRIVATE_KEY`（无 OIDC，`--tlog-upload=false`）
7. 将 `staging`、`production` 环境设为受保护，需要人工批准后再部署。手动发布：Web 流水线变量 `PIPELINE=release`，默认 `DRY_RUN=true`；真正部署再加 `DRY_RUN=false` 与 `RELEASE_VERSION`

### 3.4 双托管 / 仅单边

| 场景 | 要求 |
|------|------|
| 仅 GitHub | 维护 `.github/workflows`；`.workflow` / `.gitlab-ci.yml` 可保留作模板，但须在 README 标明未启用 |
| 仅 Gitee | 维护 `.workflow`；分支保护走 Gitee；`.github` 可保留供镜像仓使用 |
| 仅 GitLab | 维护 `.gitlab-ci.yml`；分支保护走 GitLab；其它平台文件可保留作模板 |
| 多远端 | 启用中的每一边流水线均须绿；禁止「只过一边就合入」 |

### 3.4.1 Gitea Actions（`.github/workflows` 复用）

Gitea（≥1.19）的 Actions 引擎（act）**直接读取 `.github/workflows/`**，与 GitHub 共用同一份 YAML。
但 act 不是 GitHub hosted runner，以下差异会让「GitHub 上全绿」的 job 在 Gitea 上成片失败。
2026-11-26 首次在 Gitea 1.27.3 跑全量 CI，13 个 job 中 5 个失败，全部源于下表：

| 差异 | GitHub | Gitea Act Runner | 本项目对策 |
|------|--------|------------------|-----------|
| `services:`（sidecar 容器） | 支持 | **不支持**，容器不会被拉起 | DSN 由 `scripts/ci/test-mysql-env.sh` 探测端口后再注入，不可连则不注入，用例按既有约定 `t.Skip` |
| 系统 Python | Ubuntu 24.04，PEP 668 | Debian 12，PEP 668 | `arch` 走 `make ci-deps`（建仓库内 `.venv`），禁止裸 `pip install` |
| 预装工具链 | 自带 Go / Python / Node | 仅 Node 等少数，**无 Go** | 任何用到 Go 的 job 必须显式 `actions/setup-go`（含 `openapi-docs`） |
| **job 执行位置** | 独立 VM，`127.0.0.1` 即宿主 | **job 本身跑在容器里**（`runner-images:ubuntu-latest`），`127.0.0.1` 是 job 容器自身 | `run-integration-tests.sh` 检测到容器内（`/.dockerenv` 或 PID 1 cgroup）时，把 compose 网络接到 job 容器，改用服务名（`mysql:3306`）寻址；宿主模式仍走 `127.0.0.1` |
| Docker 宿主 | 每 job 独立 | **多 job 共用宿主 docker** | `run-integration-tests.sh` 在 `CI` 下用唯一 project name（`-p`）+ 随机空闲端口（探测去重，不钉死固定值） |
| `secrets.GITHUB_TOKEN` | GitHub 签发，可推 GHCR | **Gitea 自己签发，对 ghcr.io 无权限** | `image.yml` 按 `env.REGISTRY` 分流凭据；非 ghcr.io 必须配 `IMAGE_REGISTRY_USERNAME` / `IMAGE_REGISTRY_PASSWORD` |
| OIDC / cosign keyless | 有 Fulcio | 无 | GitHub 走 keyless；其它平台用 `COSIGN_KEY_SIGNING=true` + Secret `COSIGN_PRIVATE_KEY`（RELS-18） |
| `gh release` | 支持 | 无 | `image.yml` 的 `release` job 加同款 `if` 跳过 |
| 外网出口 | Azure 机房，`github.com` / `docker.io` 均通畅 | **四个面都可能断**：action 从 `github.com` 拉、镜像从 `docker.io` 拉、工具链与 module 从 `go.dev` / `nodejs.org` / `proxy.golang.org` 拉、**action 内部还会再 clone 第三方仓库或拉 release 资产**（Trivy / cosign 这类工具型 action） | action 侧在 **runner** 配 `github_mirror`（见 §3.4.2）；镜像侧默认 `docker.1ms.run`（`DOCKERHUB_MIRROR` 可覆盖，设 `-` 强制直连）；module 侧用 workflow 级 `GOPROXY`（见 §3.4.3）；工具型 action 一律 `skip-*-setup` + 本地脚本装（见 §3.4.6） |

> 「job 跑在容器里」这一条最容易被误判：compose 显示 `Healthy`、端口也映射成功，
> 但 job 容器内连 `127.0.0.1:<映射端口>` 必然 `connection refused`。症状与「服务没起来」
> 完全一样，却与端口冲突无关——排查时先确认 `[ -f /.dockerenv ]`，再怀疑端口。

**判定用表达式**：`github.server_url == 'https://github.com'` 是区分平台的唯一可靠条件（`github.actor`、`GITHUB_TOKEN` 语义在两边不同）。

### 3.4.2 action 拉取：只能配 runner 的 `github_mirror`

Gitea 1.27.3 的 `[actions] DEFAULT_ACTIONS_URL` **只接受 `github` 和 `self` 两个值**，
填任意 `https://…` 会被 `loadActionsFrom` 静默回退成 `github` 并只打一行 error 日志
（源码：`modules/setting/actions.go`，`defaultActionsURL.URL()` 的 `default` 分支返回 `https://github.com`）。
所以「改 Gitea 服务端一行配置做反代」**不成立**，这也是 2026-11-27 之前的错误建议。

官方为此提供的是 **runner 侧** `github_mirror`（`gitea-runner` v3.5.0 支持）：

```yaml
# config.yaml（runner 配置文件，不是 Gitea 的 app.ini）
runner:
  github_mirror: https://ghfast.top/https://github.com
```

语义：当 `DEFAULT_ACTIONS_URL=github`（默认值）且 `github_mirror` 非空时，
runner 把 `uses: actions/checkout@v4` 解析出的 `https://github.com` 前缀替换为镜像地址。
**不用建任何组织、不用改 workflow、不影响 GitHub 上的运行**，改完重启 runner 生效。
可复制的完整样例见 `deploy/ci/gitea-runner.config.sample.yaml`。

**实测依据（2026-11-27，本机到 ghfast.top）**：

| 项 | 结果 |
|---|---|
| 15 个 action 的 `info/refs`（git 协议） | 15/15 `200` |
| 15 个 action 的 `archive/refs/heads/main.tar.gz`（runner 实际下载路径，校验 gzip magic） | 15/15 `200` + 有效 gzip |
| `git ls-remote --tags` 解析 `v4` → SHA | 与直连 github.com 一致（`11d5960a…`） |
| `checkout` archive 字节数（反代 vs 直连） | 均为 `424587`，完全一致（原样透传） |
| 连续 3 次探测稳定性 | 3/3 `200`，1.3s～1.7s |

> 备选镜像地址（2026-11-27 实测同样 15/15 通过）：`https://gh-proxy.com/…`、`https://gitclone.com/github.com`。
> **镜像可用性会漂移，必须当场实测，不要照抄结论**：`https://ghproxy.net/…` 在 2026-11-27 返回 `000`（完全不通），
> 但 2026-11-29 复测已能返回 `200` —— 既不能因为「以前不通」永久排除，也不能因为「现在通」就跳过自检。
> 每次改 `github_mirror` 前先跑 `bash scripts/ci/check-runner-proxy.sh`（CI-24），它会对 workflow 里
> 实际用到的每个 action 验证 `info/refs` 与 `archive` 两条路径，并按 420s 预算中止，避免探测本身拖死。
> 另一类坑：镜像可能对 `info/refs` 返回 200、对 `archive` 返回 404，或返回 200 但内容是 HTML 错误页 ——
> 脚本会校验 gzip magic（`1f 8b`），不只看状态码。
> `gitea.com` 缺 `aquasecurity/trivy-action`、`sigstore/cosign-installer`、`azure/setup-helm`，覆盖不全。

> **「慢」与「不通」必须分开判断**：反代带宽实测只有 80~500 KB/s，16 个 action 的全量 tarball 合计约 25MB，
> 早期版本全量下载导致探测本身跑了 441s、超预算后被误报成失败。现在 `archive` 只用 `Range: bytes=0-511`
> 取文件头验 gzip magic（耗时 441s → 114s）。预算耗尽时输出 `INCONCLUSIVE` 且 **exit 0**，
> 因为它意味着「没测完」而不是「不可用」——runner 实际拉取没有这种时限，慢是可接受的。
> 只有探不通（`refs`/`archive` 非 200、或 200 但非 gzip）才 exit 1。要完整结论就调大
> `PROXY_CHECK_BUDGET_SECONDS` 重跑。

**为什么不推荐 `DEFAULT_ACTIONS_URL = self`**：它要求把每个 action 镜像到本实例，
且 owner 必须逐字匹配（`docker/setup-buildx-action` 需要一个叫 `docker` 的组织）。
本项目 15 个 action 分属 7 个 owner，实测当前 `abyss` 账号无建组织权限（`403 not allowed to create org`），
所以该方案在权限到位前不可用。权限具备后可作为长期方案，届时把 `github_mirror` 清空、`DEFAULT_ACTIONS_URL` 改 `self` 即可。

**风险提示**：公共反代能看到全部 action 拉取流量，且其故障会直接导致 CI 全停。
生产环境长期应收敛为内网自建镜像（`DEFAULT_ACTIONS_URL=self` + 7 个组织）。

#### 3.4.2.1 如何判定「失败是出网造成的，不是我改坏的」

这个误判成本很高：出网故障会让**所有 job 全红**，看起来「你这次改动把 CI 搞崩了」，
于是回头改代码、回滚提交，白折腾。

判据是**失败发生在哪个阶段**，而不是看谁负责的模块：

| 特征 | 出网故障 | 代码/配置缺陷 |
|---|---|---|
| 失败位置 | `Prepare all required actions`（job 容器刚起、还没执行任何 `run`） | 具体步骤内部，能看到该步骤自己的输出 |
| 错误文案 | `Get "https://github.com/<owner>/<repo>/info/refs?...": net/http: TLS handshake timeout`，且**成片出现**（十几个 action 一起） | 单点报错，文案指向具体命令/断言 |
| 是否执行到你的改动 | **没有**。日志里搜不到你新增的步骤名 | 能搜到 |
| 影响面 | 矩阵里**所有** job 同时失败，包括你没碰过的 | 通常只影响相关 job |

2026-11-29 实测（run #41/#42/#43，改动仅涉及 `image.yml` 构建步骤）：

```text
Prepare all required actions
##[error]Get "https://github.com/actions/checkout/info/refs?service=git-upload-pack": TLS handshake timeout
##[error]Get "https://github.com/docker/setup-buildx-action/info/refs?...": TLS handshake timeout
  ... 共 12 个 action
```

对照 run #40（同一 enable 流程、改动前的 commit）：无 TLS 超时、`Prepare` 成功、
日志里能看到 `pnpm run build`。两次唯一差别是「那段时间 github.com 是否可达」。

**排查顺序**（不要跳过第 1 步）：

```bash
# 1. 本机直连对照：不通就基本确定是出网问题
curl -s -o /dev/null -w '%{http_code}\n' --max-time 10 \
  'https://github.com/actions/checkout/info/refs?service=git-upload-pack'

# 2. 用样例里配置的镜像自检（CI-24）
bash scripts/ci/check-runner-proxy.sh

# 3. 确认 runner 真的读到了新配置
#    配置只在启动时读取一次，改完不重启 = 没改。看 runner 启动日志里的 mirror 值。
```

**最容易漏的一点**：`$env:FOO=...` 在 PowerShell 里不会传给 `bash`（`bash -c 'echo ${FOO}'` 为空）。
用环境变量给脚本传参时，要写成 `bash -c 'FOO=... bash script.sh'`，否则脚本会用文件里的默认值，
测出来的「通过」是假绿。本项目在验证镜像时踩过这个坑。

### 3.4.3 工具链与模块代理：外网出口的第三个面

action 与镜像之外，`ci.yml` 还要从外网取 **Go 工具链**、**Node 工具链**与 **Go module**。
2026-11-27 PR #2 的 run #3874 实测：13 个 job 里 7 个失败，**全部卡在下载，没有一个走到业务逻辑**。

| job | 失败步骤 | 直接原因 |
|---|---|---|
| `fmt` | `Set up Go` | 下载 `go-1.26.11-linux-x64.tar.gz` 连续 `aborted`，最终 `context deadline exceeded` |
| `secrets` | `Set up Go` | 同上 |
| `openapi` | `OpenAPI validate` | `setup-go` 被标记 success 但 `go` 不在 PATH，报 `error: go not found in PATH` |
| `openapi-docs` | `Build OpenAPI artifacts` | Node 20 从 `nodejs.org` 下载 3 次 `aborted` 后 `context deadline exceeded` |
| `integration` | 集成测试 | `proxy.golang.org` 拉 `klauspost/compress@v1.20.1` → `unexpected EOF` |
| `vuln` | `govulncheck` | `proxy.golang.org` 拉 `smithy-go@v1.28.5` → `unexpected EOF`，进而 `undefined: smithy.InvalidParamsError` |

**同一个 URL、同一时间，结果可以相反**：`fmt` 与 `mod` 同时从
`github.com/actions/go-versions/releases/...` 下载同一个 Go 1.26.11，`mod` 用 178s 成功，
`fmt` 三次 `aborted` 后失败。差异只有链路带宽竞争，不是配置错误。
所以这类失败**重跑常能过**，但把「重跑能过」当解决方案会让 CI 长期不可信。

**已做的三项加固**：

1. **workflow 级 `GOPROXY` / `GOSUMDB`**（`ci.yml` 顶层 `env`）。此前只有
   `scripts/ci/gitee-job.sh` 内部 `export`，而 `integration`（跑 `run-integration-tests.sh`）、
   `vuln`（跑 `go install govulncheck` 与 `check-vuln.sh`）都**不经过该脚本**，因此仍走官方源。
   提升到 workflow 级后 13 个 job 全覆盖。
2. **`openapi` 增加 `Verify Go toolchain` 断言**。act runner 在 `setup-go` 下载中断时
   可能仍报 success（日志停在 `Attempting to download 1.26.11...`，没有
   `Successfully set up Go`），后续就变成莫名其妙的 `go not found in PATH`。
   显式断言让环境问题立刻暴露，不伪装成门禁失败。
3. **工具链本体改走国内镜像**（`GO_DOWNLOAD_BASE_URL` / `NODE_MIRROR`）。见下节。

**工具链镜像（2026-11-27 实测后已启用）**：两个 action 都提供了镜像参数，此前未用：

| action | 参数 | 本项目取值（仅非 GitHub 平台） |
|---|---|---|
| `setup-go` | `go-download-base-url`（或 env `GO_DOWNLOAD_BASE_URL`） | `https://golang.google.cn/dl` |
| `setup-node` | `mirror` | `https://npmmirror.com/mirrors/node` |

**runner 侧实测（run #3882，同一镜像、不同并发）**：

| job | 启动时间 | 下载耗时 | 结果 |
|---|---|---|---|
| `fmt` | 17:30（与 `mod` 并发） | 3 次 `aborted` | ❌ 超时 |
| `mod` | 17:30（与 `fmt` 并发） | 2.4m / 2.9m / 1.9m 后失败 | ❌ 超时 |
| `test` | 17:40（仍有 2 并发） | 137s | ✅ |
| `secrets` | 17:52（并发降到 1） | **21s** | ✅ |
| `build` | 17:59（并发降到 1） | **21s** | ✅ |

**run #3887 的转录推翻了「并发是主因」的结论**。该轮 `integration` 失败时，
同一 runner 上**只有一个其它 job（`test`）在跑**，而 `integration` 的三次尝试
分别在第 26s / 45s 报 `aborted`；紧接着启动的 `vuln` 在同样条件下 21s 成功。

再看跨 run 的失败分布（各 job 的 `Set up Go` 结果）：

| run | 失败的 job | 失败数/总数 |
|---|---|---|
| #3843 | （无） | 0/11 |
| #3874 | `fmt`、`secrets` | 2/11 |
| #3882 | `fmt`、`mod`、`lint`、`arch`、`openapi` | 5/11 |
| #3887 | `integration` | 1/11 |

同一镜像、同一提交代码，失败 job 在 run 之间**随机漂移**，且不同 run 的失败数
从 0 到 5 不等。这是**单一出口的偶发断流**，不是稳定的带宽竞争 —— 并发会放大
概率，但不是根因。

**因此 workfow 侧的修复是多源校验兜底**（`scripts/ci/install-go-toolchain.sh`，见 §3.4.4）：
`setup-go` 在非 GitHub 平台标为 `continue-on-error`，失败后由脚本依次尝试
nju / ustc / aliyun / golang.google.cn 四个镜像，逐源用官方 sha256 校验后再安装。

> 注意 `GO_DOWNLOAD_BASE_URL` 与 `GOPROXY` **互不影响**。前者是工具链压缩包基址，
> 后者只管路 module。只设 `GOPROXY` 不会让工具链下载变快 —— 这是本轮排查中
> 一度误判的点。
>
> 镜像候选实测结果：`mirrors.aliyun.com` / `mirrors.ustc.edu.cn` 的 golang 目录
> 早期测出 `403`（目录已下线或限制 UA），2026-11-27 复测两者均恢复可用
> （`mirrors.nju.edu.cn` 4.0MB/s、`mirrors.ustc.edu.cn` 1.3MB/s、
> `mirrors.aliyun.com` 0.9MB/s、`golang.google.cn` 0.6MB/s）；
> `goproxy.cn/dl` 返回 `404`（该路径不存在）。`gh-proxy.com` 能代理 `github.com`
> 的 releases（`HTTP 206`），但不代理 `go.dev`（`404`），因此不适合作为
> `go-download-base-url`。

**runner 侧的进一步优化（可选，非必需）**：多源兜底已让单个 job 不再因断流失败，
若要进一步缩短时长可二选一：

1. **降 `capacity` 到 1**（`runner.capacity`）：牺牲并行度换取每个 job 独占带宽。
2. **预置工具链**：在 runner 宿主装好 Go 1.26.11，把 `/usr/local/go` 挂进 job 容器，
   或让镜像自带该版本，则 `setup-go` 命中缓存、完全不下外网。

这两项属于 runner 运维配置，仓库内改不动，已在 `deploy/ci/gitea-runner.config.sample.yaml` 标注。

#### 3.4.4 工具链多源兜底（CI-19 / CI-20）

两个工具链在自建 runner 上有共同故障：官方下载地址随机 `aborted`，而 action 自带的
重试顺序会把整个 job 的 `timeout-minutes` 消耗掉。**关键结论是「不能靠
`continue-on-error` + 失败后兜底」**：2026-11-28 run #29 里 `fmt`（预算 10 分钟）
在 `Set up Go` 上耗掉 9 分 45 秒后整体超时，日志止于：

```text
15:17:07 Acquiring go1.26.11 from https://golang.google.cn/dl/go1.26.11.linux-amd64.tar.gz
15:24:05 aborted
15:24:05 Waiting 17 seconds before trying again
15:26:47 ##[error]context deadline exceeded
```

兜底步骤根本没有被执行的机会。因此 §1 表格里 CI-19/CI-20 的口径是
**两个平台 `if` 二选一**，自建 runner 直接走本地脚本，不给 `setup-go` /
`setup-node` 任何尝试时间。

```yaml
# ci.yml，11 个用 Go 的 job 与 2 个用 Node 的 job 统一照此写
- name: Set up Go (GitHub)
  if: env.GO_LOCAL_TOOLCHAIN != '1'
  uses: actions/setup-go@v7
  with:
    go-version-file: go.mod
    cache: true

- name: Set up Go (multi-source)
  if: env.GO_LOCAL_TOOLCHAIN == '1'
  run: bash scripts/ci/install-go-toolchain.sh

- name: Verify Go toolchain
  run: |
    if ! command -v go >/dev/null 2>&1; then
      echo "::error::setup-go（GitHub）与多源脚本（自建 runner）都未生效。" >&2
      exit 1
    fi
    go version
```

`GO_LOCAL_TOOLCHAIN` / `NODE_LOCAL_TOOLCHAIN` 由 `github.server_url` 决定，
**GitHub hosted runner 恒为 `0`**，走原来的 action、行为完全不变。
`Verify` 步骤在两边都执行：act runner 曾把未装成的 `setup-go` 报成 success，
只有命令级断言才能拦住这种假成功。

`scripts/ci/install-go-toolchain.sh` 的关键设计：

| 环节 | 做法 | 原因 |
|---|---|---|
| 取校验和 | 首选 `dl.google.com/go/<file>.sha256`（约 64 字节）；失败退回 `?mode=json`（约 22KB） | 带 `include=all` 的索引是 2.2MB，实测 25s 都下不完 |
| 下载 | nju → ustc → aliyun → golang.google.cn 依次尝试，`--retry 3` + `-C -` | 断流是随机的，多源 + 续传能把单次失败变成本地重试 |
| 校验 | `sha256sum` 与官方值比对，不符即丢弃换源 | 镜像可能返回截断包或错误页，不能盲信 |
| 安装 | 先解到临时目录，成功后再原子替换 GOROOT | 解压中断会留下半个 GOROOT，后续 step 的报错极具误导性 |
| 失败 | 逐源打印原因并 `exit 1` | 便于判断是「全部源都不可达」还是「某个源内容不对」 |

已实测的三种路径（2026-11-27 本地 WSL）：

- 正常：首源 sha256 通过，64MB 下载后安装成功，`go version go1.26.11 linux/amd64`；
- 首源不可达：自动跳到下一源并最终成功；
- 校验和不符（注入假期望值）：四个源全部被拒、`exit 1`、**不留下任何残缺安装**。

本地单独验证脚本（不碰宿主 `/usr/local/go`）：

```bash
GO_INSTALL_ROOT=/tmp/gotest bash scripts/ci/install-go-toolchain.sh
```

#### 3.4.5 Node 工具链（CI-20）

Node 侧的问题更隐蔽。2026-11-28 run #27 的日志：

```text
Run Set up Node
with:
  mirror: ${{ env.NODE_MIRROR || '' }}        # ← 原样回显，未被求值
  node-version: 20
Acquiring 20.20.2 - x64 from https://github.com/actions/node-versions/releases/...
aborted
...
::error::Unable to find Node version '20' for platform linux and architecture x64.
```

`actions/setup-node` **没有 `mirror` 输入**。YAML 对不存在的输入不会报错，
act runner 只是把它当普通字符串打印，下载始终走 `github.com/actions/node-versions`。
所以「配了镜像」是假象：`openapi-docs` 三次 `aborted` 后失败，`frontend`
靠第 3 次侥幸成功、单这一步耗掉约 3 分钟。

`scripts/ci/install-node-toolchain.sh` 的关键设计：

| 环节 | 做法 | 原因 |
|---|---|---|
| 版本解析 | 非 `x.y.z` 时先取 `index.json`，按主版本取最新 | 镜像上没有 `v20/` 目录，直接拼 URL 必 404（首版实测四源全 404） |
| 取校验和 | `SHASUMS256.txt` 逐源尝试，匹配 `node-v<ver>-linux-<arch>.tar.xz` | 与压缩包同源同名，避免版本串号 |
| 下载 | npmmirror → tuna → ustc → nodejs.org，`--retry 3` + `-C -` | 与 Go 侧同理 |
| 校验 | `sha256sum` 比对，不符即丢弃换源 | 镜像可能返回错误页 |
| 安装位置 | 默认 `/opt/node-toolchain`，通过 `GITHUB_PATH` 前置 | act runner 用 PATH 里的 node 执行每个 action（`docker exec cmd=[node ... dist/index.js]`），覆盖 `/usr/local/bin/node` 会伤及 harness |
| 安装方式 | 解到 staging 再 `mv` 替换整目录 | 同上，避免半个安装 |
| 失败 | 逐源打印原因并 `exit 1` | 便于区分故障类型 |

本地实测（2026-11-28 WSL）：

- `20` → 解析为 `20.20.2`，sha256 通过，安装成功；
- `frontend/.node-version` 的 `24.16.0` 走完整版本路径，同样一次成功；
- 二次执行命中「已存在，跳过安装」，幂等成立；
- `/usr/local/bin/node` 未被创建或覆盖。

**前端 flaky 单测的判定口径**：`packages/@core/ui-kit/form-ui` 下多个用例的断言跟在
异步校验链路（`validateField` → 规则 async → `zod safeParseAsync` → 渲染）之后，
`await flushPromises()` 只清空当前微任务队列，链路深度不足时断言会拿到 `undefined`
（run #25 / #27 各失败 1 个用例，且**每次失败的用例不同**）。这类断言必须改成
`vi.waitFor` 轮询真实定时器（`{ interval: 10, timeout: 3000 }`），不得加
`retry` 掩盖，也不得退化为弱断言 —— 判定标准是「变异测试能抓到回归」：
把被测行为改坏（如泄漏原始值、不 emit）后用例必须失败。

#### 3.4.6 工具型 action 的内部拉取（CI-21）

前三个面（action 本体、镜像、工具链）之外还有**第四个面**：某些 action 在运行时
还会自己去 clone 仓库或下载 release 资产。这类失败最容易被误判成网络抖动，因为它
出现在 action 内部，日志里全是 `git` 的原生命令。

2026-11-29 Gitea run #36（`image (admin-api)`，job 7298）实测：

```text
Run Restore Trivy binary from cache
Cache not found for input keys: trivy-binary-v0.70.0-Linux-X64
Run Checkout install script
  repository: aquasecurity/trivy            # ← 缓存未命中就 clone 源码
  ref: 75c4dc0f45c5d7ffd05ae26df1e0c666787bdf2a
[command]/usr/bin/git remote add origin https://github.com/aquasecurity/trivy
[command]/usr/bin/git config --file /tmp/git-credentials-*.config \
  http.https://github.com/.extraheader AUTHORIZATION: basic ***
[command]/usr/bin/git -c protocol.version=2 fetch --depth=1 origin 75c4dc0...
fatal: could not read Username for 'https://github.com': terminal prompts disabled
The process '/usr/bin/git' failed with exit code 128
Waiting 11 seconds before trying again      # 再等 20s，第 3 次后判失败
::error::The process '/usr/bin/git' failed with exit code 128
```

三个要点：

1. **是确定性失败，不是抖动**。`could not read Username` 说明 TCP 已连通、服务端
   回了 401，git 转而索要凭据；而 runner 禁用了交互输入。注入的 `token` 是 Gitea
   签发的 `GITHUB_TOKEN`，在 github.com 上等同匿名 → 每次必 401。**重跑必然复现**。
2. **缓存 key 带版本号**，所以每次升级 trivy、或每个新 runner 首跑都必 miss，
   「等缓存命中就好了」不成立。
3. **为何现在才暴露**：此前 `image` 流程都在更早的 `docker.io` 拉基础镜像阶段就失败，
   根本没走到 Trivy；Harbor pull-through cache 生效后第一次推进到这里。

对策（`scripts/ci/install-trivy.sh` + `skip-setup-trivy`）：

| 环节 | 做法 | 原因 |
|---|---|---|
| 绕开自带安装 | workflow 传 `skip-setup-trivy: "true"` | action 的 `Install Trivy` 步骤带 `if: inputs.skip-setup-trivy == 'false'`，置真即整步跳过，不再 clone 源码 |
| 谁来装 | `scripts/ci/install-trivy.sh` | 执行扫描的 `entrypoint.sh` 只按 PATH 找二进制（`TRIVY_CMD="${TRIVY_CMD:-trivy}"`），装进 PATH 即可 |
| 下载源 | gh-proxy → ghfast → github.com 直连 | release 资产与源码 clone 是两条链路：前者只要 HTTP GET，可被反代；后者要 git 协议 + 凭据 |
| 校验 | 官方 `trivy_<ver>_checksums.txt` 的 sha256，取不到即 `exit 1` | 扫描器二进制是供应链信任根，**不得**用「体量像不像」兜底 |
| 漏洞库源 | 多源回退：`public.ecr.aws` → `ghcr.io` → `aquasec`（`TRIVY_DB_REPOSITORY`） | 见下；warm job + 按日 Actions cache 防矩阵并发撞配额 |
| 安装位置 | 默认 `/opt/trivy-toolchain`，`GITHUB_PATH` 前置 | 与 Node 同理，不污染 runner harness |
| 版本 | workflow 级 `TRIVY_VERSION` 单点定义 | 三处对账：`env.TRIVY_VERSION` / action `version: v${{ env.TRIVY_VERSION }}` / 脚本 `DEFAULT_VERSION`；不一致会让「扫的版本」与「装好的版本」错位 |
| 断言 | `Verify Trivy` 检查 PATH + 版本 | 把「没装上」提前暴露，不伪装成后续扫描失败 |

本地实测（2026-11-29）：47,748,408 字节下载完成，sha256
`8b4376d5d6befe5c24d503f10ff136d9e0c49f9127a4279fd110b727929a5aa9` 与官方
checksums 一致，`trivy --version` 输出 `Version: 0.70.0`。二次执行命中「已存在，
跳过安装」，幂等成立。

**漏洞库（trivy-db）是独立的一环**，不要与二进制混淆：trivy 仍需拉漏洞库，
默认指向 `ghcr.io/aquasecurity/trivy-db`。Harbor 的 `admin_frame` 项目
**只代理 docker.io，不代理 ghcr.io**（2026-11-29 实测：`/api/v2.0/projects` 只有
`library` 一个公开项目；registry 协议拉 `admin_frame/aquasecurity/trivy-db`
返回 `401 UNAUTHORIZED`，而同一令牌拉 docker.io 代理路径正常）。

因此 db 采用 **多源回退 + 按日 cache**（`TRIVY_DB_REPOSITORY` /
`TRIVY_JAVA_DB_REPOSITORY`）：

| 项 | 约定 |
|---|---|
| 源顺序 | `public.ecr.aws/...` → `ghcr.io/aquasecurity/...` → `aquasec/...`（Docker Hub） |
| 限流症状 | ECR Public 匿名配额：`TOOMANYREQUESTS: Data limit exceeded`（按共享出口 IP 计） |
| warm job | `trivy-db` 先串行 `--download-db-only` / `--download-java-db-only`，写入 `cache-trivy-<UTC-date>` |
| matrix | `image` job `needs: [trivy-db]`，`trivy-action` `cache: true` + 同一 `cache-dir` |
| 与本地一致 | `scripts/ci/check-image-scan.sh` 使用同一多源列表 —— **两边同源，扫描结论才可比** |

两个易踩点：

1. `TRIVY_DB_REPOSITORY` 必须在 workflow 里**显式下发到 trivy 步骤的 `env:`**，
   不要依赖 workflow 级 `env` 的隐式继承：composite action 的步骤环境在 act runner
   上继承行为不稳定，漏传会静默退回单一 `ghcr.io`，又变成「本地绿、远端红」。
2. 仍拉不动时才用重手段：ECR Public OIDC 登录、或把 db 同步到自建 registry。
   **不要**为此关闭扫描。

**推广口径**：凡 `uses:` 的 action 若在其 `action.yaml` 里有 `skip-*-setup` /
`skip-*-install` 类输入，或运行时会 clone 第三方仓库，一律按本节处理 ——
自建 runner 上**不依赖 action 自带的安装逻辑**。


**配置前置（Gitea 侧首次接入必须完成）**：

1. 仓库 Settings → Actions → Variables 设 `IMAGE_REGISTRY`（如 `gitea.xiaosu.org.cn`）与 `IMAGE_REGISTRY_USERNAME`；
2. Secrets 设 `IMAGE_REGISTRY_PASSWORD`（Gitea access token，需 `write:package`）；
3. 确认 runner 有 `docker` 权限（`integration` job 需要起容器）。

未完成 1～3 时 `image` job 会**显式失败并打印修法**，不会静默产出半成品镜像。

**出网前置（可选，但自建 runner 强烈建议）**：`image` job 要拉 `docker/dockerfile:1` 前导镜像与
`golang` / `alpine` / `node` / `nginx` 基础镜像，全部来自 `docker.io`。自建 runner 到 docker.io
的链路可能只有几十 KB/s 并中途 `unexpected EOF`（2026-11-27 Gitea 实测：15MB blob 拉了 183s 后失败），
表现为 `ERROR: failed to solve: failed to copy: … EOF`，日志里停在 `# syntax=docker/dockerfile:1`。

对策：`image.yml` 默认把 `docker.io` 指向公共加速代理 `docker.1ms.run`
（buildkitd `[registry."docker.io"].mirrors`），无需额外凭据。
换地址用 Repository variable `DOCKERHUB_MIRROR`；设为 `-` 强制直连 docker.io。
若改回 Harbor pull-through，值需带项目前缀（如 `harbor.xiaosu.org.cn/admin_frame`）。

> 两个易踩的坑：
> 1. **必须用 `setup-buildx` 的 `config` 注入**。`docker-container` driver 的 buildkitd 跑在
>    独立容器里，改宿主 `/etc/docker/daemon.json` 对它完全无效（2026-11-27 实测）。
> 2. **Harbor 类代理要带项目前缀**：`harbor.xiaosu.org.cn/admin_frame` 能解析
>    `library/alpine`，裸域名会 `not found`。公共代理（如 `docker.1ms.run`）一般只需 host。

**漏洞库出口（`vuln` job / `make vuln`）**：`govulncheck` 直连 `vuln.go.dev` 拉取漏洞库
（`index/modules.json` 约 566KB，再按下标逐个拉 `ID/<OSV>.json.gz`）。这条链路与
`GOPROXY` **无关**，`GOPROXY` 指向国内镜像也不会加速它。2026-11-30 本地 `make ci-full`
实测：`Get "https://vuln.go.dev/ID/GO-2025-4007.json.gz": unexpected EOF`，
同一时刻用 `curl` 探测 `index/modules.json` 连续三次 `200`、耗时 5.2～8.7s ——
链路可用但吞吐低、易断流，属**传输层抖动**。

处置口径（`scripts/ci/check-vuln.sh`）：

| 变量 | 默认 | 作用 |
|---|---|---|
| `VULN_FETCH_RETRIES` | `3` | 仅对传输类错误重试；`exit 3`（真发现漏洞）与解析失败不重试 |
| `VULN_FETCH_DELAY` | `5` | 首次退避秒数，逐次翻倍（5 → 10 → 20） |
| `GOVULNDB` | 官方 | 指向可用镜像的漏洞库地址（govulncheck 原生支持） |

判定口径不变：重试耗尽仍失败会**显式**报「属环境问题而非漏洞发现」，并提示改用
`GOVULNDB`；白名单 `deps/vuln-allowlist.txt` 与到期日校验照旧。**不要**把这类失败
登记成跳过豁免（CI-17），也不要关掉扫描。

### 3.5 发版镜像流水线（`.github/workflows/image.yml`）

| 项 | 约定 |
|----|------|
| 触发 | push `main`/`master`、push `v*` tag、手动 `workflow_dispatch`；**不在 PR 触发**（RELS-16：PR / fork 不得写入可被部署引用的仓库） |
| 注册表 | 默认 `ghcr.io`（`GITHUB_TOKEN` 推送）；其它 registry 设 Repository variable `IMAGE_REGISTRY`，并配 `IMAGE_REGISTRY_USERNAME`（variable）+ `IMAGE_REGISTRY_PASSWORD`（secret）。**Gitea 的 `GITHUB_TOKEN` 对 ghcr.io 无效**，非 GitHub 平台必须显式配置，否则 `image` job 显式失败（见 §3.4.1） |
| 命名空间 | Repository variable `IMAGE_NAMESPACE`；未设时：`ghcr.io` → 仓库 owner，其它 registry（Harbor 等）→ `admin_frame`。生产 promote 目标由 `PROD_IMAGE_NAMESPACE`（默认 `admin_frame_prod`）控制 |
| 镜像名 | `<registry>/<namespace>/<cmd>`（后端 admin-api / biz-api / c-api / worker / migrate 与前端 web-admin / web-biz / web-config 各自独立，RELS-05） |
| 标签 | 分支：`sha-<short>`；tag：`<semver>` 与 `<semver>-sha-<short>`；**禁止** `latest`（RELS-01） |
| 架构 | `linux/amd64,linux/arm64`；后端 `Dockerfile` 固定 `BUILDPLATFORM` 后按 `TARGETARCH` 交叉编译；前端 `frontend/scripts/deploy/Dockerfile` 的 `build` 阶段**同样固定 `--platform=$BUILDPLATFORM`**（产物是静态文件，与目标架构无关），仅 nginx 运行阶段按 `TARGETARCH` 取镜像；缓存 scope 按镜像名隔离 |
| 版本 | 后端：`VERSION`/`COMMIT`/`BUILD_TIME` 经 ldflags 注入，`/version` 可核对（RELS-03）；前端：`GIT_SHA` 作为 build arg 注入 `GITHUB_SHA`/`VITE_APP_GIT_SHA`，产物 `index.html` 的 `x-app-git-sha` 与 tag 同源（FE-B-01/FE-B-03） |
| 扫描 | **先构建按 digest 推送（无 tag）→ 扫 → 通过后打标**（§3.4 / REL-D04）：Trivy `CRITICAL,HIGH`（`ignore-unfixed`）命中即 job 失败，坏镜像永不获得可引用 tag；含 OS 包与 Go 二进制。构建须 `provenance: false`，否则 digest 随构建漂移 |
| SBOM | 按推送后的 **digest** 生成 CycloneDX，作为 `sbom-<cmd>` artifact 上传（缺文件即失败）；同一 digest 上以 `cosign attest --type cyclonedx` 附加（RELS-13） |
| 签名 | 签 **digest**，不签 tag；cosign 经 `COSIGN_VERSION` 钉扎（RELS-13）。GitHub：keyless（`id-token: write`）。其它平台：`COSIGN_KEY_SIGNING=true` + Secret `COSIGN_PRIVATE_KEY` 走本地密钥对；未开启时打印降级警告并跳过（RELS-18），不得据此宣称供应链闭合 |
| 验签 | 不在本流水线：由 `release.yml` 的 `verify` job 在部署前完成（RELS-14）；本流水线只负责「签得对」。key 模式见 `COSIGN_PUBLIC_KEY` |
| promote | `release.yml` 的 `promote_image` 用 `cosign copy` 按 digest 复制到生产项目，并断言 `.sig/.att` 随迁（RELS-17）；禁止改成 `crane`/`skopeo` |
| retention | Harbor `admin_frame` / `admin_frame_prod` 已按 `docs/release/retention.md` 配置（RELS-19）；可复现：`bash scripts/ci/apply-harbor-retention.sh`；定期 `--dry-run-only` 防漂移 |
| 基础镜像 | 后端运行镜像 OS 必须在支持期内（当前 `alpine:3.24` 起） |
| 并发 | 不取消进行中的发布构建，避免「一半已推送」的不可追溯状态（与 CI-11 的区别在此：发布不适用取消） |
| 构建上下文 | matrix 每项带 `context` / `dockerfile`：后端为仓库根 + `deploy/docker/Dockerfile`，前端为 `frontend/` + `frontend/scripts/deploy/Dockerfile`，`target` 即镜像名 |
| 发布清单 | `release` job 汇总 8 个镜像的 digest 到 `images.json`（含 `web-admin`、`web-biz`、`web-config`），随 `v*` tag 的 GitHub Release 资产发布；任一无 digest 即失败 |

- 镜像推送**不是**合并门禁；但 `arch` job 内的 `check-release.sh` 会静态校验该文件（无 `:latest`、已禁用隐式 `latest`、扫描与版本注入齐备），`check-sbom.sh` 校验 SBOM/签名/验签结构（SB-01～SB-11）。
- 供应链门禁是**静态**的：`make check-sbom` 不联网、不需要 cosign，因此可在合并门禁里跑；真实密码学链路由 `release.yml` 首跑与 `scripts/ci/supply-chain-rehearsal.sh` 覆盖。
- Gitee 端暂未接入（需组织 registry 凭据）；接入前 Gitee 只跑质量门禁。
- GitLab 对标在 [`.gitlab/ci/image.yml`](../../.gitlab/ci/image.yml) 与 [`.gitlab/ci/release.yml`](../../.gitlab/ci/release.yml)：同样先按 digest 推送再扫描再打标，禁止 `latest`。注册表必须显式配置 `IMAGE_REGISTRY`（不用 GHCR 令牌）。签名只有密钥模式。`v*` tag 的 digest 清单写入 GitLab Release 产物 `dist/images.json`，不调用 `gh release`。发布图与 GitHub 相同（plan → preflight → digests → verify → staging → promote → canary → rollout），回滚只在金丝雀、全量或 promote 已开始后失败时执行。功能分支 push 不构建、不部署。

#### 3.5.1 多架构构建必须固定 BUILDPLATFORM（CI-22）

**规则**：任何 `FROM` 里做编译/打包的阶段，若产物与目标架构无关，必须写
`FROM --platform=$BUILDPLATFORM <image> AS <stage>`。只有真正需要按目标架构运行的
运行阶段，才允许不指定平台、由 buildx 按 `TARGETARCH` 解析基础镜像。

**为什么**：不固定时，buildx 会为 `linux/arm64` 用 QEMU 模拟整个构建阶段。
后端 `Dockerfile` 早就固定了（交叉编译），但前端 `frontend/scripts/deploy/Dockerfile`
漏了这一步 —— 后果是 `pnpm install` + `turbo build` + `vite` 在模拟器里各跑一遍。

2026-11-29 Gitea run #38 实测：

```text
image (web-admin) in_progress  s=03:24:04
#30 138.3 @vben/web-admin:build: vite v8.3.5 building client environment for production...
#30 138.6 @vben/web-admin:build: transforming...
                        ← 之后 36 分钟无任何输出
##[error]context deadline exceeded        （job timeout-minutes: 45 触发）
```

同一时刻 4 个后端镜像（03:18～03:24）已全部 success，说明不是 runner 整体卡死，
而是**前端构建阶段在 QEMU 里跑**。修复后本地实测：

| 项 | 修复前 | 修复后 |
|---|---|---|
| `[linux/amd64 build ...]` 步骤 | 有 | 有（5 步全在此平台） |
| `[linux/arm64 build ...]` 步骤 | **有**（QEMU 模拟） | **无** |
| arm64 分支执行的阶段 | build + nginx 运行阶段 | 仅 nginx 运行阶段 |

验证口径：`docker buildx build --platform linux/amd64,linux/arm64 --progress plain`
的日志里，`[linux/arm64 build N/M]` 必须**一条都没有**。这是可断言的判据，
不要靠「快了很多」这种主观感受判定。

**易混淆点**：`--platform=$BUILDPLATFORM` 是 **Dockerfile 内置的自动 ARG**，
不需要也不应该在文件里写 `ARG BUILDPLATFORM`；写成普通 `ARG` 反而会拿到空值。
`check-frontend-dockerfile.sh` 的 build arg 白名单只放行 `NODE_VERSION` /
`PNPM_VERSION` / `GIT_SHA` / `APK_CACHE_BUSTER`。`APK_CACHE_BUSTER` 由 image workflow
传入唯一 `GITHUB_RUN_ID`，让每次构建都重新执行运行基座的 `apk upgrade`；它只影响
构建缓存键，不进入最终 nginx 镜像。

#### 3.5.2 运行镜像必须 `apk upgrade`（CI-23）

**规则**：以 `alpine` 为基础运行镜像的阶段，必须执行 `apk upgrade --no-cache`。
若多个 target 共用运行基座，应抽出一个中间阶段（如 `nginx-base`）承载升级，
避免每个 target 各升一遍、也避免漏掉某个 target。

**为什么**：基础镜像 tag（如 `nginx:stable-alpine`）的**重新发布节奏**与
alpine 仓库的**补丁节奏**不同步。tag 是「某天构建时的快照」，仓库里的补丁包
可能早已发布，但 tag 没重建，镜像内就一直是旧包。Trivy 扫的是镜像内的实际
OS 包，因此会被扫描门禁（RELS-06）拦下。

2026-11-29 run #39 实测（前端构建修好后第一次真正跑到扫描）：

```text
│ libxml2 │ CVE-2026-11979 │ HIGH │ fixed │ 2.13.9-r3 │ 2.13.9-r5 │
│         │ CVE-2026-86138 │ HIGH │ ...   │ 2.13.9-r3 │ 2.13.9-r4 │
│         │ CVE-2026-86139 │ HIGH │ ...   │ 2.13.9-r3 │ 2.13.9-r4 │
│         │ CVE-2026-86140 │ HIGH │ ...   │ 2.13.9-r3 │ 2.13.9-r4 │
│         │ CVE-2026-86142 │ HIGH │ ...   │ 2.13.9-r3 │ 2.13.9-r4 │
│         │ CVE-2026-86143 │ HIGH │ ...   │ 2.13.9-r3 │ 2.13.9-r4 │
```

镜像内是 `2.13.9-r3`，而 `apk policy libxml2` 明确显示 alpine v3.24 仓库已有
`2.13.9-r5` 可升级 —— 即 **官方 tag 落后于补丁**。加上 `apk upgrade` 后实测：

| 项 | 修复前 | 修复后 |
|---|---|---|
| 镜像内 libxml2 | `2.13.9-r3` | `2.13.9-r5` |
| Trivy 结果（CRITICAL,HIGH, ignore-unfixed） | 5 个 HIGH | `Vulnerabilities: 0`，exit 0 |
| `nginx -t` | — | `syntax is ok` |

**不要**改成 `apk add libxml2=<精确版本>`：补丁号会随上游漂移，钉死版本会让下次
补丁发布时又变红，且容易漏掉别的包。`apk upgrade` 取当前仓库最新，扫描门禁才是
真正的回归防线——不能为了「构建稳定」而放过已知高危。

**副作用提示**：`apk upgrade` 会更新整个基础系统的包，导致镜像层 cache 失效、
构建变慢（每次都要查仓库）。这是有意的取舍：漏洞门禁优先于构建速度；若确实需要
加速，应在内网自建 rebase 过的 base 镜像，而不是去掉 upgrade。

**反向检查**：`docker run --rm <image> apk version -l '<'` 能列出镜像内所有
「有更新但未装」的包。这条命令可用于本地快速复核，不必等 CI 扫描。


---

## 4. 流水线拓扑

```text
                    ┌── fmt
                    ├── mod
PR / push main ──►  ├── lint
                    ├── test  (+ race, coverage, TEST gates)
                    ├── vuln  (+ deps / licenses)
                    ├── arch  (cross-transport)
                    ├── secrets (gitleaks + debug + config examples)
                    ├── openapi (validate + breaking)
                    ├── build (all cmd)
                    └── frontend (lint/type/unit/build；CI-18 / FE-CI-01)
```

```text
push main / v* tag ──► image (buildx 多架构 + Trivy 扫描；非合并门禁)
```

- 各检查 **并行**（平台支持时）；任一失败 → 合并阻断。
- Gitee：同 stage 下多 step 无 `dependsOn` 即并行；`strategy: fast`。

---

## 5. 本地对齐（MUST）

```bash
make fmt-check       # CI-03
make tidy-check      # CI-07
make lint            # CI-04
make test-ci         # CI-05
make vuln            # CI-06
make check-transport # CI-09
make openapi         # API-01/07/08
make test-ci         # CI-05 + TEST 门禁
make vuln            # CI-06 / DEP-04
make check-deps      # DEP-01/03/05
make check-no-static-config    # CFG-01/06（禁止新增静态配置）
make check-migrations     # DATA-01/02/03
make check-reliability    # REL-01/02/05
make check-observability  # OBS-01/02/04
make check-git            # GIT-05/06
make check-release        # RELS-01/02/03/07
make check-runbooks       # RB-01～04
make check-oncall         # RB-08/09（ENT-18）
make check-audit          # AUD-01/02/04
make check-license        # LIC-01/02/06
make check-codegen        # GEN-01/02
make check-perf           # PERF-01/02
make build                # CI-08
make docker-push VERSION=<semver|sha>   # 发版镜像推送（本地复现；多架构见 CI `image`）
make image-scan                        # 本地复现 image job 的 Trivy 扫描（HIGH/CRITICAL）
make frontend-check                    # CI-18 / FE-CI-01：前端 audit/lint/type/unit/build（需 pnpm 11 + Node 24；不进 make ci；含两 app 冒烟与覆盖率）
```

或一键：

```bash
make ci
```

`make ci` 失败时**禁止**依赖「远端 CI 会过」而强行合入。

### 5.1 本地判定等价（CI-17）

本地与远端**同一判定**：缺 MySQL DSN、缺覆盖率基线、缺 CGO/`-race` 工具链等导致的
跳过一律失败，**禁止**靠豁免表白名单把缺口藏成绿灯。

| 命令 | 覆盖 | 用途 |
|------|------|------|
| `make ci` | 必跑门禁 + 严格模式（任何跳过即失败；需 `IAM_TEST_MYSQL_DSN`） | 日常 / 提交前 |
| `make ci-full` | 拉起 MySQL/Redis/RustFS + 严格 `ci-gates` + `tests/integration/...` + `-race` + 镜像 Trivy | 合并前 / 改 CI、依赖、覆盖率相关代码时 |

`make ci-strict` 是 `make ci` 的别名（保留兼容）。`make ci-full` 需要 docker + compose v2；
`--skip-race` / `--skip-image` 仅用于排障，合并前不得作为「全绿」依据。
`scripts/ci/ci-run.sh` 的 `ALLOW` 表必须保持为空——缺依赖时补齐环境，不得登记豁免。

**`ci-full` 必须把 compose 的依赖真正接进门禁**（2026-11-30 实测踩到）：

| 依赖 | 变量 | 不传的后果 |
|---|---|---|
| MySQL | `IAM_TEST_MYSQL_DSN` 等域 DSN | `check-iam-coverage.sh` 硬失败（已生效） |
| MySQL | `MIGRATE_DSN` | `check-migration-gate.sh` 的 **MG-07** 只打印 `skipped`，严格模式下整轮失败——库起了却没用上 |
| RustFS | `TEST_S3_*` | 存储相关集成用例静默不跑 |

`ci-full` 现在把这些变量在调用 `ci-gates` 时一并注入（`MIGRATE_DSN` 默认复用
`admin_frame_test` 的 DSN），所以本地与远端跑的是同一组断言，不是「本地更宽松」。

**工具必须在 PATH**：`golangci-lint` / `govulncheck` / `goimports` / `gosec` 由
`go install` 落在 `$(go env GOPATH)/bin`，而 WSL 与 Git Bash 默认不含该目录，
表现为 `golangci-lint: No such file or directory`（环境缺失，不是门禁结论）。
`ci-run.sh` 与 `gitee-job.sh` 已在执行前统一补齐 PATH；缺工具仍会硬失败。

典型红绿不一致的成因与对策：

| 现象 | 成因 | 对策 |
|------|------|------|
| 本地 `test-ci` 报 `IAM_TEST_MYSQL_DSN is required` | 未注入测试库 DSN（现已禁止跳过） | `make ci-full`，或 export 与远端一致的 DSN |
| 报 `MG-07: skipped` 后严格失败 | 未传 `MIGRATE_DSN`，schema 探测没跑 | `make ci-full`（已自动注入） |
| 报 `golangci-lint: No such file or directory` | `$(go env GOPATH)/bin` 不在 PATH | 重新执行 `make ci`（`ci-run.sh` 已补齐）或 `export PATH="$HOME/go/bin:$PATH"` |
| `govulncheck` 报 `unexpected EOF` | `vuln.go.dev` 传输抖动，非漏洞 | 重试已内置（§3.4.3）；仍失败则设 `GOVULNDB` |
| `image` job 报 HIGH CVE，本地 `make vuln` 绿 | govulncheck 看代码可达性，Trivy 扫二进制模块 + OS 包 | `make image-scan` / `make ci-full` |
| `integration` job 红，本地只跑了 `make ci` | `tests/integration/...` 在 `ci-full` 步骤 3 | `make ci-full`，或 `make test-integration` |
| 新增 job 本地没有对应命令 | job 与 make 目标各自演进 | `make check-ci-parity`（CI-16） |

---

## 6. 分支保护与仓库设置（MUST，人工一次配置）

### GitHub

1. 保护 `main`（或默认分支）
2. Require a pull request before merging
3. Require status checks：勾选 `CI` workflow 全部必跑 job（含 `frontend`；该 job 无 paths 过滤，不会因纯后端 PR 被 skip）
4. 限制无检查强推；应急绕过须事后补跑

### Gitee

1. 保护默认分支 / 设置合并规则
2. 要求关联 PR 流水线（`PR CI` / `pr-pipeline`）通过后方可合并
3. 确认质量门禁 stage 内包含 `frontend` step（`build@nodejs`，调用 `gitee-job.sh frontend`）
4. 限制管理员绕过；应急流程同 GitHub

未完成分支保护前，流水线文件合入仍视为「门禁未闭环」。

---

## 7. 失败策略

| 场景 | 策略 |
|------|------|
| fmt / tidy diff | 本地 `make fmt` / `go mod tidy` 后提交 |
| lint | 按 `.golangci.yml` 与注释/风格专文修复；例外走 `nolint`+原因 |
| test / race | 修复或补测；禁止无 issue 的 `t.Skip` 掩盖必测场景 |
| vuln | 升级依赖或官方缓解；否则 ADR + 风险接受后方可临时豁免 |
| image（Trivy 命中） | 升级依赖 / 基础镜像到修复版本（如 grpc 补丁版、`alpine` 支持期内 minor）；**禁止**放宽 severity 或加 ignore 消警；确属不可触达且无修复走 ADR 豁免（含到期日） |
| arch 跨端引用 | 删除错误 import；端能力只通过 app/domain 共享 |
| arch OC-03 报 `ModuleNotFoundError: No module named 'yaml'` | 按 §3.1「工具依赖」安装钉扎版 PyYAML；禁止跳过路由断言 |
| `Set up Go` 报 `aborted` / 超时 | 自建 runner 的单一镜像断流，由 §3.4.4 的多源兜底自动接管；若兜底也失败，看日志里逐源列出的原因 |
| 前端单测本地通过、CI 失败（同提交、同版本） | 先按 flaky 对待：**不要在断言里加 `sleep`**，改为「轮询等待条件成立」（如 `form-integration.test.ts` 的 `waitFor`）。`flushPromises()` 只清空当前微任务队列，校验链路（vee-validate `onBlurAsync` → 规则 `async` → zod `safeParseAsync` → 渲染）需要多轮，实测 blur 后 2 轮才渲染出错误 |
| 平台 / 插件故障 | 可重跑；连续失败升级 Owner，不降低检查标准 |
| Gitee Go 版本不足 | 换自建 Agent 或升级构建镜像，见 §3.3 |

---

## 8. 缓存、性能与成本

- GitHub：`setup-go` cache；golangci-lint-action 缓存
- Gitee：依赖平台构建缓存；配置 `GOPROXY` 加速模块下载
- 不在 PR 构建/推送镜像；仅在 push `main`/`master` 与 `v*` tag 触发 `image`（§3.5），避免重复构建与成本
- 前端：`setup-node` 的 pnpm store 缓存，键为 `frontend/pnpm-lock.yaml`；Gitee `build@nodejs` 依赖平台缓存
- 不可用路径过滤跳过 fmt/lint/test/vuln（含 frontend）

---

## 9. 安全（CI 面）

- 不 `echo` secrets；不把平台 Token 打进日志
- Fork/外部 PR 不授予写权限、不暴露组织密钥
- 第三方 Action / 插件钉扎版本，升级看 release notes

---

## 10. 例外与豁免

1. **临时跳过某检查**：禁止对 CI-03～CI-09 使用「失败继续」，除非 Owner 书面批准且设到期日。
2. **紧急热修**：绕过保护后 24h 内补跑全绿，并在变更单注明。
3. **govuln 误报/无修复**：ADR 记录 CVE、影响面、缓解与复查日期。

---

## 11. Review / 变更检查清单

改动 `.github/workflows/**`、`.workflow/**`、`scripts/ci/gitee-job.sh` 或本专文时：

- [ ] CI-03～CI-09 在 **GitHub 与 Gitee**（若都启用）仍失败即失败
- [ ] 两边检查命令与 `make ci` / `gitee-job.sh` 一致
- [ ] 版本仍钉扎；权限未被放宽
- [ ] `image` 相关改动仍满足 RELS（无 `:latest`、扫描保留、版本注入未删减）
- [ ] 已更新本专文映射表（若有增删 job）
- [ ] `make check-ci-parity` 通过：新增/改名 job 已在 `check-ci-parity.sh` 登记本地入口（CI-16）
- [ ] 前端 job / Gitee step / `make frontend-check` 仍同源于 `scripts/ci/frontend-check.sh`（CI-18 / FE-CI-01），且含 `check-frontend-security.sh`（FE-S-01）、`check-frontend-gates.sh`（FE-G-06）、`pnpm audit`（FE-G-07）与 `check-frontend-build-meta.sh`（FE-B-01）、`check-frontend-dockerfile.sh`（FE-B-02）
- [ ] 新门禁若依赖外部工具/服务，已说明 `make ci-full` 如何提供；禁止在 `ci-run.sh` 新增跳过豁免（CI-17）

---

## 12. 与工具链对应

| 工具 / 文件 | 作用 |
|-------------|------|
| `.github/workflows/ci.yml` | GitHub 强制执行 |
| `.github/workflows/image.yml` | 发版镜像构建 / 推送 / Trivy 扫描（§3.5）；静态检查仍解析此文件 |
| `.gitlab-ci.yml` 与 `.gitlab/ci/` | GitLab 合并门禁、镜像、发布与夜间 E2E |
| `scripts/ci/gitlab-image.sh` | GitLab 单镜像构建（digest、Trivy、SBOM、打标、密钥签名） |
| `scripts/ci/gitlab-release.sh` | GitLab 发布阶段（plan 至 rollback） |
| `.workflow/*.yml` | Gitee Go 强制执行 |
| `scripts/ci/gitee-job.sh` | Gitee 与本地可复用的 job 实现 |
| `scripts/ci/check-vuln.sh` | `vuln` job：govulncheck + `deps/vuln-allowlist.txt` 受控例外（带到期日）；漏洞库传输层抖动有界重试（`VULN_FETCH_RETRIES` / `VULN_FETCH_DELAY` / `GOVULNDB`） |
| `scripts/ci/check-transport-imports.sh` | CI-09 |
| `scripts/ci/check-ci-paths.sh` | CI-15 |
| `scripts/ci/check-ci-parity.sh` | CI-16：workflow job ↔ 本地入口一致性 |
| `scripts/ci/frontend-check.sh` | CI-18 / FE-CI-01：前端门禁唯一入口（GitHub job、Gitee step、make 共用；14 步含 audit、XSS 巡检、安全响应头、apps 冒烟与覆盖率、镜像 Dockerfile、构建元数据） |
| `scripts/ci/check-frontend-security.sh` | FE-S-01：XSS 出口巡检（v-html/innerHTML/eval/new Function/window.open 缺 noopener），例外见 `frontend-security-allowlist.txt`（带到期日；由 `frontend-check.sh` 第 4 步调用） |
| `scripts/ci/check-frontend-gates.sh` | FE-G-06：apps 冒烟用例存在性 + `v-access`/`pageMap` 覆盖断言（由 `frontend-check.sh` 第 10 步调用） |
| `frontend/.node-version` / `frontend/pnpm-lock.yaml` | 前端工具链钉扎（Node 24.16.0 + pnpm 11.16.0） |
| `scripts/ci/ci-run.sh` | CI-17：跳过项汇总；默认严格（被 `make ci` 调用），不允许豁免跳过；执行前补齐 `$(go env GOPATH)/bin` |
| `scripts/ci/ci-full.sh` | CI-17：本地判定等价（service 容器 + integration + `-race` + 镜像扫描），并注入 `MIGRATE_DSN` 等依赖变量 |
| `scripts/ci/run-race-tests.sh` | 容器内 `-race`（补足本地无 CGO 的降级） |
| `scripts/ci/check-image-scan.sh` | 本地复现 `image` job 的 Trivy 扫描 |
| `scripts/ci/check-openapi.sh` | API-01/07/08 |
| `scripts/ci/run-tests.sh` + `check-test-gates.sh` | TEST-01～05 |
| `scripts/ci/check-deps.sh` | DEP-01/03/05 |
| `scripts/ci/check-no-static-config.sh` | CFG-01/06 |
| `scripts/ci/check-migrations.sh` | DATA-01/02/03 |
| `scripts/ci/check-reliability.sh` | REL-01/02/05 |
| `scripts/ci/check-observability.sh` | OBS-01/02/04 |
| `scripts/ci/check-git.sh` | GIT-05/06 |
| `scripts/ci/check-release.sh` | RELS-01/02/03/07 |
| `scripts/ci/check-runbooks.sh` | RB-01～04 |
| `scripts/ci/check-oncall.sh` | RB-08/09（ENT-18） |
| `scripts/ci/check-audit.sh` | AUD-01/02/04 |
| `scripts/ci/check-license.sh` | LIC-01/02/06 |
| `scripts/ci/check-codegen.sh` | GEN-01/02 |
| `scripts/ci/check-perf.sh` | PERF-01/02 |
| `deps/allowed-licenses.txt` / `forbidden-licenses.txt` / `NOTICE` | 许可证策略 |
| `deps/replace-allowlist.txt` | 依赖 replace |
| `.github/dependabot.yml` | DEP-07 |
| `Makefile`（`ci` / `fmt-check` / …） | 本地对齐 |
| `.golangci.yml` | CI-04 规则集 |
| 本文件 | 规范正文 |

后续 TEST/DEP 等专文启用新检查时，须 **同时** 更新 GitHub workflow、Gitee `.workflow` 与（如需要）`gitee-job.sh`。
