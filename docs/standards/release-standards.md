# 工程化发布与镜像规范（硬约束）

> **状态**：生效中（Normative）  
> **效力**：与 `docs/architecture/overview.md` 同等；违反则 MR **不得合并**  
> **适用范围**：本仓库镜像构建、版本暴露、生产发布与回滚  
> **关联**：架构 §十八；迁移顺序见 `DATA_STANDARDS.md`；探针见 `OBSERVABILITY_STANDARDS.md`  
> **执行方式**：`check-release.sh` + 发布 Checklist + Review  
> **最后更新**：2026-11-29（REL-D02 关闭：Harbor `admin_frame` / `admin_frame_prod` 已按 retention.md 配保留策略并 dry-run 通过；可复现脚本 `apply-harbor-retention.sh`。前次同日：REL-D01/D03/D04 关闭）  
> **变更方式**：修改本规范须同步更新 `deploy/docker/Dockerfile`、`scripts/ci/check-release.sh`、`docs/release/` 与架构 §十八，经架构 Owner Review

---

## 1. 目标

1. **可追溯**：运行中实例可通过 `/version` 对齐 git commit 与构建时间。  
2. **可回滚**：发布使用不可变引用（tag + digest）；禁止依赖浮动 `latest`。  
3. **可检查**：发版前有固定 Checklist；镜像与迁移顺序受控。

---

## 2. 硬约束一览（MUST）

| ID | 约束 | 门禁 |
|----|------|------|
| RELS-01 | `Dockerfile`（及同类构建文件）**禁止**基础镜像或推送标签使用浮动 `latest` | `check-release.sh` |
| RELS-02 | 运行镜像必须有 `HEALTHCHECK`（或编排层等价探针），指向 `/healthz` | `check-release.sh` + OBS |
| RELS-03 | 构建注入 `version` / `commit` / `build_time`（ldflags 或等价）；API 进程 `/version` 暴露上述字段 | 代码 + `check-release.sh` |
| RELS-04 | 生产部署引用 **tag + digest**（或至少不可变 digest）；回滚切换至上一已知良好 digest | Review + 发布 Checklist |
| RELS-05 | 三端 / worker **可独立**构建与发布；禁止无说明的捆绑强绑发版 | Review |
| RELS-06 | 含迁移的发版须遵循 expand → 代码 → contract（DATA-05）；Checklist 勾选。镜像扫描须**先于**可被引用的 tag（§3.4） | 发布 Checklist + `check-release.sh`（REL-D04） |
| RELS-07 | 发版前完成 [`docs/release/CHECKLIST.md`](../release/CHECKLIST.md) | Review |
| RELS-08 | 合并请求触及发布/镜像时须勾选发布自检 | PR 模板 |
| RELS-09 | 发布流水线必须先过**迁移门禁**（expand-only / append-only / 无未完成迁移）再部署；每次 `helm upgrade` 必须带 `--atomic --wait` | `.github/workflows/release.yml` + `check-migration-gate.sh` + `check-release.sh` |
| RELS-10 | 每次部署后必须跑发布冒烟（`/healthz`、`/readyz`、`/version` 版本一致、未认证 401） | `release-smoke.sh`（流水线强制） |
| RELS-11 | 生产放量前必须有金丝雀阶段：单端单副本、独立 release、指标门禁（流量下限 + 5xx + p95）达标才放量 | `values-canary.yaml` + `release-canary-gate.sh` |
| RELS-12 | 失败必须可自动回滚：`rollback` job 卸载金丝雀并把生产回退到上一 revision；人工命令固化在 runbook | `release.yml` + `runbooks/release-rollback.md` |
| RELS-13 | 每个发版镜像必须产出 **CycloneDX SBOM**（按 digest，随镜像 artifact 上传），并以 `cosign attest` 附加到同一 digest；SBOM 缺失视同发布失败 | `image.yml` + `check-sbom.sh`（SB-02/03/05） |
| RELS-14 | 部署前必须验签：签名身份须为**本仓库 `image.yml` 的 keyless 身份**、issuer 为 GitHub Actions，且同一 digest 上有 CycloneDX SBOM attestation；任一不满足即中止发布，不得 `continue-on-error` 或 `\|\| true` | `verify-supply-chain.sh` + `release.yml` + `check-sbom.sh`（SB-07/08/09/10） |
| RELS-15 | `v*` tag 必须产出 **GitHub Release**，资产固定为：二进制 bundle（`admin-frame-<version>-linux-<arch>.tar.gz`，amd64/arm64）、各 cmd 的 CycloneDX SBOM、`images.json`（镜像→digest）、`SHA256SUMS`；任一缺失视同发版失败 | `image.yml` + `check-release.sh` |
| RELS-16 | **推送目的地由流水线阶段决定**：PR / fork 构建**一律不推**任何可被部署引用的仓库；主干 push 只推可丢弃的 `sha-<short>`；`v*` tag 只推候选（`<semver>`）；生产只接受按 digest promote 的镜像（RELS-17）。禁止用「同一仓库 + 标签前缀」区分环境 | `check-release.sh`（无 `pull_request` 触发）+ Review |
| RELS-17 | **生产不重新构建**：候选到生产必须按**同一 digest** 用 `cosign copy` 复制（连带 `.sig/.att`），不得重新 `docker build`，也不得用只搬镜像的 `crane`/`skopeo`（实测 digest 一致但验签报 `no signatures found`）。重新构建会让「被扫描的」「被签名的」「被测的」「被上线的」变成四个不同对象 | `check-release.sh` + `promote-image.sh` + `release.yml` `promote_image` |
| RELS-18 | **无 OIDC 平台的验签降级必须显式**：签名/attestation 步骤须带平台 `if:` 条件，而不是让 cosign 在无 Fulcio 的环境里失败或被静默跳过；降级范围须在 §9 登记（仅作预发，或改用本地密钥对）。禁止用 `continue-on-error` / `\|\| true` 让验签「看起来通过」 | `check-sbom.sh`（SB-07/08/09）+ `check-release.sh`（签名步骤显式平台条件）+ Review |
| RELS-19 | **可丢弃产物必须有保留期**：`sha-<short>` 类标签在 registry 侧配 retention（建议 7～14 天）自动清理；`<semver>` 长期保留。禁止「只推不删」——registry 不是备份盘，无限累积会同时放大存储成本与误引用风险 | Review + registry retention policy |

