# 文件存储域（filestore）设计说明

> **状态**：M1 骨架已落地（`feat/filestore`）；生产闭环完善见 [filestore-remediation-plan.md](../../plans/filestore/filestore-remediation-plan.md)（FS-R01～FS-R08）
> **关联**：[ADR-0020](../../adr/0020-filestore-domain-and-direct-upload.md)（本域的架构决策）、[filestore-remediation-plan.md](../../plans/filestore/filestore-remediation-plan.md)（完善执行计划）、[storage-s3-oss.md](../storage/storage-s3-oss.md)（基础设施层：多云驱动选型）、[tenant-data-lifecycle.md](../tenant/tenant-data-lifecycle.md)（D-05 硬删除边界）、[data-inventory.md](../../reference/data-inventory.md)（PII 分类分级）、[API_STANDARDS.md](../../standards/api-standards.md)、[SECURITY_STANDARDS.md](../../standards/security-standards.md)、[AUDIT_STANDARDS.md](../../standards/audit-standards.md)
> **最后更新**：2026-11-29（FS-R05：口径统一；R01～R04 已关闭）
> **变更方式**：领域模型、状态机、键规范、权限码、审计动作、配置键或对外契约变更，须同步 `pkg/storage` 契约说明、迁移、`docs/audit/EVENTS.md`、`docs/iam/PERMISSIONS.md` 与本文，经安全 Review 后合入
> **目标读者**：后端 / 前端上传组件 / 平台装配 / 安全 Review / SRE

---

## 1. 定位与边界

本域回答四个问题，`pkg/storage` 一个都不回答：

| 问题 | 由谁回答 |
|---|---|
| 这个对象属于哪个租户、谁上传的 | **本域**（`file_object` 元数据） |
| 当前主体能不能读 / 删这个对象 | **本域**（归属校验 + `authz` 数据范围） |
| 这个租户还能存多少字节 | **本域**（预占 / 校正）+ 租户域 `tenant_quota`（上限） |
| 租户终止后桶里怎么清干净 | **本域**（ENT-15 `Boundary` 实现） |

| 问题 | 由谁回答 |
|---|---|
| 对象怎么写到 S3 / OSS / COS / OBS | `pkg/storage`（驱动层） |
| 多云切换、多桶装配、就绪探测 | `internal/platform/storage` |
| AK/SK 怎么保管 | 配置中心 `config_secret` 子域 |

### 1.1 非目标

- **不做**自建分布式文件系统、POSIX 语义、目录硬链接。
- **不做**运行时多云双写 / 自动 failover（`storage-s3-oss.md` §1.1 已定性，需另立 ADR）。
- **不做** CDN 与图片变体（缩略图 / 转码 / 多分辨率）。维持 `storage-s3-oss.md` §1.1 非目标，需要时**另立 ADR-0021**，本域不预留变体字段与键规则。
- **不做**富文本内联图片的 CDN 改造（前端 / CDN 议题，并入 ADR-0021 讨论）。
- **不做**在线协同编辑所需的块级存储（文档协同另立域）。
- **不把** `pkg/storage` 改成业务包——它是 L1 可复用库，业务语义只进 `internal/filestore`。

---

## 2. 分层与放置

```text
transport/{admin,biz,c,rest}   接入 / DTO / 路由 / 状态码映射
        │
        ▼
       app                     用例 / 事务 / 配额预占与校正 / 审计发射
        │
        ▼
     domain                    聚合 / 状态机 / 键规范 / 类型策略 / 端口
        ▲
        │ 实现
 infrastructure                MySQL 仓储 / pkg-storage 适配（前缀 + 复核）
        │
     platform                  配置 / 日志 / 指标 / 存储装配（由 cmd 注入）
```

### 2.1 目录结构

```text
internal/filestore/
├── domain/
│   ├── object.go          # FileObject 聚合、状态机、归属判定
│   ├── ticket.go          # UploadTicket（直传会话）
│   ├── key.go             # 对象键规范与构造
│   ├── policy.go          # 类型白名单、名称消毒、魔数表（纯逻辑）
│   ├── usage.go           # 租户用量口径与差额计算
│   ├── ports.go           # ObjectRepository / BlobStore / QuotaPort / UsageStore / ScannerPort / Clock
│   └── errors.go          # ErrNotFound / ErrConflict / ErrQuotaExceeded / ErrTypeRejected ...
├── app/
│   ├── upload_service.go  # CreateTicket / Complete / Abort
│   ├── download_service.go# OpenURL（归属 + 范围校验 + PresignGet）
│   ├── object_service.go  # Get / List / SoftDelete / Restore
│   ├── tenant_purge.go    # ENT-15 Boundary 实现
│   └── sweep_service.go   # 过期票据 / pending 超时 / 回收站过期 / 孤儿对象
├── config/
│   ├── config.go          # 本域配置
│   ├── defaults.go        # ApplyDefaults
│   └── validate.go        # Validate（启动期 fail-fast）
├── infrastructure/
│   ├── persistence/       # MySQL 仓储（强制 tenant_id 注入）
│   └── blob/              # pkg/storage.Store 适配（前缀 + HEAD 复核）
├── observability/metrics.go
└── transport/
    ├── admin/router.go
    ├── biz/router.go
    ├── c/router.go
    └── rest/{handler.go,dto.go,errors.go}
```

装配：`cmd/internal/filestoreruntime/runtime.go`，对齐 `auditruntime` / `notificationruntime` 的单一 `New(deps, cfg)` 形态；四进程按需注册（见 §9.2）。

> ⚠️ `internal/platform` **不得**出现 `File` / `Storage` 业务语义端口或函数字段——`check-layering.sh` 的 LAYER-09 / LAYER-09b 会拦截。平台层只做「打开 `StorageSet` 并注入 `deps.Storage`」，这一层已经存在。

> ⚠️ `transport` 不得 import `internal/platform`（LAYER-01）。权限中间件 `auth.PermissionMiddleware` 由 cmd 注入，与 `internal/audit/transport/admin` 同构。

---

## 3. 领域模型

### 3.1 `FileObject` 聚合

| 字段 | 类型 | 说明 |
|---|---|---|
| `FileID` | string(26) | 对外标识，ULID；**唯一对外暴露的 ID**，不暴露对象键 |
| `TenantID` | string | 归属租户；A 端平台级文件为 `platform` |
| `OwnerID` | string | 上传主体；用于 `authz` 的 `self` 范围判定 |
| `Bucket` | string | `storage.buckets` 的命名桶名，或 `default` |
| `ObjectKey` | string | 完整对象键（含租户前缀），仅内部使用 |
| `Filename` | string | 消毒后的原始文件名，**仅用于展示与下载头** |
| `ContentType` | string | 服务端判定后的 MIME（不采信客户端声明，见 §4.3） |
| `SizeBytes` | int64 | 实际字节数（`Stat` 结果，非客户端声明） |
| `SHA256` | string(64) | 内容摘要；M1 用于完整性校验，M6 用于秒传 |
| `Category` | string | 业务分类：`avatar` / `attachment` / `contract` / `receipt` / `export` |
| `Status` | string | 见 §3.2 |
| `RefCount` | int | 引用计数，M1 恒为 1（M6 秒传启用后 >1） |
| `ExpiresAt` | time | 回收站到期时间；`active` 状态为零值 |
| `CreatedAt` / `UpdatedAt` / `DeletedAt` | time | 全部 UTC，`DATETIME(3)` |

**不变量**

