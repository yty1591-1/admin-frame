# 文件存储域完善执行计划（Filestore Remediation）

> **状态**：进行中（v1.0，2026-11-29）
> **触发**：`feat/filestore` @ `64c150a` 已交付 M1 骨架，但生产闭环存在硬伤；文档文首仍标「待 M1 开工」与实现脱节
> **基线**：[filestore.md](../../design/filestore/filestore.md) §15 分期、[ADR-0020](../../adr/0020-filestore-domain-and-direct-upload.md)、`scripts/ci/check-filestore.sh`
> **分支**：`feat/filestore`（与 `feat/robot-gateway-integration` 拆分；合入时须保留双方 `biz-api` 装配）
> **效力**：本文件验收标准对合入具有约束力；任务关闭须附验收命令与输出
> **执行方式**：每条 `FS-R` **独立提交**，验收全绿后方可标记关闭；禁止与无关 CI/Helm/robot 改动混提
> **最后更新**：2026-11-29（FS-R01～R08 已关闭；计划闭环）

---

## 一、动机

### 1.1 当前实现的结构性缺口

| ID | 问题 | 证据 | 后果 |
| --- | --- | --- | --- |
| P-01 | 票据 `FileID` 未入 MySQL | `000044` 的 `file_upload_ticket` 无 `file_id` 列；`persistence/ticket.go` 不读写；`domain.UploadTicket.Validate` 要求 `FileID` | 真实 DB 上 Create/Get/Complete 会 Validate 失败；内存仓储单测掩盖 |
| P-02 | 配额未注入生产装配 | `filestoreruntime.Options.Quota` 三端均未赋值；`upload_service.quotaLimit` 恒 Unlimited | `quota_enforced=true` 时仍不限流，配额形同虚设 |
| P-03 | 业务指标几乎未挂钩 | `observability/metrics.go` 齐全；app 层无 `Upload`/`Presign`/`QuotaRejected`/`Download` 调用 | 告警与容量看板无法落地 |
| P-04 | 分片片大小硬校验缺失 | ADR-0020 决策 9；`verifyParts` 只校片数/ETag/总大小 | 可构造「过小中间片」绕过驱动下限或浪费会话 |
| P-05 | 文档与实现脱节 | `filestore.md` 文首「待 M1 开工」；§9.1 写 503、§9.2 写 404；usage 路径笔误 | 评审与门禁对照失真 |

### 1.2 已完成（不在本计划重做）

- domain / app / infrastructure(memory+persistence) / transport 三端路由
- OpenAPI 三端 paths/schemas；权限 `storage:*` 与审计 `file.*` 四处同步
- `pkg/storage` PostPolicy / PartPresign / PartList / Copier 预埋
- worker sweep、tenant `file_object` Boundary、默认 `filestore.enabled=false`
- `check-filestore.sh` FS-01～FS-08（偏静态）

### 1.3 明确不做（非本计划范围）

- CDN / 图片变体（`filestore.md` §1.1，另立 ADR-0021）
- M2 临时桶转正与多桶策略（契约已预埋，另立里程碑）
- M4 ClamAV / 云审核全链路（状态机已预留）
- M5 前端两阶段组件、容量报表页、分享链接
- M6 秒传 / `ref_count` 去重
- 与 robot-gateway 分支的合入冲突解决（合入时处理，不在本计划改 robot 历史）

---

## 二、目标与约束

### 2.1 目标

1. **生产可启用**：MySQL 路径票据 ↔ 对象标识自洽；配额可强制；指标可观测。
2. **M1 验收对齐**：分片硬校验、文档状态回写、门禁补强到「能抓住回归」。
3. **不扩大范围**：不提前做 M2/M4/M5；运维面（Helm/告警/Runbook）仅做最小可验项。

### 2.2 约束

- 未合入主干前，`000044` 可就地修正（本分支未发布）；若已有环境执行过 000044，改走增量迁移并在任务内注明。
- `QuotaPort` 必须复用 `tenant/app.QuotaEnforcer.Limit`，资源键 `storage.bytes`；不得在 filestore 内再造配额表读路径。
- 指标打点不得含文件名 / 对象 URL / 明文 PII（对齐 `filestore.md` §8.4）。
- 每条任务独立 Conventional Commit：`fix(filestore)` / `feat(filestore)` / `test(filestore)` / `docs(filestore)` / `ci`。

---

## 三、任务分解（严格按序）

```text
FS-R01 ──► FS-R02 ──► FS-R03 ──► FS-R04 ──► FS-R05
                                              │
                         FS-R06 ◄─────────────┘
                            │
                         FS-R07 ──► FS-R08（可并行准备，合入前串行关闭）
```