---

## 3. 镜像与标签

| 环境 | 标签约定 | 说明 |
|------|----------|------|
| 本地 | `admin-frame/<cmd>:local` | 仅开发；**禁止**推送（`make docker-push` 会拒绝 `local`） |
| CI / 预发 | `<registry>/<cmd>:sha-<short>`（主干 push） | 可丢弃；对应 `image` 流水线分支产物 |
| 预发 / 生产候选 | `<registry>/<cmd>:<semver>` 与 `<semver>-sha-<short>`（tag push） | 由 `v*` tag 产出；保留 sha 便于回溯 |
| 生产 | `<registry>/<cmd>:<semver>` **且** 记录 digest `sha256:…` | 部署清单保存 digest |

镜像名与注册表：`<registry>/<owner>/<cmd>`，默认 `ghcr.io`（见 `docs/standards/ci-standards.md` §3.5）。

命名示例：`ghcr.io/org/admin-api:1.4.2@sha256:…`

**禁止**：生产 Deployment 仅写 `:latest`；禁止「构建机上最新的那次」无记录引用。

基础镜像：钉扎 major.minor（如 `alpine:3.24`）；生产流水线**推荐**锁定 digest，并在升级时显式变更。

**运行镜像 OS 必须在发行版支持期内**：过期基线（如已 EOL 的 `alpine:3.20`）会让 Trivy 只给出 `This OS version is no longer supported` 警告并**停止提供 OS 漏洞数据**，扫描结果变成「假绿」。`check-release.sh` 已对该下限做静态校验（`MIN_ALPINE_MINOR`），升级基础镜像时同步抬高该值。

### 3.1 推送时机与目的地（RELS-16 / RELS-17）