1. `FileID` 不可变、全局唯一、不可枚举（ULID 含随机位）。
2. `ObjectKey` 一旦写入不可变；「重命名」只改 `Filename`，不动键（否则要 `Copy` + `Delete`，M2 才具备）。
3. `SizeBytes` 只能由服务端 `Stat` 写入，永不采信客户端。
4. `TenantID` 与 `OwnerID` 不可变。
5. 状态迁移严格单调，见 §3.2。

### 3.2 状态机

```text
                    ┌──────────────┐
                    │   pending    │  complete 通过校验
   ticket 创建 ────►│  (已上传未登记)│──────────────┐
                    └──────┬───────┘              │
                           │ sweep 超时 / abort    ▼
                           │                 ┌──────────┐
                           ▼                 │  active  │◄──── restore
                    ┌──────────────┐         └────┬─────┘
                    │   expired    │              │ soft delete
                    └──────────────┘              ▼
                    （终态）                 ┌──────────┐
                                            │ deleted  │
   complete 时扫描拒绝 ──► ┌────────────┐    └────┬─────┘
                          │ quarantined │         │ 回收站到期
                          └──────┬─────┘         ▼
                             │    │        ┌──────────┐
                     扫描通过│    │扫描拒绝 │  purged  │（终态，物理已删）
                             ▼    ▼        └──────────┘
                        active  rejected
                                （终态）
```

| 状态 | 允许下载 | 计入配额 | 对外可见 | 说明 |
|---|---|---|---|---|
| `pending` | ❌ | ✅（预占） | ❌ | 票据已签，对象可能存在，元数据未登记 |
| `active` | ✅ | ✅ | ✅ | 唯一可下载状态 |
| `quarantined` | ❌ | ✅ | ❌ | M4 扫描中；M1～M3 不会出现 |
| `rejected` | ❌ | ❌ | ❌ | M4 扫描拒绝，对象已删 |
| `deleted` | ❌ | ✅（软删不删对象） | ✅（仅列回收站） | 回收站，对象仍在桶内 |
| `expired` | ❌ | ❌ | ❌ | 票据超时，对象尽力删除 |
| `purged` | ❌ | ❌ | ❌ | 物理已删，仅保留审计痕迹 |

**`quarantined` 对外不可见（决议 3）**：`Get` / `List` / `url` 三个端点对 `quarantined` 与 `rejected` 一律返回 `40400`，与「不存在」「不属于你」共用同一响应，不泄漏文件存在性与扫描状态。唯一例外是 A 端 `GET /admin/v1/files/storage/usage`：可返回该状态的**数量**统计，但不含任何 `file_id` / `filename`。理由：`quarantined` 是内部安全处理中的中间态，对外暴露会让客户端据此探测审核策略与扫描延迟。

**迁移规则**（domain 层强制，非法迁移返回 `ErrConflict`）：`pending→active|expired`、`active→deleted|quarantined`、`quarantined→active|rejected`、`deleted→active|purged`。终态 `rejected` / `expired` / `purged` 不可再迁移。

### 3.3 `UploadTicket`

| 字段 | 说明 |
|---|---|
| `TicketID` | ULID；单次直传会话标识 |
| `TenantID` / `OwnerID` | 归属 |
| `Bucket` / `ObjectKey` / `Category` / `ContentType` | 预生成的写入目标 |
| `DeclaredSize` | 客户端声明大小；配额预占依据；决定 `Mode` |
| `DeclaredFilename` | 客户端声明文件名；消毒后写入 `file_object` |
| `Mode` | `single`（≤ `single_put_max_bytes`）/ `multipart`（大文件）；决定 `complete` 是否需 `CompleteMultipart` |
| `UploadID` | 仅 `multipart`；`CreateMultipart` 返回的会话 ID |
| `Status` | `pending` / `completed` / `expired` / `aborted` |
| `ExpiresAt` | 票据过期时间（`filestore.ticket_ttl`；`multipart` 用 `filestore.multipart_ttl`） |

票据与对象**分表**：票据是短生命周期（分钟级）、高频写入、可被 sweep 批量清理的临时数据；对象是长生命周期、需索引的业务数据。合表会让 `file_object` 承担大量无意义的历史行。

---

## 4. 键规范与内容策略

### 4.1 对象键

```text
{env}/{category}/{tenant_id}/{yyyy}/{mm}/{file_id}.{ext}
```

示例：`prod/contract/t_01HQ.../2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB8.pdf`

| 段 | 来源 | 约束 |
|---|---|---|
| `env` | `storage.key_prefix`（已有配置） | 由 `WithPrefix` 统一注入，本域不重复拼接 |
| `category` | 请求参数，白名单枚举 | 见 §4.4 |
| `tenant_id` | **服务端从 Principal 取**，绝不采信请求体 | 杜绝跨租户写入 |
| `yyyy/mm` | 服务端时钟 | 便于按天做生命周期与容量分析 |
| `file_id` | 服务端生成 ULID | 不可枚举、天然去重 |
| `ext` | 从消毒后的文件名取，白名单内 | 小写；无扩展名时省略 |

**全部经 `storage.Join` / `storage.ValidateKey` 校验**，禁止客户端提供任何键片段。这直接复用既有能力：

```go
key, err := storage.Join(category, tenantID, year, month, fileID+"."+ext)
```

### 4.2 为什么不用客户端文件名做键

客户端文件名可含 `/`、`..`、控制字符、超长 Unicode、重复值。用 `file_id` 做键、文件名只存元数据，可以：

- 完全不依赖客户端输入的合法性（`ValidateKey` 只是最后一道兜底）；
- 同秒并发上传同名文件不会互相覆盖；
- 重命名不触发对象复制。

### 4.3 内容类型判定顺序

1. 响应头 `Content-Type` 由服务端从**扩展名映射表**取，不采信客户端声明的 MIME；
2. `complete` 阶段读对象前 N 字节做**魔数校验**（M4 完整实现；M1 只校验扩展名与 MIME 白名单一致性）；
3. 不匹配 → `rejected` + 删除对象 + `40000`。

SVG 一律拒绝（可携带脚本）。这与前端 `frontend/packages/utils/src/helpers/upload.ts` 的 `allowSvg` 默认 `false` 保持一致——前端已默认禁，服务端必须同样禁，不能依赖前端。

### 4.4 分类与限额

| Category | 典型用途 | 默认单文件上限 | 允许扩展名 |
|---|---|---|---|
| `avatar` | 头像、图标 | 2 MiB | `.png` `.jpg` `.jpeg` `.webp` |
| `attachment` | 业务附件 | 32 MiB | 默认白名单（见 `upload.ts` 的 `DEFAULT_UPLOAD_EXTENSIONS`） |
| `contract` | 合同、协议 | 64 MiB | `.pdf` `.doc` `.docx` |
| `receipt` | 票据、凭证 | 16 MiB | `.pdf` `.png` `.jpg` `.jpeg` |
| `export` | 导出产物（写侧仅系统） | 1 GiB | `.csv` `.xlsx` `.zip` |

> 单文件上限取 `min(category 上限, filestore.max_file_bytes)`；`max_file_bytes` 是全局硬上限，默认 **1 GiB（`1073741824`）**（决议 1）。`export` 类别与全局上限对齐，其余类别按业务场景收紧。

### 4.5 传输路径选择

上限 1 GiB 意味着必须区分两条上传路径。切换阈值是 `filestore.single_put_max_bytes`（默认 **16 MiB**）：