> **依赖**：R01 阻塞一切真实 DB 路径；R02 依赖 runtime 可装配；R03 依赖 R01/R02 主路径稳定后打点才有意义；R05 文档回写放在代码硬伤修完之后。

---

### FS-R01 票据 `file_id` 落库与仓储对齐

**状态**：已关闭  
**范围**：`migrations/000044_create_filestore.up.sql`（及 down 若需）、`internal/filestore/infrastructure/persistence/ticket.go`、相关单测

**内容**：

1. `file_upload_ticket` 增加 `file_id VARCHAR(32) NOT NULL`，与 `file_object.file_id` 同宽；唯一索引可选（票据短命，建议 `KEY idx_file_ticket_file_id (file_id)`，不做 UNIQUE——abort 后同 file_id 不应再现，但避免与历史脏数据纠缠）。
2. `ticketColumns` / `Create` / `scanTicket` 读写 `FileID`；占位符个数与列一致。
3. 补 persistence 层单测或扩展现有测：Create → GetByTicketID 往返 `FileID` 非空且相等（可用 sqlmock 或 testkit MySQL）。

**验收**：

- `go test ./internal/filestore/infrastructure/persistence/... -count=1`
- `go test ./internal/filestore/... -count=1`（内存路径不回归）
- 人工核对：`rg "file_id" migrations/000044_create_filestore.up.sql` 在 ticket 表内命中

---

### FS-R02 生产装配注入配额端口

**状态**：已关闭  
**范围**：`cmd/internal/filestoreruntime/runtime.go`、`cmd/admin-api/register.go`、`cmd/biz-api/register.go`、`cmd/c-api/register.go`、必要时 `cmd/internal/tenantruntime`

**内容**：

1. 在 `filestoreruntime.New` 内（或 register 层）取得与限流共用的 `QuotaEnforcer`，赋给 `Options.Quota`；`quota_enforced=false` 时仍注入端口（只统计不拒绝，与 `upload_service` 现有语义一致）。
2. 禁止三端各自复制装配逻辑；优先 runtime 内统一解析，register 只传 Channel/Service。
3. 单测：注入 `Limit=1` 的 stub 后，CreateTicket 超限返回 `ErrQuotaExceeded`（可挂在 runtime 或 app 已有测之上加装配烟测）。

**验收**：

- `rg "Quota:" cmd/internal/filestoreruntime cmd/*/register.go` 可见非 nil 注入路径
- `go test ./internal/filestore/app/... -count=1` 既有配额测仍绿
- `go test ./cmd/internal/filestoreruntime/... ./cmd/admin-api/... ./cmd/biz-api/... ./cmd/c-api/... -count=1`（能编译的包）

---

### FS-R03 业务指标挂钩

**状态**：已关闭  
**范围**：`internal/filestore/app/*_service.go`、`cmd/internal/filestoreruntime/runtime.go`、`internal/filestore/observability`

**内容**：

1. 将 `*observability.Metrics` 注入 Upload/Download/Object（或经 Options），在成功/失败路径打点：`Upload`、`UploadBytes`、`Presign`、`Multipart`、`Download`、`QuotaRejected`。
2. label 仅用 `result` / `category` / `op` 等枚举；禁止 filename、key、URL。
3. sweep 已有 `SweepDeleted` / `SetPendingTickets` 保持；补 `SetUsageBytes` 若有廉价来源，否则挂账到 FS-R08。

**验收**：

- `go test ./internal/filestore/... -count=1`
- 单测断言至少一条 Upload 成功路径递增 counter（可用 prometheus testutil 或现有模式）

---

### FS-R04 分片 `verifyParts` 片大小硬校验

**状态**：已关闭  
**范围**：`internal/filestore/app/upload_service.go`、`service_test.go`

**内容**：

1. 合并前校验：非末片 `size ∈ [min_part_bytes, part_size]`（min 取配置或 S3 惯例 5MiB，与 `filestore.part_size_bytes` / ADR 决策 9 对齐）；末片允许 `< part_size` 且 `> 0`。
2. 失败 AbortMultipart + 释放预占，返回可映射为 `40000` 的错误。
3. 单测：中间片过小 / 过大 / 末片合法。

**验收**：

- `go test ./internal/filestore/app/ -run VerifyParts -count=1`
- `go test ./internal/filestore/app/ -run Multipart -count=1`

---

### FS-R05 文档回写与口径统一

**状态**：已关闭  
**范围**：`docs/design/filestore/filestore.md`、`docs/README.md`、本计划进度表、必要时 `configcenter/spec/filestore.go` 描述

**内容**：