推送不是「构建完成后顺手做的事」，而是**把制品变成一个有地址、可被引用、且不可变的凭据**。
判断某个构建该不该推，看三个条件，缺一不可：

| 条件 | 含义 | 反例 |
|---|---|---|
| 可寻址 | CI 之外确实有东西要拉它（k8s、迁移 Job、另一个环境、别的团队） | 只在本机验证一次，用完即弃 |
| 不可变 | 有 digest 且不再重新指向 | 反复覆盖 `:dev` / `:test` 这类浮动标签 |
| 已过门禁 | 扫描 / SBOM / 签名齐备，**或**明确标注为未验证且不被生产引用 | 先推上去，指望「以后再扫」 |

按阶段决定推送，是唯一能同时满足「可追溯」与「权限可分层」的做法：

| 阶段 | 触发 | 是否推送 | 标签 | 保留期（RELS-19） |
|---|---|---|---|---|
| PR / fork | `pull_request` | **不推**（见 §3.2） | — | — |
| 主干合并 | push `main` | 推（可丢弃） | `sha-<short>` | 7～14 天 |
| 发布候选 | push `v*` tag | 推 | `<semver>` + `<semver>-sha-<short>` | 90 天 |
| 生产 | 金丝雀通过 | **按 digest 复制**，不重建（RELS-17） | `<semver>` | 长期 |

**为什么按环境分仓库（project）而不是靠标签前缀**：标签前缀（`dev-1.2.3` / `prod-1.2.3`）
无法承载权限边界——能给 `dev-*` 推送的凭据，同样能覆盖 `1.2.3`。只有拆成不同 project
（Harbor 的 `admin-frame-dev` / `-candidate` / `-prod`，各配独立 robot account 与 retention policy）
才能让「谁能写生产」成为一个可审计的授权事实。

**为什么生产不能重新构建**：一旦重建，被扫描的镜像、被签名的镜像、被冒烟测过的镜像、
最终上线的镜像就是四个不同对象，RELS-06 / RELS-13 / RELS-14 的保证在最后一步全部失效。
标准动作是按 digest 复制：

```bash
# 同一 digest 换仓库，并连带 .sig/.att（RELS-17）
# 禁止改成 crane/skopeo：它们只搬镜像 manifest，目标仓库验签会失败。
bash scripts/ci/promote-image.sh \
  <registry>/admin-frame-candidate/admin-api@sha256:<digest> \
  <registry>/admin-frame-prod/admin-api:1.4.2
```

### 3.2 明确不该推的情况

1. **PR / fork 构建**：这是最典型的供应链入口。外部贡献者改一行 `RUN`，就能把带后门的镜像
   写进一个「看起来属于本仓库」的路径。`image.yml` 只应在 push / tag 上触发，绝不加
   `pull_request`；确需在 PR 验证镜像构建，用 `push: false` 或独立无推送权限的沙箱 project。
2. **层内含凭据的镜像**：层是不可变的，删标签删不掉 blob。凭据一旦烤进层，等同于永久泄漏。
3. **本地 `:local`**：允许存在，禁止推送（`make docker-push` 已拒绝）。
4. **「留个备份」式的无目的推送**：构建产物不等于发布制品，registry 不是备份盘。

### 3.3 无 OIDC 平台的处理（RELS-18）

签名与 attestation 依赖 GitHub Actions 的 OIDC（Fulcio）。Gitea 等平台没有这个身份源，
当前 `image.yml` 的做法是给三个步骤加 `if: github.server_url == 'https://github.com'`。
这是**显式降级**，不是「签名成功了」：

- 该平台产出的镜像**没有签名与 attestation**，因此 RELS-14 的部署前验签在那个环境里没有可验对象；
- 降级的后果必须写清楚（该环境仅作预发 / 或改用本地密钥对），不能靠「流水线绿了」推断供应链已闭合；
- **禁止**换成 `continue-on-error` 或 `|| true`：那会让「验签失败」和「验签通过」在日志里长得一样，
  比不验签更危险。

### 3.4 扫描必须先于「可被引用的 tag」（REL-D04，2026-11-29 落地）