| 声明大小 | 路径 | 服务端返回 | 硬限手段 |
|---|---|---|---|
| ≤ `single_put_max_bytes` | 单次 POST Policy | `mode=single`，`form.url` + `form.fields` | Policy `content-length-range` |
| > `single_put_max_bytes` 且 ≤ `max_file_bytes` | 分片直传 | `mode=multipart`，`upload_id` + 每片 `part_url` | 每片 Policy + 片数上限 + `complete` 后 `Stat` 复核 |

**不使用 `PresignPut` 做上传**。`PresignPut`（S3 `PutObject` 预签名）无法在签名中约束 `content-length`，客户端可传任意大小，只有事后 `Stat` 才发现——1 GiB 上限下一次超限就是 1 GiB 流量与配额窗口的浪费。S3 POST Policy 的 `content-length-range` 是**传输前**的硬限，因此本域上传一律走 POST Policy（`pkg/storage.PostPolicySigner`，见 ADR-0020 决策 10）。`PresignPut` 仍保留在 `pkg/storage` 中供其他场景使用，但本域不调用。

> `local` 与 `memory` 驱动**不实现** `PostPolicySigner`（方法缺失，而非返回 `ErrUnsupported`——后者会让 `AsPostPolicy` 探测成功，调用方误以为支持）。因此本地开发只能传 `single_put_max_bytes` 以下的文件，且**无法走分片路径**。这一限制必须写入 `local-development.md`，避免开发者在本地误判「大文件上传功能坏了」。
>
> **驱动实现现状（已实测）**：只有 `s3` / `minio` 能用 `aws-sdk-go-v2` 的 `PresignedPostRequest`。`oss` / `cos` / `obs` 的 Go SDK 均无 POST Policy API，需在各自包内自建 policy 签名（纯 HMAC 计算，不依赖 SDK）。见 ADR-0020 决策 10。

---

## 5. 核心流程

### 5.1 两阶段直传

```text
① POST /{ch}/v1/files/tickets
   ├─ 鉴权 → Principal（tenant / owner）
   ├─ 校验 category、扩展名、声明大小 ≤ 上限
   ├─ 按 declared_size 选 mode（single / multipart，见 §4.5）
   ├─ 配额预占（tenant_usage.used_bytes += declared_size，超限 42900）
   ├─ 生成 file_id / object_key
   ├─ single   → SignPostPolicy(key, {ContentType, MinBytes: declared, MaxBytes: 上限})
   ├─ multipart→ CreateMultipart(key) + 逐片 PresignUploadPart
   └─ 落 ticket(pending, expires_at, mode) → 返回上传物料
② 客户端直传（私有桶，流量不过后端）
   ├─ single   ：POST multipart/form-data → form.url，字段取 form.fields
   └─ multipart：PUT 每片 → part_urls[i]
③ POST /{ch}/v1/files/tickets/{id}/complete
   ├─ 校验 ticket 归属与状态（pending / 未过期），否则 40400 / 40900
   ├─ multipart：ListParts → 校验片数/片大小/总大小 → 不通过则 AbortMultipart + 40000
   ├─ multipart：CompleteMultipart(parts) → 得到最终对象
   ├─ Stat(key) → 不存在则 40900 并释放预占
   ├─ 复核：实际 size ≤ 上限；ContentType 匹配；魔数与扩展名一致
   ├─ 计算 SHA256（流式读一次），写 file_object(active)
   ├─ 配额校正（actual - declared 差额）
   ├─ ticket → completed
   └─ 审计 file.upload → 201 + FileDTO
```

**为什么 `complete` 需要 `Stat` 而不是直接信任 `ticket`**：POST Policy 的 `content-length-range` 约束的是「客户端提交的 `Content-Length`」，恶意客户端可以伪造该字段或绕过表单直接 `PUT`；分片路径下 `PresignUploadPart` 同样无法约束单片大小。`Stat` 是唯一可靠的事实来源，Policy 只是把「绝大多数误传」挡在传输前。

**分片的三步顺序不可调换**：`ListParts 校验 → CompleteMultipart → Stat`。若先合并再校验，超限对象会短暂可寻址；先校验可让对象**从未成型**——不通过直接 `AbortMultipart`，只损失带宽，不产生对象、不占桶空间、不推进配额。

**`complete` 的幂等性**：`ticket.status` 已是 `completed` 时返回已登记对象（`200`，而非重复登记），前端重试安全。这是 C 端必须的行为（API-11 要求 C 端写操作带 `Idempotency-Key`，但幂等键在传输层，业务层的幂等仍要自己做）。

**分片的中断**：客户端可调 `DELETE /{ch}/v1/files/tickets/{id}`（`abort`）主动放弃，服务端 `AbortMultipart` 并释放预占；未调用的由 sweep 在 `filestore.multipart_ttl`（默认 24h）后清理。桶级 `storage.lifecycle.abort_incomplete_multipart_days` 作为最后兜底。

### 5.1.1 票据响应结构

`POST /{ch}/v1/files/tickets` 的响应按 `mode` 分支，两者共用 `ticket_id` / `file_id` / `expires_at`：

```yaml
# mode=single
ticket_id: 01J8ZK...
file_id:   01J8ZK...
mode:      single
expires_at: 2026-11-29T11:15:00Z
form:
  url:    https://bucket.oss-cn-hangzhou.aliyuncs.com
  fields:            # 原样塞进 FormData，不解析、不重排
    key:                     "prod/contract/t_01HQ.../2026/11/01J8ZK....pdf"
    policy:                  "<base64>"
    x-amz-signature:         "<hex>"
    x-amz-credential:        "<...>"
    x-amz-algorithm:         "AWS4-HMAC-SHA256"
    x-amz-date:              "20261129T110000Z"
    Content-Type:            "application/pdf"
    success_action_status:   "201"
  # content-length-range 已编码在 policy 中，不单独出现

# mode=multipart
ticket_id:  01J8ZK...
file_id:    01J8ZK...
mode:       multipart
upload_id:  "2~abc..."
expires_at: 2026-11-30T11:00:00Z
part_size:  8388608
part_count: 128
part_urls:  ["https://...&partNumber=1", "https://...&partNumber=2", ...]
parts:      # complete 时回传
  required_headers: { "Content-Type": "application/octet-stream" }
```

约束：

- `form.fields` 的值可能含 `+` / `/` / `=`（base64）与大小写敏感的键名（`Content-Type`），**前端不得改写键名或再做 URL 编码**；直接 `new FormData()` + `append` 即可。
- `part_urls` 一次性下发全部分片地址，避免 128 次往返；URL 数量与 `part_count` 严格相等，索引从 1 开始（S3 语义）。
- `complete` 的请求体：`single` 为空；`multipart` 需回传 `parts: [{part_number, etag}]`，`etag` 由客户端从每片上传响应头 `ETag` 读取。
- `part_size` 与实际最后一片不同（最后一片可小于 `part_size`），前端按 `part_size` 切片、最后一片自然截断。

### 5.2 下载

```text
GET /{ch}/v1/files/{file_id}/url
  ├─ 鉴权 → Principal
  ├─ 读 file_object，校验：tenant 匹配 + owner/数据范围（authz.Snapshot.ScopeFor("file")）
  ├─ 状态必须是 active
  ├─ PresignGet(key, download_ttl)
  └─ 审计 file.download → 200 {url, expires_at, filename, content_type, size_bytes}
```

**越权统一 40400**：不区分「不存在」与「不属于你」，否则持有 `storage:object:read` 的账号可以枚举他人文件是否存在（与 `internal/audit/app/export_job.go` 的 `Get` 采用同一策略）。

