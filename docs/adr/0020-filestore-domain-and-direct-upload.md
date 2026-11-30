# ADR-0020：新建 filestore 业务域，采用两阶段私有直传

- 状态：Accepted（2026-11-29 决议 4 项未决后转正）
- 日期：2026-11-29
- 决策人：架构组 / 平台组
- 关联：[`../filestore.md`](../design/filestore/filestore.md)（L2 设计说明）、[`../storage-s3-oss.md`](../design/storage/storage-s3-oss.md)（多云驱动选型）、[ADR-0006](0006-tenant-as-isolation-boundary.md)（租户即隔离边界）、[ADR-0018](0018-config-repair-and-setup-degrade.md)（存储不可用降级）、[`../tenant-data-lifecycle.md`](../design/tenant/tenant-data-lifecycle.md)（D-05 硬删除边界）、ENT-14（配额执行）、ENT-15（数据处置）

## 背景

对象存储的**基础设施层**已经完成：`pkg/storage` 提供 `Store` / `Presigner` / `MultipartUploader` / `LifecycleManager` 四组契约，注册表 + 可选驱动覆盖 memory / local / s3 / minio / oss / cos / obs（L1 S3 兼容与 L2 原生双路径），`internal/platform/storage` 完成多桶装配与就绪探测，配置键已进配置中心（含 AK/SK 走 `config_secret` 子域）。

但**业务层是空的**，且这个缺口不是「补几个接口」能填的：

1. **没有归属**。`pkg/storage` 只知道键，不知道「这个对象属于哪个租户、谁上传的、能不能删」。键前缀（`WithPrefix`）只解决物理隔离，不构成授权依据——前端传什么键，后端就签什么键，等于没有越权防护。
2. **没有入口**。全仓 `PresignPut` 只被 `pkg/storage` 自身与测试引用，没有任何 HTTP 端点；前端无法直传。
3. **权限码不可复用**。`file:read` / `file:write` 在 `internal/iam/perm.go` 已标记 `Deprecated`，语义是「文件演示域」，且 IAM 规则明令禁止复用已发布权限码表达新语义，必须新增 `storage:*` 码。
4. **配额无执行**。`tenant_quota` 的注释里已经写了 `storage.mb` 这类资源键，但 `QuotaEnforcer` 只实现了 `api.rps` 限流型扣减，计数型资源仅有静态 `Check`，没有「用量推进 + 超限拒绝」的完整路径。
5. **合规缺口**。`tenant-data-lifecycle.md` 的硬删除边界表没有对象存储这一项——租户终止后，OSS 里的文件会永久残留，这是 D-05 的硬伤。
6. **审计缺失**。`internal/shared/audit/actions.go` 没有任何文件类动作，上传 / 下载 / 删除不可追溯，违反 AUD-01。

同时，纯直传方案有一个必须先承认的技术限制：**`PresignPut` 无法硬限制对象大小**。当前实现签的是 S3 `PutObject` 预签名，签名只锁定 `ContentType` 与 `Metadata`，不锁 `content-length`；客户端可以传任意大小。S3 的 `content-length-range` 只能通过 **POST Policy** 表达，而 `pkg/storage` 目前没有 POST Policy 契约。这一点在 2026-11-29 的决议中被正式解决：契约层新增 `PostPolicySigner`（决策 2 / 10），上传路径不再使用 `PresignPut`。

## 备选方案

### 方案 A：业务域 + 两阶段私有直传（采纳）

新建 `internal/filestore` 四层域。上传分两步：

1. `POST /{ch}/v1/files/tickets`——服务端校验类型 / 声明大小 / 租户配额，**预占**配额，生成对象键，返回 **POST Policy 表单**（`fields` = 含 `content-length-range` 的表单字段）与 `ticket_id`，落 `file_upload_ticket(pending)`；
2. 客户端 `POST multipart/form-data` 到私有桶（流量不过后端）；
3. `POST /{ch}/v1/files/tickets/{id}/complete`——服务端 `Stat` 取真实大小与类型，**复核**声明值与上限、魔数，落 `file_object(active)`，按真实大小**校正**配额，写 `file.upload` 审计。