「构建完就 push，push 完再扫」的顺序有个结构性缺陷：**扫描失败时，坏镜像已经拿到了 tag**。
部署侧若只认 tag，就没有任何东西阻止它被拉起来 —— 扫描只让 CI 变红，没让坏镜像不可用。

现行顺序把「可引用」变成一个**扫描通过后才发生的事件**：

```text
build --output type=image,push-by-digest=true,push=true   # 只按 digest 存在，无 tag
  ↓  steps.build.outputs.digest
Trivy scan <image>@<digest>        # 命中 CRITICAL/HIGH → job 失败，后续不再执行
  ↓
docker buildx imagetools create -t <tag> <image>@<digest>  # 扫描通过后才打标
  ↓  断言每个 tag 解析出的 digest 与原 digest 相同
cosign sign <image>@<digest>       # 签在扫描之后
```

三个必须同时成立的前提：

| 前提 | 原因 | 缺失后果 |
|---|---|---|
| `push-by-digest=true` | 内容要先落 registry，后续才能按 digest 扫/签 | 无 tag 又不在 registry，无从扫描 |
| 打标用 `imagetools create` | 纯指针复制，不重算内容 | 重新 push 会改变 digest，前功尽弃 |
| `provenance: false` | 默认 provenance 含每次构建都变化的字段 | 相同输入两次构建 digest 不同，扫描对象与部署对象对不上 |

**`provenance: false` 是实测结论，不是保守选择**（2026-11-29 本地 docker-container builder）：

```text
同一 Dockerfile 连续构建两次：
  默认 provenance : sha256:defac8c5…  /  sha256:0ff4a10c…   ← 不一致
  provenance=false: sha256:5edacb21…  /  sha256:5edacb21…   ← 一致
```

默认情况下 index 里会多一个 `unknown/unknown` 平台的 attestation manifest，
其中含构建时间等易变字段，导致整个 index 的 digest 漂移。关掉后 digest 只由内容决定。
（若将来需要 SLSA provenance，应单独 attest 到 digest 上，而不是让 provenance 进 index——见
`release/supply-chain.md` SC-03。）

打标不改变 digest 也已实测：`imagetools create -t <tag> <image>@sha256:defac8c5…` 之后
`imagetools inspect <tag>` 仍解析出 `sha256:defac8c5…`，且 amd64/arm64 两个 manifest 都在。

---

## 4. 版本暴露

`GET /version`（匿名，见 SEC-07）响应至少包含：

```json
{
  "service": "admin-api",
  "version": "1.4.2",
  "commit": "abcdef0",
  "build_time": "2026-10-13T12:00:00Z"
}
```

- 本地未注入时可为 `dev` / `none` / `unknown`。  
- 生产禁止长期停留全 `dev`（发版 Checklist 校验）。

构建示例：

```bash
docker build --target admin-api \
  --build-arg VERSION=1.4.2 \
  --build-arg COMMIT="$(git rev-parse --short HEAD)" \
  --build-arg BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  -t admin-frame/admin-api:1.4.2 .
```

---

## 5. 发布与回滚

### 5.1 默认策略

- **滚动发布**；三端可独立变更（RELS-05）。  
- 高风险变更（含迁移、鉴权、计费路径）：**金丝雀**——见 §5.3。  
- DB：expand/contract，与 DATA 专文一致。

### 5.2 流水线（ENT-17 已落地）

[`.github/workflows/release.yml`](../../.github/workflows/release.yml) 的阶段与门禁：