**不返回永久 URL**：所有 URL 最长 `filestore.download_ttl`（默认 5m）。前端缓存 URL 时必须同时读 `expires_at`。

### 5.3 删除与回收站

```text
DELETE /{ch}/v1/files/{file_id}    → status=deleted, expires_at=now+trash_retention_days, 204
POST   /{ch}/v1/files/{file_id}/restore → status=active, expires_at=zero, 204
```

- 软删**不删对象**，也不释放配额——文件仍在桶里占空间，释放配额会让「删了还能恢复」与「配额已退」同时成立，账对不上。
- 配额只在 `purged` / `rejected` / `expired` 时释放。

### 5.4 Sweep（worker 唯一宿主）

| 任务 | 判据 | 动作 |
|---|---|---|
| 票据过期 | `status=pending AND expires_at < now` | 尝试 `Delete` 对象（不存在则忽略）→ `expired` → 释放预占 |
| 待登记超时 | 同票据过期，但对象已存在 | 同上；日志记 `orphan_recovered` |
| 回收站过期 | `status=deleted AND expires_at < now` | `Delete` 对象 → `purged` → 释放配额 |
| 中断分片清理 | `status=pending AND mode=multipart AND expires_at < now` | `AbortMultipart` → `expired` → 释放预占 |

扫描必须**分批 + 限速**（默认 200 条/批），避免一次大扫描打满对象存储 QPS。`sweep` 只在 `cmd/worker` 注册，API 进程不注册（与审计保留、审计导出同宿主，避免多副本重复删除）。

---

## 6. 配额

### 6.1 口径

| 项 | 值 |
|---|---|
| 资源键 | `storage.bytes` |
| 单位 | 字节 |
| 不限 | `-1`（`domain.QuotaUnlimited`） |
| 上限来源 | `tenant_quota`（由套餐物化，A 端可调） |
| 用量来源 | `file_tenant_usage.used_bytes`（**不**加在 `tenant_quota` 上） |
| 超限错误 | `apperr.TooManyRequests("storage quota exhausted")` → `42900` |

> **口径统一（已随 ADR-0020 决议 3 定稿）**：存储类配额资源键一律 `storage.bytes`。`internal/tenant/domain/quota.go` 的注释已改为 `storage.bytes`，`api/openapi/schemas/admin/tenant.yaml` 的示例已同步，`quota_plan_test.go` 的示例值已替换。
>
> **历史迁移不改写**：`migrations/000011_create_tenant_member_quota.up.sql` 的列注释里仍有 `storage.mb` 字样。该 `up` 已参与 checksum，重写会导致 `ErrChecksumMismatch`（见 `docs/guides/migration-guide.md`），因此**保留原样**——它只是注释示例，不影响键的实际取值；新键 `storage.bytes` 由本域写入 `tenant_quota`。同类历史注释无需为对齐口径而修改。

### 6.2 三步语义

```text
预占（ticket）   used_bytes += declared_size      超限 → 42900，不签票据
校正（complete） used_bytes += (actual - declared)  可为负；不低于 0
释放（purge）    used_bytes -= size_bytes
```

**并发安全**：`file_tenant_usage` 的更新用单条原子 SQL，不使用「读-改-写」：

```sql
INSERT INTO file_tenant_usage (tenant_id, used_bytes, updated_at)
VALUES (?, ?, ?)
ON DUPLICATE KEY UPDATE used_bytes = used_bytes + VALUES(used_bytes), updated_at = VALUES(updated_at);
```

预占的超限判定必须在**同一事务内**「累加后回读」，否则多副本并发签票据会集体穿透限额：

```sql
START TRANSACTION;
INSERT ... ON DUPLICATE KEY UPDATE used_bytes = used_bytes + ?;
SELECT used_bytes INTO @used FROM file_tenant_usage WHERE tenant_id = ? FOR UPDATE;
-- @used > limit → ROLLBACK 并返回 42900
COMMIT;
```

> 与 `internal/tenant/app/quota_enforcer.go` 的关系：`QuotaEnforcer` 负责**读取上限**（含 30s 缓存与「行缺失 → 默认值 → 不限」的回退链），本域负责**推进用量**。用量推进是事务性的，不能走 `QuotaEnforcer` 的 fail-open 路径——否则 Redis / 缓存故障会变成配额失效。

### 6.3 恢复与对账

`used_bytes` 是派生数据，允许与真实值偏离（崩溃、重复释放）。提供：

- 管理端点 `GET /admin/v1/files/storage/usage`：按租户返回 `used_bytes`（**直接读用量表**，不实时 `List` 桶，避免管理页打爆对象存储）；
- 运维脚本 `scripts/ops/filestore-reconcile.sh`：按租户前缀 `List` 桶求和，与 `used_bytes` 对比并输出差异报告（只读，不自动修正）；
- 差异修正需人工确认后执行 `UPDATE`，并写 `file.usage_reconciled` 审计。

---

## 7. API 契约

### 7.1 端点

| 端点 | 权限 | 说明 |
|---|---|---|
| `POST /{ch}/v1/files/tickets` | `storage:object:write` | 申请直传票据；C 端须 `Idempotency-Key` |
| `POST /{ch}/v1/files/tickets/{id}/complete` | `storage:object:write` | 确认上传（幂等） |
| `DELETE /{ch}/v1/files/tickets/{id}` | `storage:object:write` | 放弃上传，释放预占，204 |
| `GET /{ch}/v1/files` | `storage:object:read` | 分页列表；`page_size ≤ 100`；可按 `category` / `status` / `keyword` 过滤 |
| `GET /{ch}/v1/files/{id}` | `storage:object:read` | 元数据 |
| `GET /{ch}/v1/files/{id}/url` | `storage:object:read` | 短 TTL 下载地址 |
| `DELETE /{ch}/v1/files/{id}` | `storage:object:delete` | 软删，204 |
| `POST /{ch}/v1/files/{id}/restore` | `storage:object:delete` | 回收站恢复，204 |
| `GET /admin/v1/files/storage/usage` | `storage:quota:read` | 容量与配额报表（A 端） |

> **不新增**存储配额调整端点。复用 `PUT /admin/v1/tenants/{id}/quotas/{resource}`（已存在，支持任意 resource 键，审计 `tenant.quota_change` 已登记）。同一语义两条契约会造成客户端分裂。

### 7.2 契约文件

- `api/openapi/paths/{admin,biz,c}/files.yaml`（path item）
- `api/openapi/schemas/{admin,biz,c}/files.yaml`（模型）
- 入口 `{admin,biz,c}.yaml` 只加 `$ref`（API-01）

**分端裁剪**（API-10）：

| 端 | 差异 |
|---|---|
| A | 可含 `owner_id` / `tenant_id`；`usage` 端点仅 A 端 |
| B | `tenant_id` 由 Principal 决定，请求体不得含；跨商户查询按 `authz` 范围强制 |
| C | 字段最小化：不返回 `owner_id` / `tenant_id` / `bucket` / `object_key`；仅本人文件 |

### 7.3 错误码映射

| 场景 | 业务码 | HTTP |
|---|---|---|
| 参数非法 / 类型不允许 / 超单文件上限 | `40000` | 400 |
| 未认证 | `40100` | 401 |
| 权限点缺失 | `40300` | 403 |
| 文件不存在 / 越权 / 非 `active` | `40400` | 404 |
| 票据已用 / 对象尚未上传 / 状态迁移非法 | `40900` | 409 |
| 租户存储配额耗尽 | `42900` | 429 |
| 对象存储不可用 | `50300` | 503 |
| 其它内部错误 | `50000` | 500 |