下载走 `PresignGet` 短 TTL，**每次签发前做归属 + 数据范围校验**。对外只暴露 `file_id`（ULID），不暴露对象键。

- 正面：大文件不穿后端；私有桶；归属可判定；配额可预占；**大小在传输前被 POST Policy 硬限制**；超限可回滚（删对象 + 释放预占）。
- 负面：多一次往返（3 步）；`complete` 之前存在「已占用物理空间但未登记」的窗口，需 sweep 兜底；M1 需同时实现分片直传与 POST Policy。

### 方案 B：服务端中转上传（`Store.Put`）

前端把文件 POST 给后端，后端 `Store.Put` 写入。

- 正面：可流式校验、可即时拒绝、实现最简单。
- 负面：所有字节穿过后端进程与带宽，GB 级文件不可行；`http.body_limit_bytes` 默认 32MB 直接卡死；多副本下无法做流式限速。**只适合小文件（头像 / 图标），作为 P1 的补充路径而非主链路。**

### 方案 C：公有读桶 + 直接 URL

桶设 public-read，前端直接 PUT/DELETE。

- 正面：零签名开销。
- 负面：**不可接受**。任何人可枚举 / 覆盖 / 删除他人文件；无审计；违反 SEC 关于「桶默认私有」的要求。

### 方案 D：引入独立文件服务（独立进程 + 独立库）

- 正面：边界最清晰。
- 负面：当前是模块化单体，为一个域引入独立部署单元与独立数据库，违背 ARCHITECTURE §1.4「边界未清晰前不过度拆分」；域内已有 notification / configcenter 等重域仍在单体内。

## 决策

采纳**方案 A**，并明确以下 11 条：

### 1. 域命名 `internal/filestore`，不复用 `file`

仓库里已有三个「storage」概念：`pkg/storage`（L1 可复用库）、`internal/platform/storage`（进程装配）、以及本域。命名为 `filestore` 可以避免三者在 import 列表与 Code Review 中混淆；也不复用已被移除的 `internal/order` / `internal/file` 演示域的语义。

### 2. 不复用 `file:read` / `file:write`，新增 `storage:*` 权限码

`file:*` 已 `Deprecated` 且语义绑定演示域，按 IAM 规则不得复用。新增：

| 权限码 | channel | data_bearing |
|---|---|---|
| `storage:object:read` | both | 是 |
| `storage:object:write` | both | 是 |
| `storage:object:delete` | both | 是 |
| `storage:quota:read` | admin | 否 |
| `storage:quota:write` | admin | 否 |

`data_bearing=是` 是一道纵深防御：授予这些权限时必须同时配置数据范围，否则授权请求返回 `40000`——从授权层面就杜绝「拿到权限即看全租户文件」。

### 3. 私有桶 + 短 TTL 签名，禁止 public-read 与永久 URL

- 上传：**S3 POST Policy**（`PostPolicySigner`），TTL = `filestore.ticket_ttl`（默认 15m）。不使用 `PresignPut`——后者无法限制大小，见决策 4 与决策 9。
- 下载：`PresignGet`，TTL = `filestore.download_ttl`（默认 5m）。每次签发都重新校验归属，不复用 URL。
- 桶级配置统一 `storage.driver` 与既有 `storage.buckets`，不为本域新造桶配置结构。

### 4. 大小上限分三层，M1 即具备事前硬限

| 层 | 手段 | 强制性 |
|---|---|---|
| 声明期 | `ticket` 请求体 `size_bytes` 与 `max_file_bytes` 比较 | 拒绝明显超标，防无效签名 |
| 传输期 | S3 POST Policy `content-length-range`（**M1 交付**，见决策 2 / 9） | **硬限制** |
| 完成后 | `complete` 阶段 `Stat` 复核实际大小，超限即 `Delete` 对象 + 释放预占 + `42900` | 兜底 |

决议 2 把 POST Policy 放到契约层后，M1 就具备事前硬限，不再存在「M1 超限文件短暂落桶」的窗口。第 3 层仍有必要：客户端可绕过 Policy（例如自己构造请求）但无法绕过 `Stat` 复核。

`max_file_bytes` 默认 **1 GiB**（决议 1）。