| 阶段 | 触发条件 | 门禁 | 失败后果 |
|---|---|---|---|
| `plan` | tag `v*` / 手动 | 版本号 semver 校验 | 不进入后续阶段 |
| `preflight` | 同上 | `check-migration-gate.sh`（expand-only / append-only / dirty=false）+ `check-release.sh` | **任何环境都不部署** |
| `digests` | 非 dry_run 且 `RELEASE_ENABLED=true` | 每个镜像解析出 `sha256:` digest，形态校验 | 不允许用浮动 tag 继续 |
| `verify` | 同上 | `verify-supply-chain.sh`：8 个镜像（后端 5 + `web-admin`/`web-biz`/`web-config`）逐个验签（keyless 身份 + OIDC issuer）并校验 CycloneDX SBOM attestation 内容 | **中止发布**（RELS-14） |
| `staging` | Environment `staging` 审批 | `helm upgrade --atomic --wait` + 发布冒烟 +（可选）部署后 schema 探测 | 自动回滚，不进生产 |
| `canary` | Environment `production` 审批 | 独立 release 单副本 + 金丝雀冒烟 + 指标门禁（流量下限 / 5xx / p95） | 只保留金丝雀，生产流量不变 |
| `promote` | 金丝雀通过 | 全量 `helm upgrade --atomic --wait` + 冒烟 + 生产指标门禁 | `rollback` job 接管 |
| `rollback` | 任一发布阶段失败 | 卸载金丝雀、`helm rollback <release> 0`、回滚后冒烟 | 自动失败 → 人工按 runbook 介入（P1） |

关键约定：

- **迁移先于代码**：`preflight` 不过，`digests` 之后的所有作业都不会启动；
- **不可变引用**：全部 workload 与迁移 Job 都按 digest 部署（`image.digest`），tag 只作可读标识；
- **来源可信**：`verify` 在第一次 `helm upgrade` 之前完成，且是 `staging` 的硬依赖——删掉它或让它软失败都会被 `check-sbom.sh`（SB-07/08/10）拦住；
- **fail closed**：缺 `KUBE_CONFIG_*` / `STAGING_BASE_URL` / `CANARY_BASE_URL` / `PROM_URL` 时显式报错，不静默跳过；
- **dry_run**：手动触发默认只打印计划（`plan` + `preflight`），不接触任何集群；
- **开关**：仓库变量 `RELEASE_ENABLED` 未设为 `true` 时，`notice` job 明确写出「未部署及原因」。

### 5.3 金丝雀细则

- 以**独立 Helm release** 承载（`admin-frame-canary`），不复用生产 release 名：
  `Deployment.spec.selector` 不可变，改标签等于重建；独立 release 的 Service/Pod 名带 `-canary` 前缀，
  网关可按权重切流，回滚只需卸载该 release；
- 金丝雀**不执行迁移**（`migrate.enabled=false`）：迁移由生产 release 的 `pre-upgrade` Job 执行一次；
- 金丝雀固定单副本、关闭 HPA/PDB/Ingress（`deploy/helm/admin-frame/values-canary.yaml`）；
- 指标门禁先校验**请求速率下限**，避免「零流量 → 零错误 → 假绿」；指标按
  `namespace + pod=~"<canary>-<workload>-.*"` 过滤，不与稳定版混算。

### 5.4 回滚

1. 优先让流水线的 `rollback` job 完成（卸载金丝雀 + `helm rollback <release> 0` + 冒烟）；  
2. 自动化失败时按 runbook 人工执行（`helm history` → `helm rollback` → 冒烟）；  
3. 若已执行不可逆 contract 迁移：按 DATA / runbook，**禁止**盲目 down；走数据修复预案；  
4. 验证 `/readyz`、关键 RED 指标与业务冒烟；  
5. 事后补 Postmortem（若构成事故）。

详细命令见 [`docs/runbooks/release-rollback.md`](../runbooks/release-rollback.md)。

---

## 6. 镜像安全（基线）

- 发版流水线应对推送镜像做漏洞扫描（组织工具：Trivy / 云厂商扫描等）；**高危未缓解不得上生产**。  
  已落地：`.github/workflows/image.yml` 先按 digest 推送（无 tag）→ Trivy 扫 `CRITICAL,HIGH`（`ignore-unfixed`）→ 命中即 job 失败 → 通过后才打 tag 并签名（§3.4 / REL-D04）。扫描失败时该镜像**从未获得可被引用的 tag**。  