`pkg/storage` 的 `ErrNotFound` / `ErrTooLarge` / `ErrUnsupported` 必须在本域 `infrastructure/blob` 适配层**转换**为本域错误，不得泄漏到 transport——否则客户端会看到 `storage: not found` 这类基础设施措辞。

---

## 8. 安全

### 8.1 权限码（新增，不复用 `file:*`）

| 码 | channel | data_bearing | 说明 |
|---|---|---|---|
| `storage:object:read` | both | 是 | 读取元数据与签发下载地址 |
| `storage:object:write` | both | 是 | 创建票据、确认上传、放弃上传 |
| `storage:object:delete` | both | 是 | 软删与恢复 |
| `storage:quota:read` | admin | 否 | 查看容量报表 |
| `storage:quota:write` | admin | 否 | 调整配额（复用租户端点时校验此码） |

`file:read` / `file:write` 保持 `Deprecated`，不复用、不新授（见 `docs/iam/PERMISSIONS.md`）。

**四处同步**（缺一处 CI 即红）：`internal/iam/perm.go`、`internal/iam/catalog/catalog.go`、`docs/iam/PERMISSIONS.md`、迁移种子。

### 8.2 越权防护三层

1. **传输层**：权限中间件（`storage:object:*`）；
2. **用例层**：`tenant_id` 从 Principal 取，与 `file_object.tenant_id` 比对；`authz.Snapshot.ScopeFor("file")` 判定 `all` / `merchant` / `self`；
3. **仓储层**：所有 SQL 强制 `WHERE tenant_id = ?`，空租户值 fail closed（对齐 ENT-12 的 `ScopeWhere` 做法）。

三层缺一不可：只做第一层，拿到权限就能跨租户；只做第三层，`self` 范围无法表达。

### 8.3 数据面防护

| 风险 | 措施 |
|---|---|
| 传超大文件刷爆配额 | POST Policy `content-length-range` 传输前硬限 + 声明期预占 + `complete` 复核 |
| 传可执行内容（SVG / HTML） | 扩展名 + MIME 双白名单，SVG 拒绝 |
| 内容与声明不符 | 魔数校验（M4）；`Content-Type` 由服务端定 |
| 下载时浏览器渲染 HTML | `Content-Disposition: attachment` + 服务端固定 `Content-Type` |
| 键穿越 | 客户端的键片段一律不用；`storage.ValidateKey` 兜底 |
| URL 泄漏长期可用 | 短 TTL，不复用 |
| 列举他人文件 | 越权统一 40400 |

### 8.4 PII 与日志

按 `data-inventory.md` 分级，`file_object` 只存**元数据**，但文件名本身可能含 PII（如「张三身份证.jpg」）：

| 数据 | 处理 |
|---|---|
| `filename` | 落库（业务需要展示），但**不进日志**、不进指标标签、不进审计 `attrs` |
| `object_key` | 含 `file_id`，不含文件名，可进日志（低敏） |
| 文件内容 | 永不进日志 |
| `sha256` | 可进审计（用于对账） |
| `presign URL` | 含签名，禁止进日志与审计（SEC-05） |

审计事件里用 `file_id` 与 `category`，不用 `filename`。

---

## 9. 配置与装配

### 9.1 配置键（进配置中心 `platform` 命名空间）

| 键 | 类型 | 默认 | 可热更 | 说明 |
|---|---|---|---|---|
| `filestore.enabled` | bool | `false` | 否 | 未启用时不注册 `files` 路由（404，不是 503） |
| `filestore.bucket` | string | `""`（用 `default`） | 否 | 命名桶名，须存在于 `storage.buckets` |
| `filestore.max_file_bytes` | int | `1073741824` | 是 | 全局单文件硬上限（1 GiB，决议 1） |
| `filestore.single_put_max_bytes` | int | `16777216` | 是 | 单次 POST Policy 上限（16 MiB）；超过走分片 |
| `filestore.multipart_ttl` | duration | `24h` | 是 | 分片会话租约；超时 `AbortMultipart` |
| `filestore.part_size_bytes` | int | `8388608` | 是 | 分片大小（8 MiB）；须 ≥ 5 MiB |
| `filestore.ticket_ttl` | duration | `15m` | 是 | 上传票据与 POST Policy 有效期 |
| `filestore.download_ttl` | duration | `5m` | 是 | `PresignGet` TTL |
| `filestore.trash_retention_days` | int | `30` | 是 | 回收站保留天数 |
| `filestore.quota_enforced` | bool | `true` | 是 | `false` 时只统计不拒绝（灰度 / 排障用） |
| `filestore.sweep.batch_size` | int | `200` | 是 | sweep 单批上限 |
| `filestore.sweep.interval` | duration | `10m` | 是 | sweep 间隔 |
| `filestore.allowed_categories` | json | `["avatar","attachment","contract","receipt","export"]` | 是 | 开启的类别 |

**校验规则**（`config/validate.go`）：

- `ticket_ttl` ∈ [1m, 1h]；`download_ttl` ∈ [1m, 1h]；`multipart_ttl` ∈ [1h, 7d]；
- `trash_retention_days` ∈ [0, 365]；`0` 表示删除即 `purged`（不留回收站）；
- `max_file_bytes` ≤ `storage.max_object_bytes`（后者是驱动层硬限，超了也没用）；
- `part_size_bytes` ≥ 5 MiB（S3 硬约束）且 `max_file_bytes / part_size_bytes` ≤ 10000；
- `single_put_max_bytes` ≤ `max_file_bytes`；设为 `0` 表示禁用单次路径（全部走分片）；
- `enabled=true` 时 `bucket` 必须能在 `storage.buckets` 或 default 中找到——**装配期校验，缺则 fail-fast**（ADR-0018 的 fail-closed 原则）；
- `enabled=true` 且 `max_file_bytes > single_put_max_bytes` 时，所选驱动必须实现 `PostPolicySigner` 与 `PartPresigner`，否则**装配失败**（不允许「配了 1 GiB 但驱动不支持」的静默降级）。

> 键名用 `filestore.*` 而不是 `storage.*`：`storage.*` 已被基础设施层占用（`storage.driver` / `storage.s3.*` / `storage.buckets.*`），混用会让「哪个键控制业务、哪个控制连接」变得不可判定。

### 9.2 进程装配

| 进程 | 装配 | 理由 |
|---|---|---|
| `admin-api` | 全部路由 + sweep 不注册 | A 端管理面 |
| `biz-api` | 业务路由 + usage 不注册 | B 端 |
| `c-api` | 业务路由（字段最小化） | C 端 |
| `worker` | 仅 `StartSweeper` | 与审计保留 / 导出同宿主，避免多副本重复清理 |
| `config-api` | 不装配 | 无文件业务 |

`filestoreruntime.New(deps, cfg)` 返回 `*Runtime{Handler, Sweeper}`；`Handler == nil` 表示未启用（`filestore.enabled=false`），路由不注册（返回 404 而非 503——未启用不存在的功能不是「临时不可用」）。

> 与审计导出的差异：审计导出在未启用时仍注册路由并返回 503（「配置关了」与「路径写错」要可区分）。文件域是**整个域**未启用，语义不同，按 404 处理。

---

## 10. 审计

新增动作（`internal/shared/audit/actions.go` + `docs/audit/EVENTS.md` 双向对账，`check-audit.sh` 强制）：