### 5. 配额资源键统一为 `storage.bytes`，采用「预占 → 校正 → 释放」三步

- **口径**：`storage.bytes`，与 `file_object.size_bytes` 同单位，无换算误差。`internal/tenant/domain/quota.go` 的注释已改为 `storage.bytes`，`api/openapi/schemas/admin/tenant.yaml` 的示例已同步；禁止两种键并存，否则套餐物化后 `tenant_quota` 数据不可对账。已应用的 `migrations/000011_*` 列注释保留 `storage.mb` 字样（改写会触发 checksum 漂移），仅为示例，不影响实际键值。
- **预占**：`ticket` 阶段按 `declared_size` 扣减可用额度。
- **校正**：`complete` 阶段按真实 `size` 差额调整（`actual - declared`）。
- **释放**：`ticket` 过期 / `abort` / 超限删除时全额释放。
- **端点归属**：**不新增**存储专用配额端点，复用现有 `PUT /admin/v1/tenants/{id}/quotas/{resource}`（租户域已支持任意 resource 键，审计动作 `tenant.quota_change` 已存在）。避免同一语义两条契约。
- **用量存储**：新增 `file_tenant_usage` 表承载 `used_bytes`，**不在** `tenant_quota` 上加 `used` 列——配额表保持「只定义上限」的纯净语义（`internal/tenant/domain/quota.go` 的注释已明确这一点）。

### 6. 分片直传进 M1，需要先扩 `pkg/storage` 契约

现状 `MultipartUploader.UploadPart` 接收 `io.Reader`，即分片必须穿过后端；`Presigner` 也没有 `PresignUploadPart`。1 GiB 上限（决议 1）使分片直传从「可选增强」变成 **M1 必要条件**，因此 M1 需要先做三项 `pkg/storage` 扩展：

1. 新增 `PostPolicySigner` 契约（决议 2，详见决策 10）；
2. 新增 `PartPresigner` 契约（`PresignUploadPart`，详见决策 11）；
3. 新增 `Copier` 契约（`CopyObject`）与 `ListOptions.Delimiter`——前者用于「临时桶转正」与变体生成，后者用于前端目录浏览（`ListObjectsV2` 已支持）。

这些都是 `pkg/storage` 的**向后兼容扩展**（新增接口 + 新字段），不破坏既有 `Store` / `Presigner` 实现；不实现方按 `ErrUnsupported` 处理，与 `AsPresigner` / `AsMultipart` 的探测模式一致。

### 7. 租户终止级联清理作为 ENT-15 的 `Boundary` 实现

`internal/filestore/app` 提供一个 `Boundary`（接口定义在 `internal/tenant/app/purge.go`：`Name()` / `Purge(ctx, tenantID, batchSize)`），执行顺序固定为：

1. 按 `tenant_id` 分页 `List` 元数据；
2. 逐个 `Delete` 物理对象（**单条失败不中断**，记警告并继续，保证能推进）；
3. 全部对象处理完毕后，才删除元数据行。

顺序不可颠倒：先删行会留下无法追踪的孤儿对象（没有任何记录知道它的键）。幂等性由「重跑只处理剩余项」保证。该边界必须登记进 `tenant-data-lifecycle.md` 的边界表与 `data-inventory.md`。

### 8. 内容安全延后到 M4，但状态机预留

`file_object.status` 从 M1 起就含 `quarantined`，M1 实现中该状态**不会被写入**（不装配扫描器时等价于「全部通过」）。M4 接入扫描器（ClamAV 或云厂商内容审核）后，`complete` 落 `quarantined`，扫描通过再转 `active`；扫描未通过则转 `rejected` 并删除对象。下载侧从 M1 起就只允许 `active`，因此 M4 不需要改下载逻辑。

## 后果

### 正面

- 文件有了**归属**：越权判定从「前端传什么键」变成「服务端查归属 + 数据范围」，越权统一对外 40400。
- 大文件不穿后端，`http.body_limit_bytes` 不再成为容量瓶颈。
- 配额可预占，避免「先占满后拒绝」；租户终止后有明确的清理边界，D-05 闭环。
- 全部能力复用既有设施：`pkg/storage` 驱动、`StorageSet` 多桶、`QuotaEnforcer`、ENT-15 `Boundary`、`apperr` 错误码、`apiresp` 信封。零新增外部组件。