- 扫描失败**不得**通过「放宽 severity / 加 ignore 文件」解决；须先升级依赖或基础镜像。确属不可触达且无修复时，按 DEPENDENCY_STANDARDS §5 走 ADR 豁免（含到期日）。  
- 与 `govulncheck` 口径差异见 `docs/standards/dependency-standards.md` §5：`govulncheck` 按源码可达性判定，Trivy 按镜像实际内容判定，后者可能更严格。  
- 镜像非 root 运行；不含 `.git` 与源码树（多阶段构建）。  
- builder 阶段拉模块必须显式给 `GOPROXY`（本仓库默认 `https://goproxy.cn,direct`）。容器内的
  `go mod download` 不会继承宿主或 workflow 的 `GOPROXY`，构建镜像时曾出现成片
  `Get "https://proxy.golang.org/…": unexpected EOF`（2026-11-30 本地 `ci-full` 镜像扫描实测）。
- **SBOM（RELS-13）**：每个镜像按**推送后的 digest** 生成 CycloneDX（Trivy `--format cyclonedx`），作为 `sbom-<cmd>` artifact 上传（保留 90 天），并以 `cosign attest --type cyclonedx` 附加到同一 digest。按 tag 生成 SBOM 会把「被扫描的镜像」与「被部署的镜像」解耦，禁止。
- **签名（RELS-13）**：`cosign sign` 的对象必须是 digest（`<image>@sha256:...`），使用 **keyless**（OIDC → Fulcio 短期证书，`id-token: write`），不引入长期私钥 secret；签 tag 等于没签。
- **部署前验签（RELS-14）**：`release.yml` 的 `verify` job 在第一次 `helm upgrade` 之前调用 `scripts/ci/verify-supply-chain.sh`，逐个校验 8 个镜像（后端 5 + `web-admin`/`web-biz`/`web-config`）的签名与 SBOM，失败即中止（`staging` 把 `verify` 列入 `needs`，没有「跳过继续」的路径）。
- **为什么 digest 不够**：digest 只证明「内容没变」，不证明「内容来自本仓库的流水线」。有 registry 写权限的人（或凭据泄漏）推一个同 tag 的新 digest，`digests` 阶段照样能解析出合法 `sha256:`，冒烟也不会失败——验签是唯一能拦住这条路径的环节。
- **验证边界**：keyless 链路依赖 GitHub OIDC，本地无法复现。签名/验签/attestation 的等价演练见 `scripts/ci/supply-chain-rehearsal.sh`（本地 registry + 本地密钥对，11 项断言），细节与挂账见 [`release/supply-chain.md`](../release/supply-chain.md)。

### 6.1 Release 资产（RELS-15）

`image.yml` 在 `v*` tag 上除推送镜像外，还必须创建 GitHub Release，资产固定为：

| 资产 | 内容 | 用途 |
|---|---|---|
| `admin-frame-<version>-linux-{amd64,arm64}.tar.gz` | 5 个静态二进制（`CGO_ENABLED=0`，ldflags 与 Dockerfile 同源）+ `migrations/` | 无容器运行时可直接取包核对/演练；**不含**任何运行配置或凭据（CFG-01 / SEC-01） |
| `sbom-<cmd>.cdx.json` | 每个镜像按 digest 生成的 CycloneDX SBOM | 让 SBOM 在 workflow artifact 90 天过期后仍可追溯（RELS-13 的长期留存） |
| `images.json` | `version` / `commit` / `build_time` / `images`（每个 cmd 的 `<registry>/<owner>/<cmd>@sha256:…`） | 部署清单与运行中实例 `/version` 的核对基准（RELS-04） |
| `SHA256SUMS` | 上述所有资产的 sha256 | 离线校验制品未被替换 |

约束：

- 只在 tag 上产出。主干 push 的 `sha-` 镜像是可丢弃产物，进 Release 页会让「哪个是正式版」变模糊；
- digest 从 registry 解析（`docker buildx imagetools inspect`）而非复用构建步骤输出：Release 里写的必须是**已推送**的那个 digest；
- 同一 tag 重推时用 `gh release upload --clobber` 更新资产，不新建同名 Release；
- 发布说明由 `gh release create --generate-notes` 生成，不手写、不编造条目。

---

## 7. MUST NOT