1. 文首状态改为「M1 实现进行中 / 见 remediation plan」；§15 标注 R01～R04 关闭项。
2. 统一 `enabled=false` → **不注册路由（404）**；删除或改正「503」表述。
3. usage 路径统一为 `/admin/v1/files/storage/usage`（与 OpenAPI/代码一致）。
4. `local-development.md` 补一句：local/memory 无 PostPolicy，大文件须 MinIO 或强制 multipart。

**验收**：

- `make check-doclinks`（或仓库等价门禁）
- `bash scripts/ci/check-filestore.sh`（FS-08 非目标断言仍过）

---

### FS-R06 门禁补强

**状态**：已关闭  
**范围**：`scripts/ci/check-filestore.sh`、必要时 `Makefile`

**内容**：

1. FS-02 增加迁移种子 `000045` 中 `storage:` 权限码存在性。
2. 新增 FS-09：`file_upload_ticket` DDL 含 `file_id`（防 R01 回退）。
3. 新增 FS-10：`filestoreruntime` 或 register 路径出现配额注入（字符串/符号级，防 R02 回退）。
4. FS-05 保持函数名断言；可选追加 `go test` 点名三个越权测（耗时可控则纳入）。

**验收**：

- `bash scripts/ci/check-filestore.sh` 全绿
- 故意删 `file_id` 列名时 FS-09 失败（本地证伪一次，不入库）

---

### FS-R07 集成烟测（最小）

**状态**：已关闭  
**范围**：`tests/integration/filestore/` + `testdb.MySQL` + 内存 blob

**内容**：

1. MySQL：票据 `FileID` 往返（防 persistence 缺列回归）。
2. CreateTicket → 直传（内存 blob）→ Complete → Get → SoftDelete 闭环。
3. 无 `TEST_MYSQL_DSN` 时由 testkit 跳过；不引入前端 E2E / MinIO POLICY-04。

**验收**：

- `go test ./tests/integration/filestore/... -count=1`（有 DSN 时绿；无 DSN 跳过）
- `docs/design/filestore/filestore.md` §14 回写集成烟测口径

---

### FS-R08 运维最小集（可延后，不阻塞 M1 代码合入）

**状态**：已关闭  
**范围**：`docs/runbooks/filestore.md`、`ALERTS.md`、`deploy/observability/prometheus/rules/filestore.yaml`

**内容**：

1. Runbook：桶不可用、AK/SK 轮换、孤儿清理、误删恢复、配额误判、sweep 停滞。
2. 告警落地 §13.2 可观测子集：`upload.error_rate_high` / `quota.reject_rate_high` / `pending.backlog`；`ALERTS.md` ↔ rules 双向登记。
3. Helm values 开关、`FilestoreStorageUnavailable` / `SweepStalled` / `ScanBacklog`、对账脚本仍挂账。

**验收**：

- Runbook 链入 `docs/runbooks/README.md`
- `bash scripts/ci/check-alerts.sh` 与 `bash scripts/ci/check-runbooks.sh` 通过
- 挂账：MinIO POLICY-04 真跑、Helm 启用开关、readyz storage 探针告警、reconcile 脚本

---

## 四、进度表

| ID | 标题 | 状态 | 关闭提交 |
| --- | --- | --- | --- |
| FS-R01 | 票据 file_id 落库 | 已关闭 | f47b394 |
| FS-R02 | 配额端口注入 | 已关闭 | f3d49ba |
| FS-R03 | 业务指标挂钩 | 已关闭 | c65c910 |
| FS-R04 | 分片片大小硬校验 | 已关闭 | a370b65 |
| FS-R05 | 文档回写 | 已关闭 | 05d4f1c |
| FS-R06 | 门禁补强 | 已关闭 | 49613e7 |
| FS-R07 | 集成烟测 | 已关闭 | b9428d8 |
| FS-R08 | 运维最小集 | 已关闭 | f7c5819 |

---

## 五、合入注意

1. **目标分支**：PR 指向将合入的主干（`main` / 集成分支），**不要**叠在仅含 robot-tunnel 的历史 tip 上强推。
2. **与 `feat/robot-gateway-integration`**：该分支已删除 biz-api 的 filestore 接线；合入顺序建议先 filestore 再 robot，或合并时手工保留 `registerFilestore` + robot 摘隧道两侧变更。
3. **迁移编号**：本计划优先就地修 `000044`；若主干已占用 000046+，增量迁移改号，不得改已发布 up 的校验和语义。

---

## 六、参考

- [filestore.md](../../design/filestore/filestore.md)
- [ADR-0020](../../adr/0020-filestore-domain-and-direct-upload.md)
- [tenant-data-lifecycle.md](../../design/tenant/tenant-data-lifecycle.md)
- `scripts/ci/check-filestore.sh`
- 对照体例：[robot-tunnel-process-split-plan.md](../../archive/robotgateway/robot-tunnel-process-split-plan.md)