| action | 端 | 说明 | 保留 |
|---|---|---|---|
| `file.upload` | A/B/C | 上传完成；`attrs.category` / `attrs.file_id` / `attrs.size_bytes` / `attrs.content_type`；**不含 filename** | 365d |
| `file.download` | A/B/C | 签发下载地址；`attrs.file_id` / `attrs.category` | 365d |
| `file.delete` | A/B/C | 软删；`attrs.file_id` | 365d |
| `file.restore` | A/B/C | 回收站恢复；`attrs.file_id` | 365d |
| `file.purge` | system | 物理删除（sweep 或租户处置）；`attrs.file_id` / `attrs.reason=sweep\|tenant_purge` | 365d |
| `file.upload_rejected` | A/B/C | 类型 / 大小 / 魔数校验拒绝；`attrs.reason=type\|size\|magic`，**不记 filename** | 365d |
| `file.upload_aborted` | A/B/C | 客户端主动放弃票据；`attrs.mode=single\|multipart` | 365d |
| `file.quota_rejected` | A/B/C | 配额耗尽拒绝；`attrs.declared_size` / `attrs.used_bytes` | 365d |
| `file.scan_result` | system | M4 扫描结果；`attrs.result=clean\|infected` | 365d |
| `file.usage_reconciled` | A | 用量对账修正；`attrs.before` / `attrs.after` | 365d |

审计发射遵循 AUD-03：**关键动作（上传 / 删除）审计失败即返回错误**，不静默吞掉。下载审计失败可以返回错误但 URL 已签发——因此**先审计后签 URL**，顺序不能反。

---

## 11. 数据模型与迁移

### 11.1 `file_object`

```sql
CREATE TABLE IF NOT EXISTS file_object (
    id           BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    file_id      VARCHAR(32)   NOT NULL COMMENT '对外文件标识（ULID），不可枚举',
    tenant_id    VARCHAR(64)   NOT NULL COMMENT '归属租户；A 端平台级为 platform',
    owner_id     VARCHAR(64)   NOT NULL COMMENT '上传主体标识',
    bucket       VARCHAR(64)   NOT NULL COMMENT '命名桶名或 default',
    object_key   VARCHAR(1024) NOT NULL COMMENT '对象键（含租户前缀），仅内部使用',
    filename     VARCHAR(255)  NOT NULL COMMENT '消毒后的原始文件名，仅展示',
    content_type VARCHAR(128)  NOT NULL COMMENT '服务端判定后的 MIME',
    size_bytes   BIGINT        NOT NULL COMMENT '实际字节数（Stat 结果）',
    sha256       CHAR(64)      NOT NULL COMMENT '内容摘要小写十六进制',
    category     VARCHAR(32)   NOT NULL COMMENT 'avatar/attachment/contract/receipt/export',
    status       VARCHAR(16)   NOT NULL COMMENT 'pending/active/quarantined/rejected/deleted/purged/expired',
    ref_count    INT           NOT NULL DEFAULT 1 COMMENT '引用计数；M1 恒为 1',
    expires_at   DATETIME(3)   NULL     COMMENT '回收站 / 票据到期时间；active 为 NULL',
    deleted_at   DATETIME(3)   NULL     COMMENT '软删时间',
    created_at   DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at   DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_file_object_file_id (file_id),
    UNIQUE KEY uk_file_object_key (bucket, object_key),
    KEY idx_file_object_tenant (tenant_id, category, status, created_at),
    KEY idx_file_object_owner (tenant_id, owner_id, created_at),
    KEY idx_file_object_sweep (status, expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='文件对象元数据（不含正文）';
```

`object_key` 用 `VARCHAR(1024)` 而非 `TEXT`：`pkg/storage.MaxKeyLength = 1024`，与列宽严格对齐；`utf8mb4` 下 1024 字符索引会超 3072 字节限制，因此 `uk_file_object_key` 只在 `(bucket, object_key)` 上建立——若实测超限，退化为 `object_key` 的 `VARCHAR(768)` + 应用层校验（迁移前需实测，见 §11.4）。

### 11.2 `file_upload_ticket`

```sql
CREATE TABLE IF NOT EXISTS file_upload_ticket (
    id              BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    ticket_id       VARCHAR(32)   NOT NULL COMMENT '票据标识（ULID）',
    file_id         VARCHAR(32)   NOT NULL COMMENT '预生成对象标识；complete 写入 file_object.file_id',
    tenant_id       VARCHAR(64)   NOT NULL,
    owner_id        VARCHAR(64)   NOT NULL,
    bucket          VARCHAR(64)   NOT NULL,
    object_key      VARCHAR(1024) NOT NULL,
    filename        VARCHAR(255)  NOT NULL COMMENT '消毒后文件名',
    content_type    VARCHAR(128)  NOT NULL,
    category        VARCHAR(32)   NOT NULL,
    declared_size   BIGINT        NOT NULL COMMENT '客户端声明大小，配额预占依据',
    mode            VARCHAR(16)   NOT NULL DEFAULT 'single' COMMENT 'single/multipart',
    upload_id       VARCHAR(256)  NULL     COMMENT '仅 multipart：S3 分片会话 ID',
    part_count      INT           NULL     COMMENT '仅 multipart：预分配分片数',
    status          VARCHAR(16)   NOT NULL COMMENT 'pending/completed/expired/aborted',
    expires_at      DATETIME(3)   NOT NULL COMMENT '票据过期时间',
    created_at      DATETIME(3)   NOT NULL,
    updated_at      DATETIME(3)   NOT NULL,
    PRIMARY KEY (id),
    UNIQUE KEY uk_file_ticket_id (ticket_id),
    KEY idx_file_ticket_file_id (file_id),
    KEY idx_file_ticket_sweep (status, expires_at),
    KEY idx_file_ticket_multipart (status, mode, expires_at),
    KEY idx_file_ticket_tenant (tenant_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='直传票据，短生命周期，由 sweep 清理';
```

### 11.3 `file_tenant_usage`

```sql
CREATE TABLE IF NOT EXISTS file_tenant_usage (
    tenant_id  VARCHAR(64) NOT NULL COMMENT '租户标识',
    used_bytes BIGINT      NOT NULL DEFAULT 0 COMMENT '已占用字节（预占 + 实际，可为 0）',
    file_count BIGINT      NOT NULL DEFAULT 0 COMMENT '对象计数，仅用于报表',
    updated_at DATETIME(3) NOT NULL,
    PRIMARY KEY (tenant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='租户存储用量；上限在 tenant_quota，本表只记用量';
```

**为什么单独建表**：`tenant_quota` 的语义是「只定义上限」（`internal/tenant/domain/quota.go` 注释明确「领域层不做用量统计」）。把 `used` 加到配额表会让「上限」与「用量」两个不同生命周期的数据共表——上限变更走审批与审计，用量每次上传都变，混在一起会让审计与缓存都失效。

### 11.4 迁移与门禁

- 迁移编号：`000044_create_filestore.up.sql` / `.down.sql`（成对，`check-migrations.sh` 强制）。`000043` 已被 `000043_seed_robotgateway_permissions` 占用，本域顺延。若落地时编号再次被抢占，以当时 `migrations/` 的最大编号 +1 为准，**不得复用已存在编号**。
- `down` 必须可逆：三张表本域独占，`DROP TABLE` 即可，不涉及跨域外键。
- **expand-only**：不得在建表迁移里同时改 `tenant_quota` 的键名——`storage.bytes` 的口径同步放在独立迁移或随套餐物化一起，且需 `down` 可回滚。
- 三张表均带 `tenant_id`（`file_upload_ticket` / `file_tenant_usage` 亦有），符合 §5.1「租户是唯一隔离边界」。
- `uk_file_object_key` 的索引长度需在 M1 用真实 MySQL 8.0 验证（1024 字符 utf8mb4 = 4096 字节，超 InnoDB 3072 字节单列上限）。**预判会失败**，因此 M1 落地时应改为：