### 负面

- `complete` 之前存在短暂的不一致窗口（对象已存在、元数据未登记），由 sweep 任务兜底（`ticket` 超时 → 尝试删对象 + 置 `expired`）。
- 1 GiB 上限要求 M1 就实现分片直传与 POST Policy，`pkg/storage` 契约扩展与驱动的三个云厂商兼容性验证会拉长 M1 工期。
- local / memory 驱动不支持 POST Policy，本地开发只能传 `single_put_max_bytes` 以下的文件（默认 16 MiB），需写入 `local-development.md`。
- 多一次 HTTP 往返（ticket → complete），前端上传组件需要适配两阶段（不是简单的 `POST /upload`）。

### 守卫

- `make openapi`（三端契约）、`check-layering`（transport 不得 import platform；platform 不得出现 File 业务语义端口，LAYER-09）、`check-iam-coverage` + `internal/iam/catalog` 单测（权限四处一致）、`check-audit`（EVENTS.md 对账）、`check-configcenter`（键声明与默认值一致）、`check-test-gates`（domain 覆盖率 ≥70%）、`check-tenant`（生命周期边界文档一致）。
- 新增 `check-filestore.sh`（FS-01～06）纳入 `make ci`：契约存在 / 权限同步 / 审计同步 / 配置键声明 / 越权用例存在 / 租户 Boundary 已登记。

## 已定事项（原未决，2026-11-29 决议）

| # | 问题 | 决议 | 落地要点 |
|---|---|---|---|
| 1 | 单文件最大支持多少 | **1 GiB**（`1073741824` 字节）作为 `filestore.max_file_bytes` 默认值 | 1 GiB 单 PUT 不可行（S3 单次 `PutObject` 上限 5 GiB，但生产网关与浏览器体验都不接受整文件单请求），**因此分片直传从 M2 前置为 M1 必做**，见下方「决策 9」 |
| 2 | POST Policy 放哪一层 | **`pkg/storage` 契约层**，与 `Presigner` 平级 | 新增 `PostPolicySigner` 接口 + `PostPolicyOptions`；各驱动实现并自注册探测（`AsPostPolicy`），与 `AsPresigner` 同构 |
| 3 | `quarantined` 是否对外可见 | **不可见** | 元数据端点、列表、下载地址对 `quarantined` / `rejected` 一律按 `40400` 处理，不泄漏存在性；仅 A 端 `usage` 报表可统计数量（不含 `file_id`） |
| 4 | CDN 与图片变体 | **另立 ADR** | 维持 `storage-s3-oss.md` §1.1 非目标；需要时提交 ADR-0021，不在本域扩展 |

### 9. 1 GiB 上限要求分片直传进 M1

决议 1 把单文件上限设为 1 GiB。这直接推翻了原计划「M1 只做单次 PUT，M2 再做分片」的排期，理由是三条硬约束：

1. **S3 单次 `PutObject` 上限是 5 GiB**，1 GiB 技术上可以单 PUT，但浏览器/客户端在 1 GiB 单请求下的失败率与重传成本不可接受；
2. **预签名单 PUT 无法限制大小**（决策 4），1 GiB 场景下「传完再拒」的代价从 32 MiB 的「可接受」变成「不可接受」——一次超限就是 1 GiB 流量与租户配额窗口的浪费；
3. **`content-length-range` 只能通过 POST Policy 表达**，而决议 2 已确定把它放到契约层，M1 就具备事前硬限的能力。

因此 M1 的传输能力调整为：

| 文件大小 | 走哪条路径 | 硬限手段 |
|---|---|---|
| ≤ `filestore.single_put_max_bytes`（默认 16 MiB） | 单次 POST Policy 表单 | Policy `content-length-range` |
| > 16 MiB，≤ 1 GiB | 分片直传（`CreateMultipart` + `PresignUploadPart` × N + `CompleteMultipart`） | 分片数上限 + 片大小校验 + `complete` 后 `Stat` 复核总大小 |