- 生产使用 `:latest` 或可变浮动标签作为唯一引用。  
- 跳过 `/version` 字段注入的「纯手工」生产镜像。  
- 未完成发布 Checklist 即变更生产流量。  
- 在未就绪（`/readyz` 失败）时接入流量。  
- 绕过迁移门禁手工 `helm upgrade`（`--atomic` 与 expand 校验同时失效）。  
- 用「金丝雀零错误」作为放量依据而不校验其是否真的接到流量。  
- 部署未通过验签的镜像，或用 `continue-on-error` / `|| true` / `--insecure-ignore-tlog` 让验签「软失败」。  
- 只在 tag 上签名，或为「签名成功」而放宽 `--certificate-identity-regexp`（`.*` 等于不校验来源）。
- 只在 workflow artifact 里留 SBOM / 制品而不发布 Release 资产（90 天后无据可查，RELS-15）。
- 在 `pull_request` 上触发 `image.yml` 并推送（PR / fork 不得写入任何可被部署引用的仓库，RELS-16）。
- 在候选到生产之间重新 `docker build`（扫描 / 签名 / 冒烟会指向不同对象，RELS-17）。
- 用「流水线绿了」推断无 OIDC 平台的镜像已签名（该平台是显式降级，RELS-18）。
- 无限期保留 `sha-<short>` 等可丢弃标签（RELS-19）。

---

## 8. 本地与 CI

```bash
make check-release   # RELS-01/02/03 可自动项（含 image 流水线静态校验）
make check-sbom      # RELS-13/14 可自动项（SBOM / 签名 / 部署前验签的静态校验）
make docker          # 本地 tag:local（非生产）
make docker-push VERSION=<semver|sha>   # 本地复现推送（single-arch，不扫描）
make ci
```

| 平台 | 入口 |
|------|------|
| GitHub / Gitee | job `arch` 内跑 `check-release.sh` + `check-sbom.sh` |
| 发版镜像 | GitHub `image` 流水线（push main / `v*` tag；buildx 多架构 + Trivy + SBOM + cosign 签名） |
| 发版 | `docs/release/CHECKLIST.md`；部署前 `verify` job 验签 |
| 发布资产 | GitHub `image` 流水线的 `release` job（tag `v*`；二进制 bundle + SBOM + `images.json` + `SHA256SUMS`） |
| 供应链演练 | `bash scripts/ci/supply-chain-rehearsal.sh`（手动，需 docker） |
| MR | PR 模板「发布自检」 |

---

## 9. 例外

1. **本地 `:local` 标签**：允许，禁止推送到生产仓库。  
2. **热修来不及扫镜像**：Owner 批准 + 24h 内补扫；记录风险。  
3. **基础镜像 digest 滚动**：安全补丁升级须单独 MR，更新钉扎引用。
4. **单仓库单路径（当前现状）**：尚未按环境拆分 registry project 时，允许沿用
   `<registry>/<owner>/<cmd>` 单路径，但必须满足：`pull_request` 不触发推送（RELS-16）、
   生产按 digest 部署（RELS-04）、`sha-` 标签配 retention（RELS-19）。
   迁移到按环境分 project 后本例外自动失效。
5. **无 OIDC 平台用本地密钥对（RELS-18）**：Gitea 等平台开启 Repository variable
   `COSIGN_KEY_SIGNING=true`，并配置 Secret `COSIGN_PRIVATE_KEY`（可选 `COSIGN_PASSWORD`）；
   部署侧用 `COSIGN_PUBLIC_KEY` 调 `verify-supply-chain.sh`。key 模式没有透明日志与
   OIDC 身份绑定，脚本会打印 WARNING；未开启密钥模式时步骤打印降级警告并跳过签名，
   不得据此宣称满足 RELS-13 / RELS-14。

### 9.1 挂账（随真实落地关闭）

当前无未关闭挂账。已关闭项见下方。