```sql
object_key VARCHAR(768) NOT NULL,   -- 768*4 = 3072，恰好触顶但合规
```

或对 `object_key` 只建普通索引。这一条必须在 M1 实测确认，不得凭推断写死。

---

## 12. 租户终止级联（D-05）

`internal/filestore/app/tenant_purge.go` 实现 `tenant/app.Boundary`：

```go
func (b *Boundary) Name() string { return "file_object" }

func (b *Boundary) Purge(ctx context.Context, tenantID string, batchSize int) (int64, error) {
    // 1) 分页 List(status != purged) —— 每批 batchSize
    // 2) 逐个 blobs.Delete(bucket, object_key)；失败只记 Warn，不中断
    // 3) 本批全部处理后，置 purged / 删行
    // 4) 返回本次删除行数（tenant.data_purge 的 attrs.rows_deleted 组成项）
}
```

**顺序铁律**：先删对象、后删元数据。反序会在对象存储留下无法追踪的孤儿（没有行知道键是什么），且无法在重跑时恢复。

**幂等**：重跑只处理 `status != purged` 的行；已 `purged` 的行不再尝试删除对象。

**登记要求**：
- `docs/design/tenant/tenant-data-lifecycle.md` §各域边界表新增「文件存储」行；
- `docs/reference/data-inventory.md` 登记 `file_object` / `file_upload_ticket` / `file_tenant_usage` 的数据分类与保留期；
- `cmd/internal/tenantruntime` 装配该 Boundary（与 IAM / identity 并列）。

---

## 13. 可观测性

### 13.1 指标

| 指标 | 类型 | 标签 | 说明 |
|---|---|---|---|
| `filestore_upload_total` | counter | `result`(ok/rejected/error), `category` | 确认上传结果 |
| `filestore_upload_bytes_total` | counter | `category` | 实际写入字节 |
| `filestore_presign_total` | counter | `op`(policy_put/part_put/get), `result` | 签名次数与失败 |
| `filestore_multipart_total` | counter | `result`(created/completed/aborted), `category` | 分片会话生命周期 |
| `filestore_download_total` | counter | `result` | 下载地址签发 |
| `filestore_quota_rejected_total` | counter | — | 配额拒绝次数（**不打 tenant 标签**，避免基数爆炸） |
| `filestore_sweep_deleted_total` | counter | `reason`(ticket_expired/trash_expired/multipart_expired) | sweep 清理量 |
| `filestore_pending_tickets` | gauge | — | 待完成票据数（堆积即不健康） |
| `filestore_scan_total` | counter | `result`(clean/infected/error) | M4 启用后 |
| `filestore_usage_bytes` | gauge | — | 全平台用量（成本参考） |

> 标签纪律（OBS-05）：**禁止**把 `tenant_id` / `file_id` / `filename` 作为指标标签。租户维度报表走 admin 端点查库，不走指标。

### 13.2 告警

| 告警 | 条件 | 级别 |
|---|---|---|
| `FilestoreStorageUnavailable` | `/readyz` 的 `storage:*` 检查连续 3 次失败 | P1 |
| `FilestoreUploadErrorRateHigh` | `error / total > 5%` 持续 10m | P2 |
| `FilestoreQuotaRejectRateHigh` | 拒绝率 > 20% 持续 30m（可能是套餐配置错误） | P2 |
| `FilestorePendingTicketsBacklog` | `pending_tickets > 1000` 持续 30m | P2 |
| `FilestoreSweepStalled` | sweep 最后成功时间超过 3 个周期 | P2 |
| `FilestoreScanBacklog` | M4：`quarantined` 数持续增长 | P2 |

规则文件：`deploy/observability/prometheus/rules/filestore.yaml`；`docs/runbooks/ALERTS.md` 双向登记（`check-alerts.sh` 校验）。

### 13.3 Runbook

`docs/runbooks/filestore.md` 必含：

1. **桶不可用**：`/readyz` 变红、上传全失败时的降级与恢复步骤（含 admin-api 的 setup-only 语义）。
2. **AK/SK 轮换**：配置中心 `config_secret` 轮换 + 重载 + 验证顺序（先新后旧，等最长票据 TTL）。
3. **孤儿对象清理**：`List` 桶与 `file_object` 比对的操作步骤（只读脚本，人工执行删除）。
4. **误删恢复**：回收站内 `restore`；`purged` 后只能靠桶版本化 / 跨区副本（若启用）。
5. **配额误判**：`used_bytes` 与真实值偏差的对账与修正流程（含审计要求）。
6. **sweep 停滞**：确认 worker 存活、检查锁竞争、手动触发一次扫描。

---

## 14. 测试策略

| 层级 | 内容 | 门禁 |
|---|---|---|
| domain 单测 | 状态机全部合法/非法迁移、键构造、类型策略、文件名消毒、用量差额计算 | TEST-02（≥70%） |
| app 单测 | ticket/complete/abort 正常与异常路径、幂等、配额预占与校正、越权 | — |
| **越权用例** | B 商户访问 A 商户文件返回 40400；C 端仅本人；`self` 范围生效 | **TEST-03 必测，CI `-run` 点名** |
| 仓储集成 | MySQL 票据 FileID 往返；CreateTicket → Complete → Get → SoftDelete 烟测（内存 blob） | TEST-07（`tests/integration/filestore/`，需 `TEST_MYSQL_DSN`；FS-R07） |
| 存储契约 | `storagetest.Contract`（已有）对 blob 适配层跑一遍；MinIO 集成 | `pkg/testkit.Storage`，`-tags=minio` |
| 端到端 | 三端直传 → 下载 → 软删 → 恢复 → 回收站过期（M3） | `tests/e2e` |
| 租户级联 | 处置后桶内该租户前缀为空、元数据归零、审计有 `file.purge` | 集成用例断言 |

**必测函数名**（供 `check-test-gates.sh` 与 CI `-run` 点名，命名需与现有 TEST-03 约定一致）：`TestFilestoreCrossTenantDenied`、`TestFilestoreSelfScopeOnly`、`TestFilestoreQuotaExceeded`。

---

## 15. 分期与验收