**单 PUT 路径统一改走 POST Policy，不再用 `PresignPut`。** 原因：`PresignPut` 的大小上限是事后复核，而 POST Policy 是事前硬限，后者严格优于前者且成本相同。`PresignPut` 保留在 `pkg/storage` 接口中（向后兼容，不删除既有契约），但本域上传不使用它。

`PresignGet` 不受影响：下载方向的 URL 不含大小约束语义，继续使用。

**分片路径的硬限是「拒绝成型」而非「拒绝传输」**。`PresignUploadPart` 签的是 `UploadPart`，同样无法约束单片大小（S3 单片上限 5 GiB，10000 片理论可达 TB 级）。因此分片的强制点放在 `complete` **之前**：

1. `ListParts` 取全部分片的实际大小与数量；
2. 校验：片数 ≤ `part_count`、除最后一片外每片 ≥ 5 MiB 且 ≤ `part_size_bytes`、总大小 ≤ `max_file_bytes`；
3. 通过才调 `CompleteMultipartUpload`；不通过直接 `AbortMultipartUpload`——**对象从未成型**，不产生可见对象、不占用桶空间、不推进配额（只消耗带宽与分片临时存储，由 abort 立即回收并叠加桶生命周期兜底）。

这比「先合并再 `Stat` 再删除」严格更优：后者会让超限对象短暂可寻址（哪怕只在内部），前者连对象都不存在。代价是每次 `complete` 多一次 `ListParts` 调用（分片数通常 ≤ 128，单次返回），可接受。

因此 `complete` 的三步顺序固定为 `ListParts 校验 → CompleteMultipart → Stat 复核`，不可调换。

### 10. `PostPolicySigner` 契约形态

```go
// PostPolicyOptions 是 POST Policy 的签名参数。
type PostPolicyOptions struct {
    // ContentType 锁定的 MIME；空则用 application/octet-stream。
    ContentType string
    // MinBytes / MaxBytes 组成 content-length-range；两者为 0 时不限制（不推荐）。
    MinBytes int64
    MaxBytes int64
    // Metadata 透传为 x-amz-meta-*；键须为小写字母数字连字符。
    Metadata map[string]string
    // Expiry 策略有效时长。
    Expiry time.Duration
}

// PostPolicySigner 生成 S3 POST Policy 表单（浏览器/客户端直传用）。
type PostPolicySigner interface {
    SignPostPolicy(ctx context.Context, key string, opts PostPolicyOptions) (PostPolicy, error)
}

// PostPolicy 是可直接用于 multipart/form-data 直传的表单字段。
type PostPolicy struct {
    URL    string            // 目标端点（不带 query）
    Fields map[string]string // 全部表单字段，含 policy / signature / key / Content-Type / content-length-range
    ExpiresAt time.Time
}

// AsPostPolicy 与 AsPresigner 同构，含 PrefixStore 穿透探测。
func AsPostPolicy(s Store) (PostPolicySigner, bool)
```

设计约束：

- `Fields` 用 `map[string]string` 而非结构化字段，因为各云兼容端的表单字段集不完全一致（阿里云 OSS 用 `OSSAccessKeyId`，S3 用 `X-Amz-Credential`，COS 用 `q-sign-algorithm` 系列）。业务侧只做「把 `Fields` 原样塞进 FormData」，不感知厂商差异。
- **驱动实现路径（M1a 已落地并实测确认）**：
  - `s3` / `minio`：用 `aws-sdk-go-v2` 的 `PresignPostObject`（返回 `PresignedPostRequest`），官方支持；
  - `obs`：用 `CreateBrowserBasedSignature`，其 `RangeParams` 即 `content-length-range`，**官方支持**；
  - `oss`：SDK 无 PostObject 签名 API，在 `pkg/storage/oss` 内自建 `policy + HMAC-SHA1`（V1 签名，字段 `OSSAccessKeyId` / `signature`）；
  - `cos`：SDK 无 PostObject 签名 API，在 `pkg/storage/cos` 内自建 `policy + HMAC-SHA1`（字段 `q-sign-algorithm=sha1` / `q-ak` / `q-key-time` / `q-signature`）。
  - 自建签名的两家都是纯计算、无网络往返，已用「解出 policy 后独立重算 HMAC」的单测锁定算法一致性（`TestSignPostPolicySignature`）。真实桶的表单字段名仍需在 M1b 集成阶段验证，但这只影响 OSS / COS，且失败时可用 `single_put_max_bytes=0` 强制走分片兜底。