> **REL-D02 已关闭（2026-11-29）**：Harbor 候选项目 `admin_frame`（retention id=1）
> 与生产项目 `admin_frame_prod`（id=3，retention id=2）已按 `docs/release/retention.md`
> §2.1/§2.2 配置；dry-run exec 276/277 均为 Success 且未误删。可复现：
> `bash scripts/ci/apply-harbor-retention.sh`。
>
> **REL-D01 已关闭（2026-11-29）**：`release.yml` 新增 `promote_image` job，
> 调用 `scripts/ci/promote-image.sh`（内部 `cosign copy`），复制后断言目标 digest
> 与源一致且 `.sig`/`.att` 存在。`check-release.sh` 断言执行语句是 cosign 而非
> crane/skopeo（变异测试：改成 crane 能拦）。`supply-chain-rehearsal.sh` 第 8 节
> 覆盖正向 promote + crane 丢签名反证。
>
> **REL-D03 已关闭（2026-11-29）**：`verify-supply-chain.sh` 支持 `COSIGN_PUBLIC_KEY`
> key 模式（与 OIDC 身份互斥、打印降级 WARNING）；`image.yml` 在非 GitHub 平台按
> `COSIGN_KEY_SIGNING` 用本地密钥签名/attest。运维侧仍须配置密钥对才能真正产出签名。
>
> **REL-D04 已关闭（2026-11-29）**：改为「构建按 digest 推送（无 tag）→ 扫描 → 通过后打标 → 签名」，
> 细节见 §3.4。关闭判据达成：`check-release.sh` 断言 `push-by-digest=true` 存在、`imagetools create`
> 晚于 `Trivy scan`、`provenance: false` 存在；`check-sbom.sh` 追加「sign 晚于 scan」断言。
> 三项均做过变异测试（改回 `push: true` / 删 `provenance` / 把打标提前），全部能拦下。

---

## 10. Review 清单

- [ ] Dockerfile 无 `latest`；HEALTHCHECK 指向 healthz  
- [ ] `/version` 含 version/commit/build_time  
- [ ] 生产引用含 digest；回滚点明确  
- [ ] 镜像由 `image` 流水线产出（非本机手工构建）  
- [ ] 迁移顺序与 Checklist 已完成  
- [ ] `make check-release` 通过  
- [ ] SBOM 已生成并随 digest 签名；`make check-sbom` 通过
- [ ] 推送目的地符合阶段（PR 不推 / 主干推 `sha-` / tag 推候选；RELS-16）
- [ ] 生产镜像按 digest 复制而非重建（RELS-17）
- [ ] 目标平台若跳过签名，降级已登记且未据此宣称供应链闭合（RELS-18）
- [ ] 可丢弃标签已纳入 retention（RELS-19）

---

## 11. 与工具链对应

| 工具 / 文件 | 作用 |
|-------------|------|
| `deploy/docker/Dockerfile` | 多 stage；版本 ARG；HEALTHCHECK；`BUILDPLATFORM` 交叉编译；builder 默认 `GOPROXY=https://goproxy.cn,direct`（可用 `--build-arg GOPROXY=` 覆盖） |
| `.github/workflows/image.yml` | 发版镜像：多架构构建 + 推送 + Trivy 扫描 + CycloneDX SBOM + cosign keyless 签名/attestation |
| `.github/workflows/release.yml` | 发布：迁移门禁 → **验签** → staging → **promote_image** → 金丝雀 → 放量 → 回滚 |
| `scripts/ci/promote-image.sh` | RELS-17：`cosign copy` + 断言目标 digest/`.sig`/`.att` |
| `scripts/ci/verify-supply-chain.sh` | RELS-14/18：部署前验签（keyless 或 key）+ SBOM attestation 内容校验 |
| `scripts/ci/check-sbom.sh` | RELS-13/14 静态门禁（SB-01～SB-11） |
| `scripts/ci/supply-chain-rehearsal.sh` | 本地等价演练（含 promote 与 key 模式，不含 OIDC） |
| `docs/release/supply-chain.md` | 威胁模型、验证边界与挂账 |
| `docs/release/retention.md` | RELS-19：Harbor/GHCR 保留策略配置表与验收 |
| `internal/platform/endpoints.go` | `/version` |
| `docs/release/CHECKLIST.md` | 发版核对 |
| `scripts/ci/check-release.sh` | RELS-01/02/03 |
| `docs/runbooks/release-rollback.md` | 回滚处置 |
| 本文件 | 规范正文 |