| 阶段 | 交付 | 验收（可机器判定） |
|---|---|---|
| **M0 契约冻结**（本文档） | ADR-0020、本文、`docs/README.md` 登记、scope 白名单补 `filestore` | `make check-doclinks` 通过；scope 文件两处一致 |
| **M1a 契约扩展** | `pkg/storage` 增 `PostPolicySigner` / `PartPresigner` / `PartLister` / `Copier` / `ListOptions.Delimiter`；s3·minio·obs 用 SDK、oss·cos 自建签名；`storagetest` 增 POLICY-01～06 契约用例 | `go build ./...`；`storagetest` 全驱动通过；四家驱动签名单测独立重算 HMAC 比对一致；MinIO 真实签名表单可直传 20 MiB |
| **M1b 私有直传闭环** | 三表迁移、domain + app + infrastructure + transport、六端点（含 `abort`）、审计、指标、`check-filestore.sh` | `make openapi`、`make ci`、domain ≥70%、越权用例点名通过、MinIO 往返 |
| **M1c 分片直传** | 分片票据 `mode=multipart` 全链路：`CreateMultipart` → 逐片签名 → `complete` 合并 → `Stat` 复核；`abort` 与 sweep 清理 | 1 GiB 文件经 MinIO 直传成功；超 1 GiB 在传输前被 Policy 拒绝；中断分片 24h 后被清理 |
| **M1 偿还（FS-R）** | 见 [filestore-remediation-plan.md](../../plans/filestore/filestore-remediation-plan.md)：FS-R01～R08 **已关闭**（file_id / 配额 / 指标 / 分片校验 / 文档 / 门禁 / 集成烟测 / runbook+告警） | 以 remediation 进度表与对应提交为准 |
| **M2 多桶与临时桶** | `Copier` 落地临时桶转正、多桶策略、`ListOptions.Delimiter` 目录浏览 | 跨桶复制用例；`make vuln` / `check-license` 无新增风险 |
| **M3 治理** | 配额三步全链路、回收站、sweep 四任务、租户 Boundary、`usage` 端点 | 配额超限 42900 用例；租户处置后桶内归零（集成断言）；`check-tenant` 通过 |
| **M4 内容安全** | 魔数校验、ClamAV / 云审核接入、`quarantined` 全链路 | EICAR 样本被拒且**对外 40400**；`file.scan_result` 审计 |
| **M5 运营面** | 容量报表页、后台对象检索、分享链接（次数/到期） | `make frontend-check`；报表与 DB 对账 |
| **M6 秒传/去重**（按需） | `sha256` 内容寻址 + `ref_count` + 反射式清除 | 去重命中与回收正确性用例 |

> **M1 的拆分理由**：1 GiB 上限使 `PostPolicySigner` 与分片直传成为 M1 的前置条件，无法延后到 M2（ADR-0020 决策 9）。M1a 先扩契约、M1b 打通单次路径、M1c 补分片，三段各自可独立合并，避免一个超大 PR。

---

## 16. 门禁清单

新增 `scripts/ci/check-filestore.sh`，纳入 `make ci`：

| ID | 断言 |
|---|---|
| FS-01 | 三端 `paths/*/files.yaml` 存在且被入口 `$ref` 引用；`make openapi` 可验证 |
| FS-02 | 五个 `storage:*` 权限码在 `perm.go` / `catalog.go` / `PERMISSIONS.md` / 迁移种子四处一致（复用 `catalog` 单测即可） |
| FS-03 | 十个 `file.*` 审计动作在 `actions.go` / `EVENTS.md` 双向一致 |
| FS-04 | `filestore.*` 配置键在 `configcenter/spec` 有声明、有默认值、有校验 |
| FS-05 | 三个必测越权函数名存在且 CI `-run` 点名 |
| FS-06 | `tenant-data-lifecycle.md` 边界表含 `file_object`，`cmd/internal/tenantruntime` 装配了 Boundary |
| FS-07 | 配置 `max_file_bytes` / `single_put_max_bytes` / `part_size_bytes` 三者关系满足 §9.1 校验规则；默认值在 `configcenter/spec` 与本文档一致 |
| FS-08 | `docs/design/filestore/filestore.md` 的「非目标」不含 CDN / 变体能力，且 ADR-0020 状态为 `Accepted`（防止决议 4 被悄悄推翻） |
| FS-09 | `file_upload_ticket` DDL 与 persistence 含 `file_id`（防 FS-R01 回退） |
| FS-10 | `filestoreruntime` 含 `resolveQuotaPort` / `NewQuotaEnforcer`（防 FS-R02 回退） |

`pkg/storage` 侧另需 `storagetest` 契约用例（由 M1a 交付）：

| ID | 断言 |
|---|---|
| POLICY-01 | `AsPostPolicy(s)` 对实现方返回 `true`，对 memory / local 返回 `false`（含 `PrefixStore` 包装层不得「假装支持」） |
| POLICY-02 | 生成的 `fields` 含 `policy` / `signature` / `key` / `Content-Type`；`content-length-range` 编码进 `policy` 且解码后 `[min, max]` 正确；`Content-Type` 以精确匹配条件锁定（防客户端绕过类型白名单） |
| POLICY-03 | `ExpiresAt` 落在请求的 TTL 附近（非零、非远期）；`MaxBytes<=0` 时不自造 `content-length-range`；缺凭证时在调用期失败而非签出空签名 |
| POLICY-04 | MinIO 真实端点：按表单 POST 一个 20 MiB 文件成功；超过 `max` 被 400 拒绝（集成用例，需真实桶） |
| POLICY-05 | `AsPartPresigner` / `AsPartLister` 探测正确；`ListParts` 返回的 `Size` 与实际写入一致；memory / local 两者探测均为 `false` |
| POLICY-06 | 自建签名（oss / cos）用固定 AK/SK 解出 policy 后**独立重算 HMAC**，与实现输出逐字节一致；obs 用官方 `CreateBrowserBasedSignature`，断言 `RangeParams` 进入 policy 且上下界未被 SDK 默认值覆盖 |

另需通过（已有门禁，无需新增断言）：`check-layering`（transport 不 import platform；platform 无 File 语义端口）、`check-migrations`（up/down 配对）、`check-audit`、`check-observability`、`check-runbooks`、`check-alerts`。

---

## 17. 与既有能力的接口一览

| 本域需要 | 既有能力 | 位置 |
|---|---|---|
| 写对象 / 签名 / 分片 | `storage.Store` / `Presigner` / `PartPresigner` / `PartLister` / `PostPolicySigner` | `pkg/storage` |
| 多桶选择 | `StorageSet.Get(name)` | `internal/platform/storage/storage_set.go` |
| 键规范 | `storage.Join` / `ValidateKey` | `pkg/storage/key.go` |
| 租户前缀 | `storage.WithPrefix` | `pkg/storage/prefix.go` |
| 配额上限读取 | `tenantapp.QuotaEnforcer.Limit` | `internal/tenant/app/quota_enforcer.go` |
| 数据范围 | `authz.Snapshot.ScopeFor` / `ScopeWhere` | `internal/shared/authz` |
| 错误码 / 信封 | `apperr` / `apiresp` | `internal/shared/*` |
| 审计 | `audit.Emitter` / `audit.Event` | `internal/shared/audit` |
| ID 生成 | `id.Generator`（`deps.IDs`） | `pkg/id` |
| 租户处置边界 | `tenantapp.Boundary` | `internal/tenant/app/purge.go` |
| 配置键声明 | `configcenter/spec` | `internal/configcenter/spec` |
| 存储就绪探针 | `registerStorageChecks` → `/readyz` | `internal/platform/bootstrap.go` |

本域**不新增**任何外部依赖；`pkg/storage` 的扩展均为向后兼容增量（新增接口 + 自注册探测，不实现方返回 `ErrUnsupported`）。

---

## 18. 参考

- 代码：`pkg/storage`、`internal/platform/storage`、`internal/tenant/app/purge.go`、`internal/audit/app/export_job.go`（唯一既有的存储消费方，可作写法参照）
- 约束：SEC-01/05、API-01/02/05/06/10/11、AUD-01/03、CFG-02、DATA-01、TEST-03、OBS-05
- 协议：AWS S3 `CreateMultipartUpload` / `UploadPart` / `CompleteMultipartUpload` / `GetObject` Presign；S3 **POST Policy**（`content-length-range`、`x-amz-*` 表单字段）；阿里云 OSS PostObject 兼容语义