- **memory / local 刻意不实现这些接口方法**（不是返回 `ErrUnsupported`）。原因：接口方法存在即会被类型断言命中，`AsPostPolicy` 会返回 `true`，调用方据此走直传分支后才在调用时报错——这是更差的设计。保持方法缺失，探测阶段就返回 `false`。这一条由 `storagetest.PostPolicyUnsupported` 强制断言。

### 11. 分片直传的契约扩展

`MultipartUploader` 现有四个方法保留（服务端流式上传仍可用），新增：

```go
// PartPresigner 为单个分片签发直传 URL。
// 与 UploadPart 的区别：不传 body，返回 URL 由客户端直传。
type PartPresigner interface {
    PresignUploadPart(ctx context.Context, key, uploadID string, partNumber int32, expiry time.Duration) (url string, err error)
}

// PartLister 列出已上传分片的真实大小，用于 complete 前的硬校验。
// 现有 MultipartUploader 没有此方法，必须新增——否则无法在合并前判断总大小。
type PartLister interface {
    ListParts(ctx context.Context, key, uploadID string) ([]UploadedPart, error)
}

// UploadedPart 已上传分片的事实数据。
type UploadedPart struct {
    PartNumber int32
    Size       int64
    ETag       string
}

func AsPartPresigner(s Store) (PartPresigner, bool)
func AsPartLister(s Store) (PartLister, bool)
```

`ListParts` 是**新增的第五个分片方法**，不改动既有四个方法的签名。S3 `ListParts` 单次最多返回 1000 片，本域片数上限 10000 时需分页；但 `part_size_bytes` 默认 8 MiB 时 1 GiB 只有 128 片，单页足够。实现方需支持 `PartNumberMarker` 分页（内部循环取全量），对外只暴露完整切片。

分片约束（写入 `filestore` 配置校验）：

| 约束 | 值 | 依据 |
|---|---|---|
| 分片大小 | ≥ 5 MiB（最后一片除外） | S3 硬约束 |
| 分片数 | ≤ 10000 | S3 硬约束 |
| 单文件 | ≤ 1 GiB | 本域决议 |
| 分片大小默认 | 8 MiB | 1 GiB / 8 MiB = 128 片，远低于 10000 |
| 分片租约 | `filestore.multipart_ttl`（默认 24h） | 超时由 `AbortMultipart` 清理，并叠加桶生命周期兜底 |

分片直传的 `complete` 与单 PUT 的 `complete` 复用**同一个**端点，复核逻辑同样（`Stat` 总大小、类型、魔数），差异在于 `mode=multipart` 需先 `ListParts` 校验、再 `CompleteMultipart`、最后 `Stat`。这三步顺序固定，不可调换（理由见决策 9）。

## 后续未决（不阻断 M1）

1. **`filestore.single_put_max_bytes` 的具体值**：默认 16 MiB 是经验值（匹配 `http.body_limit_bytes` 的 32MB 的一半，给管理面留余量），若前端上传组件实测在某个值以上失败率明显上升，可调。
2. **OSS / COS / OBS 表单字段差异**：三家 SDK 均无 POST Policy API，需自建签名（决策 10），其表单字段名（`OSSAccessKeyId` / `x-cos-security-token` / `AccessKeyId`）与 policy condition 的支持度需在 M1a 用真实桶逐个验证。**这是唯一需要真实凭据验证的项**，但已有明确降级路径：若某家 policy condition 行为不符，该驱动的 `single_put_max_bytes` 强制为 0 并全部走分片（分片用标准预签名 URL，无表单差异）。
3. **超大文件（> 1 GiB）的业务需求**：当前明确不支持。若将来出现，需重新评估分片数与带宽成本，并提升 `max_file_bytes`，同时确认前端断点续传能力。

## 附：本文档的原未决事项（已全部关闭于 2026-11-29）

上述 4 条 Resolved 事项的原始表述见 git 历史；本 ADR 不再保留「倾向性建议」的措辞，已改为确定决议。
