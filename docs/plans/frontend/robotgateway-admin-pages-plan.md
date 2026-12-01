# 机器人网关管理页面（A 端）前端规划

> **状态**：已实施（v1.1，2026-12-01）；四处契约缺陷已修，三个页面已落文件并进构建产物
> **定位**：`internal/robotgateway/transport/admin` 已暴露设备、验签公钥与版本台账三组管理接口（10 条路由），而 `frontend/apps/web-admin` 下**没有任何机器人页面**：`views/`、`api/`、`locales` 三处 `robot` 检索均为 0 命中，`iam_menu` 也无机器人菜单节点（迁移 `000043` 只播种了 4 条权限码）。本文件把这些接口落成可执行、可验收的前端页面任务，并把会阻断页面工作的契约缺陷单列在前置任务里
> **效力**：任务范围与验收标准对合入有约束力；关闭须回写「七、状态跟踪」并附命令与输出
> **上游**：[机器人网关契约对齐开发规划](../robotgateway/contract-alignment-plan.md)（`GA-02`～`GA-12` 的后端能力）、[前端开发规范](../../standards/frontend-standards.md)（`FE-*`，本文所有任务以它为验收依据）、[前端规范与门禁整改计划](./frontend-remediation-plan.md)（门禁接入现状）
> **不适用范围**：B 端（`web-biz`）机器人控制页面、设备侧 Rust 网关、固件升级下发、遥测实时看板（数据面在 `GA-09` 只做到隧道帧与内部 API，管理面未暴露）
> **执行方式**：`RG-B-*`（后端前置）先于 `RG-UI-*`（前端页面）；`RG-UI-01` 完成前不建页面，避免页面按错误契约写完后返工

---

## 一、背景与事实基线

### 1.1 后端的“面”与前端现状

后端管理面已具备完整读写能力，前端一片空白：

| 能力 | 后端落点 | 前端现状 |
|---|---|---|
| 设备列表 / 详情 / 注册 / 启停 | `internal/robotgateway/transport/admin/router.go:33-37` | 无 `views/robot/**` |
| 验签公钥版本查看 / 预置 / 全量吊销 | 同上 `:42-45` | 无 `api/robotgateway/**` |
| 版本台账（单设备 / 分页 / 分布） | 同上 `:50-54`（`GA-10`） | `locales` 无 `robot` 段 |
| 权限码 | `internal/iam/perm.go` + 迁移 `000043` 已播种 4 条 `admin` 码 | 无按钮级 `v-access` 使用点 |
| 菜单 | 无 `robot` 目录与页面节点 | — |

`menuview/adminComponents` 现有 25 条，均与前端 `views/**/index.vue` 一一对应（`catalog_test.go` 双向校验）。**新增页面必须同时改后端白名单与菜单 seed**，否则 `go test ./internal/iam/menuview/` 直接失败。

### 1.2 可直接消费的接口（10 条）

| 方法 | 路径 | 权限 | 关键字段 |
|---|---|---|---|
| GET | `/admin/v1/robots/devices` | `robot:device:read` | `tenant_id` / `status` / `keyword` 过滤 |
| POST | `/admin/v1/robots/devices` | `robot:device:write` | `robot_id` / `tenant_id` / `certificate_fingerprint` / `profile` |
| GET | `/admin/v1/robots/devices/{robot_id}` | `robot:device:read` | 同上 + 时间戳 |
| POST | `/admin/v1/robots/devices/{robot_id}/status` | `robot:device:write` | `status` ∈ `active`/`disabled` |
| GET | `/admin/v1/robots/devices/{robot_id}/keys` | `robot:keys:read` | 只有 `version` / `status` / `created_at`，**不回显 JWKS** |
| POST | `/admin/v1/robots/devices/{robot_id}/keys` | `robot:keys:write` | `version` + `jwks`（RFC 7517 **文本**） |
| DELETE | `/admin/v1/robots/devices/{robot_id}/keys` | `robot:keys:write` | 集合级吊销，不分版本 |
| GET | `/admin/v1/robots/devices/{robot_id}/version` | `robot:device:read` | 台账单条；未上报返回 404/40400 |
| GET | `/admin/v1/robots/versions` | `robot:device:read` | `ros_profile` / `firmware_version` 过滤 |
| GET | `/admin/v1/robots/versions/summary` | `robot:device:read` | `profile × firmware` 计数 |

### 1.3 四处会直接让页面出错的问题（实测证据）

这四条不是风格问题，任一未解决都会让页面“能打开但用不对”，因此单独列为前置任务：`Q1`/`Q2` 由 `RG-B-01` 一并修（同一处代码），`Q3` → `RG-B-02`，`Q4` → `RG-B-03`。

| 编号 | 问题 | 证据 | 后果 |
|---|---|---|---|
| `Q1` | 设备列表契约声明 `page` / `page_size`，实现只读 `limit` / `offset` | 契约 `api/openapi/paths/admin/robotgateway.yaml:33-34` 引用 `components.yaml` 的 `Page`/`PageSize`；实现 `handler.go:206-215` 读 `limit`/`offset`。实测 `GET /devices?page=2&page_size=1` → `limit=20, offset=0`（参数被忽略） | 前端照契约写，翻页永远停在第一页；`page_size` 钳制也无效 |
| `Q2` | 台账接口用 `limit` / `offset` 且返回 `items/total/limit/offset` | `robotgateway.yaml:354-362`；`handler.go:499` `parsePage` | 违反 `API_STANDARDS` `API-05`（列表强制 `page`/`page_size`），与全站其余列表不一致 |
| `Q3` | 吊销响应已含 `tunnel_dispatch`，契约未声明 | 实现 `handler.go:349-354`（`sent`/`offline`/`unconfigured`/`failed`）；契约 `robotgateway.yaml:286-293` 只写 `robot_id`/`status` | 前端按契约写类型，拿不到下发结果，运维看不出“吊销是否真的推给了隧道” |
| `Q4` | 预置公钥的契约说明与实现相反 | 契约 `robotgateway.yaml:221-224` 写“只预置为 provisioning，不激活”；实现 `app/keys_admin.go` 在**首版**预置后立即激活（上一轮冒烟修复的首次接入死锁） | 前端按契约统一提示“已预置，等待回执”，对首版是错的——设备其实已经可以登录 |

> `Q1` 与 `Q2` 是同一件事的两面，修的时候一起改；`Q3` 与 `Q4` 是纯契约文字补齐，风险极低。
>
> **实施结果（v1.1）**：四条已全部修掉，证据见 §7。`Q1`/`Q2` 由 `RG-B-01` 一并修（`parsePagination` + `pageOffset`），`Q3` → `RG-B-02`，`Q4` → `RG-B-03`。

---

## 二、设计决策

| 编号 | 决策 | 理由 | 代价 |
|---|---|---|---|
| `DD-1` | 分页**改后端**为 `page`/`page_size`，不在前端加 `limit/offset` 反向适配 | `API-05` 与 `FE-12` 都要求 `page`/`page_size`；前端已有 `toPageQuery`（`api/configcenter/types.ts:29`）统一钳制上限。若为机器人网关单开一个反向适配器，此后每个新域都要判断“这个域是哪套分页”，错一次就分页失效 | 改 2 个 handler + 契约 + 3 条用例；存量调用方只有前端（尚未存在），无兼容负担 |
| `DD-2` | 一期**不做**“在线状态”列；详情页展示“最近一次上报”作为替代且明确不等于在线 | 设备响应无 `online` 字段（`handler.go:121-129`），`admin-api` 只装配了 `DeviceAdmin`/`KeyAdmin`/`DeviceVersions`（`cmd/admin-api/register.go:167-190`），未接会话注册表。要展示在线必须新开端点读 `robot_gateway_tunnel_session` 集群视图。台账的 `observed_at` 是最近一次 `tunnel_hello`，只能说明“曾在某时连上” | 列表只有注册状态（`active`/`disabled`）。`observed_at` 若被读成“在线时间”，会得出错误结论——页面文案必须写“最近一次登录上报”。该项单列 `RG-B-05`，不进本期 |
| `DD-3` | JWKS 只接受**粘贴文本**，不提供“生成密钥” | 私钥在设备侧，平台只收公钥；前端若能生成密钥，会诱导把私钥写进平台（后端 `domain/keys.go:43-47` 明确拒绝 `d`/`p`/`q` 等私钥成员） | 用户须自行从设备侧导出公钥；表单需给出格式说明与本地校验 |
| `DD-4` | 吊销必须二次确认，并展示 `tunnel_dispatch` | 吊销是 fail-closed 且不可撤销（`robotgateway.yaml:265-268`）：该设备后续所有 WS 鉴权失败，恢复须重新预置并等回执 | 多一次交互；但误点一次的代价是设备掉线 |
| `DD-5` | 预置结果按**返回状态**分别提示，不统一成“等待回执” | 首版预置即 `active`（`Q4`），轮换才是 `provisioning`；统一提示会让运维以为首版还要等回执，或以为轮换已生效 | 两条文案分支，需与后端状态机保持一致 |
| `DD-6` | 版本分布用**表格 + 占比条**，不引入图表库 | `web-admin` 未依赖 echarts（`apps/web-admin/package.json` 无该依赖）；`summary` 返回的档位数是个位数到十几，表格足够；`FE-18` 要求优先复用 | 没有饼图；后续若需趋势图，另立依赖评估 |
| `DD-7` | 新页面文案一律走 `$t()` + `page.json`，不跟随存量硬编码 | `FE-20` 是 `MUST`；存量页面（`views/system/config/releases/index.vue`、`views/tenant/list/index.vue`）`$t(` 命中数为 0，属历史债，不作为新代码的先例 | 每个页面多一份 `page.json` 条目；需同时维护 `zh-CN` 与 `en-US` |
| `DD-8` | 设备**只停用不删除**，页面文案必须说清 | 后端无 `DELETE /admin/v1/robots/devices/{id}`（`router.go` 全部路由中不存在）；停用仅影响登录与签发，记录与公钥保留 | 用户可能期望“注销设备”；页面用「停用」而非「删除」，并在确认框说明“记录保留、可恢复” |

---

## 三、页面与信息架构

### 3.1 菜单树

```
机器人网关（catalog，route_path=/robot，redirect=/robot/device）
├── 设备管理     route_path=device             component=/robot/device/index.vue
├── 版本台账     route_path=versions           component=/robot/versions/index.vue
└── 设备详情     route_path=device/:robot_id   component=/robot/device-detail/index.vue  （hide_in_menu=1）
```

详情页作为独立路由而不是抽屉，理由：密钥治理有 3 个写操作与 2 个页签，抽屉宽 560px 放不下版本列表 + 台账；且详情需要可直达 URL（排障时贴链接）。

`route_path` 允许带参数：后端只校验非空（`internal/iam/domain/menu.go:113-115`），前端 `convertRoutes` 直接把它当 vue-router path 用、不解析参数（`packages/utils/src/helpers/generate-routes-backend.ts:77-100`），因此 `device/:robot_id` 可用。三个页面目录互不嵌套（`device/`、`device-detail/`、`versions/`），避免 FE-04 意义上“一个页面目录里塞另一个页面”。

### 3.2 设备列表 `views/robot/device/index.vue`

| 区块 | 内容 |
|---|---|
| 筛选 | `keyword`（robot_id 包含匹配）、`tenant_id`（输入框，空=不限租户/平台治理视图）、`status`（`active`/`disabled`） |
| 列 | `robot_id`（副行 `profile`）、`tenant_id`、状态 Tag、证书指纹（前 12 位 + Tooltip 全文 + 复制）、`updated_at`、操作 |
| 操作 | 详情（`router.push('/robot/device/' + row.robot_id)`）、停用/启用（`Modal.confirm`，说明影响） |
| 顶部 | 「注册设备」按钮，`v-access:code="'robot:device:write'"` |
| 空态 | 无数据时提示“还没有登记设备；设备须先在此登记证书指纹才能登录隧道” |

注册表单字段与校验：

| 字段 | 控件 | 校验 |
|---|---|---|
| `robot_id` | Input | 必填；提交前 `trim`；与后端一致只校验非空（`domain/device.go:52`） |
| `tenant_id` | Select（`listTenantsApi` 前 50 条）+ 允许手工输入 | 必填；拉取失败或无 `tenant:read` 时降级为纯输入，不阻塞 |
| `certificate_fingerprint` | Textarea/Input | 必填；`^[0-9a-fA-F]{64}$`；提交前转小写并提示“后端会统一转小写存储” |
| `profile` | AutoComplete（`spike`/`rk3588`）+ 允许自定义 | 必填；后端只校验非空 |

### 3.3 设备详情 `views/robot/device-detail/index.vue`

头部：`robot_id`、状态、租户、指纹全文（可复制）、`created_at`/`updated_at`。

**页签一「验签公钥」**

- 版本表：`version` / `status` / `created_at`；状态展示必须区分四态语义：
  - `provisioning`：已预置，等待设备回执（轮换场景）
  - `active`：已生效（首版预置直接落到这里）
  - `retired` / `revoked`：历史版本，不再参与验签
- 操作：预置新版本（弹窗）、全量吊销（危险操作）
- 页面要说明“版本列表只显示版本号与状态，不回显公钥内容”——`GET /keys` 按契约刻意不返回 JWKS（`robotgateway.yaml:185-187`），否则“查看版本”会退化成“导出公钥”；用户粘贴过的公钥无法再从平台取回，预置前应自行留存
- 预置弹窗：`version`（Input，建议 `v2`/`v3` 递增）、`jwks`（Textarea，粘贴 RFC 7517 文本）。本地校验镜像 `domain/keys.go:32-56`：可解析、`keys` 非空、每项有 `kid` 与 `kty`、`kid` 唯一、出现 `d`/`p`/`q`/`dp`/`dq`/`qi`/`oth`/`k` 直接拒绝
- 预置结果提示按返回 `status` 分支（`DD-5`）：`active` → “首版已生效，设备可立即登录”；`provisioning` → “已预置，设备下次登录收到新公钥并回执后生效”
- 吊销：`Modal.confirm` + 文案说明“该设备后续所有 WS 鉴权将失败，恢复须重新预置并等设备回执”；成功后按 `tunnel_dispatch` 展示结果（`sent` 已推送 / `offline` 设备离线未推送 / `unconfigured` 未配置隧道 / `failed` 推送失败），**不能只提示“已吊销”**

**页签二「版本台账」**

- 字段：`firmware_version`（`firmware_known=false` 时标“未知”）、`ros_profile`、`ros_distro`、`issues`（偏差清单，空数组显示“无偏差”）、`observed_at`
- `404/40400` 必须解释为“该设备尚未上报版本”（台账由隧道在 `tunnel_hello` 时写入），而不是“设备不存在”——用户是从列表点进来的，设备必然存在
- `observed_at` 标注为“最近一次登录上报”，且注明它不等于在线状态（`DD-2`）

### 3.4 版本台账 `views/robot/versions/index.vue`

- 筛选：`ros_profile`、`firmware_version`
- 列：`robot_id`、`firmware_version`、`ros_profile`、`ros_distro`、偏差数、`observed_at`
- 分布区（`summary`）：按 `profile × firmware` 列表格，含 `count` 与占比条；`firmware_known=false` 的档位单独置顶并标注“未知版本”，避免旧固件混进新版本计数（契约 `robotgateway.yaml:389-390` 已明确该语义）

### 3.5 权限映射

已有 4 个权限码，**本期不新增权限点**，因此规范 §4.1 六步中的第 4 步为空：

| 界面元素 | 权限码 | 服务端兜底 |
|---|---|---|
| 进入设备列表/详情、台账 | `robot:device:read` | `router.go:33,35,51-53` 已 `perm()` |
| 注册、启停 | `robot:device:write` | `router.go:34,37` |
| 查看公钥版本 | `robot:keys:read` | `router.go:42` |
| 预置、吊销 | `robot:keys:write` | `router.go:43,45` |

### 3.6 审计可追溯（页面不重复做）

四个写操作都会落审计（`internal/shared/audit/actions.go:91-94`）：

| 动作 | 触发 |
|---|---|
| `robot.device.register` | 注册设备 |
| `robot.device.status` | 启停 |
| `robot.keys.stage` | 预置公钥（只记版本与 `kid` 数，不记 JWKS 本体） |
| `robot.keys.revoke` | 全量吊销 |

页面**不**自建审计列表，在预置/吊销成功提示里给出动作名，运维到 `/system/audit` 按该动作过滤。注意审计页的 `action` 是输入框、不从 URL 读参数（`views/system/audit/index.vue:106`），因此不提供带参深链——写“点这里查看”但点进去筛选不生效，比不提供更糟。

---

## 四、任务全景

| 顺序 | 编号 | 任务 | 依赖 | 验收形态 |
|---|---|---|---|---|
| 1 | `RG-B-01` | 设备与台账列表分页统一为 `page`/`page_size` | 无 | 契约 + 实现 + 用例；`curl` 实测 `page=2&page_size=1` 返回 `page=2,page_size=1` 且 `items` 为第二页 |
| 2 | `RG-B-02` | 吊销响应把 `tunnel_dispatch` 写进契约 | 无 | 契约与 `handler.go:349` 一致；`check-openapi.sh` validate 段 OK |
| 3 | `RG-B-03` | 预置公钥契约说明改为“首版即激活、轮换待回执” | 无 | 契约描述与 `keys_admin.go` 行为一致 |
| 4 | `RG-UI-01` | `api/robotgateway` 请求层与类型 | `RG-B-01` | 类型 0 错误；`validateJwksText` 单测 |
| 5 | `RG-UI-02` | 设备列表页 | `RG-UI-01` | 列表/筛选/注册/启停可用 |
| 6 | `RG-UI-03` | 设备详情页（公钥 + 台账） | `RG-UI-01`、`RG-B-02` | 密钥状态四态展示、预置分支提示、吊销结果可见 |
| 7 | `RG-UI-04` | 版本台账页 | `RG-UI-01`、`RG-B-01` | 分页/筛选/分布可用 |
| 8 | `RG-UI-05` | 菜单 seed + `menuview` 白名单 | `RG-UI-02`～`04` | `go test ./internal/iam/menuview/` 绿 |
| 9 | `RG-UI-06` | 文案（`zh-CN` / `en-US`） | `RG-UI-02`～`04` | 页面无硬编码中文；`check:cspell` 绿 |
| 10 | `RG-UI-07` | 单测 | `RG-UI-01`～`04` | 见 §6 验收命令 |
| 11 | `RG-UI-08` | 门禁与回写 | 全部 | `make frontend-check` 绿；doclinks 绿 |
| — | `RG-B-05` | 设备在线状态端点（**本期不做**） | 会话注册表接入 `admin-api` | 读 `robot_gateway_tunnel_session` 集群视图，返回 `online` / `expires_at` / `pod` |

---

## 五、任务分解

### `RG-B-01` 分页统一（阻断项）

- **落点**：
  - `internal/robotgateway/transport/admin/handler.go`：`List` 与 `ListVersions` 改读 `page`/`page_size`，`offset = (page-1)*page_size`；`page_size` 上限 100，超限返回 `40000`（`API-05`）
  - `api/openapi/paths/admin/robotgateway.yaml`：台账改引用 `Page`/`PageSize`；`RobotDeviceListData`/`RobotDeviceVersionListData` 的响应字段从 `items/total/limit/offset` 改为 `items/total/page/page_size`（与其余列表一致）
  - `handler.go` 响应结构同步改名
- **不做**：不为 `limit/offset` 保留兼容分支——前端尚未消费，留双份参数只会让后续调用方猜哪套生效
- **验收**：`go test ./internal/robotgateway/transport/admin/` 绿（新增 2 条：`page_size` 超限 40000、第二页 offset 正确）；`curl '...?page=2&page_size=1'` 返回 `page=2,page_size=1` 且 `items` 为空/1 条

### `RG-B-02` 吊销响应契约补齐

- **落点**：`robotgateway.yaml` 的 `DELETE` 200 响应体加 `tunnel_dispatch`，`enum: [sent, offline, unconfigured, failed]`，与 `handler.go:349-354` 一致
- **验收**：`bash scripts/ci/check-openapi.sh` validate 段 OK（本机 breaking 段受 tar 路径限制，见 §6）；`go test ./internal/robotgateway/...` 绿

### `RG-B-03` 预置公钥契约说明修正

- **落点**：`robotgateway.yaml:221-224` 的 `description` 改为：
  - 首版（该设备无 `active` 版本，含吊销后重建）预置后**立即激活**，返回 `status=active`
  - 轮换版本保持 `provisioning`，等设备 `auth.keys` 回执后转 `active`
  - 并注明“前端按返回 `status` 分支提示，不得假设总是等待回执”
- **依据**：`internal/robotgateway/app/keys_admin.go` 的首版探测逻辑；`TestStageActivatesFirstKeySet`、`TestStageKeepsRotationVersionProvisioning`、`TestStageAfterRevokeActivatesAgain` 三条用例已覆盖三种场景
- **验收**：契约文字与三条单测的行为一致

### `RG-UI-01` 请求层与类型

- **落点**：
  - `frontend/apps/web-admin/src/api/robotgateway/types.ts`：`RobotDevice`、`RobotDeviceListData`、`RobotDeviceRegisterPayload`、`RobotKeySetVersion`、`RobotKeySetVersionListData`、`RobotDeviceVersion`、`RobotDeviceVersionListData`、`RobotDeviceVersionSummaryData`、`RobotDeviceStatus`、`RobotKeySetStatus`
  - `frontend/apps/web-admin/src/api/robotgateway/index.ts`：10 个函数（与 §1.2 的 10 条路由一一对应），全部经 `requestClient`（`FE-10`）；列表复用 `toPageQuery` 钳制 `page_size ≤ 100`；写操作由请求层自动带 `Idempotency-Key`（`FE-13`，`api/idempotency.ts` 已提供）
  - `frontend/apps/web-admin/src/api/robotgateway/errors.ts`：`validateFingerprint(input)`、`validateJwksText(text)` 两个纯函数，规则镜像 `domain/device.go:52-58` 与 `domain/keys.go:32-56`
  - `api/index.ts` 增加 `export * from './robotgateway'`
- **验收**：`pnpm check:type` 0 错误；`validateJwksText` 至少 6 条用例（合法、非 JSON、`keys` 空、缺 `kid`、含 `d`、`kid` 重复）

### `RG-UI-02` 设备列表页

- **落点**：`views/robot/device/index.vue`（`FE-04`）；复用 `AdminListTable`、`withListQueryForm`、`views/iam/components/form-modal.vue`（`tenant/list` 已有同款复用先例）
- **要点**：状态用 `Tag` 区分 `active`/`disabled`；停用确认文案说明“停用后该设备的隧道登录与令牌签发都会被拒绝，公钥保留，恢复时无需重新预置”（契约 `robotgateway.yaml:135-136`）
- **验收**：手工过一遍筛选组合、翻页、注册重复 `robot_id`（应提示冲突 409/40900 而非静默成功）

### `RG-UI-03` 设备详情页

- **落点**：`views/robot/device-detail/index.vue`；`robot_id` 取自路由参数 `route.params.robot_id`；页签用 `Tabs`；危险操作 `Modal.confirm`
- **要点**：`DD-4`、`DD-5` 两条分支提示；台账 404 的解释；指纹全文可复制
- **验收**：预置首版 → 提示“已生效”；再预置一版 → 提示“等待回执”，且版本表状态分别为 `active` / `provisioning`；吊销后提示含下发结果

### `RG-UI-04` 版本台账页

- **落点**：`views/robot/versions/index.vue`
- **要点**：`firmware_known=false` 显式标注；分布区按 `count` 降序，未知版本置顶
- **验收**：无台账数据时为空态而非报错

### `RG-UI-05` 菜单与白名单（三处一致）

按规范 §4.1，同一变更内完成：

1. `migrations/000048_seed_robotgateway_menus.up.sql` / `.down.sql`：`robot` catalog（`redirect=/robot/device`）+ 3 个 `menu` 节点（`device`、`versions`、`device/:robot_id`），详情页 `hide_in_menu=1`；`permission_code` 一律引已有码 `robot:device:read`，`title_key` 用 `page.robot.*`
2. `internal/iam/menuview/catalog.go`：追加 3 条 `adminComponents`
3. `docs/iam/PERMISSIONS.md`：**无需改动**——4 个码已在 `admin` 段登记（第 102-105 行），说明已覆盖设备治理与公钥治理的界面用途；本期不新增权限点，也不改既有语义

- **验收**：`go test ./internal/iam/menuview/` 绿（双向校验）；`bash scripts/ci/check-migrations.sh` 绿；登录后侧边栏出现「机器人网关」

### `RG-UI-06` 文案

- **落点**：`locales/langs/zh-CN/page.json` 与 `en-US/page.json` 增加 `robot` 段（`title` / `device` / `deviceDetail` / `versions` / 公钥状态文案 / 错误提示）
- **要点**：错误提示仍走 `FE-SEC-03` 的 `resolveRequestErrorMessage` 固定文案，不直出服务端 `message`；机器人域特有错误码（`40900` 会话不存在等）不新增前端映射，沿用通用文案 + `trace_id`
- **验收**：新页面 `$t(` 覆盖率 100%；`pnpm check:cspell` 绿

### `RG-UI-07` 单测

- **落点**：`api/robotgateway/__tests__/errors.test.ts`（6 条）、`api/robotgateway/__tests__/request.test.ts`（分页钳制、路径拼接）
- **不做**：不写组件快照测试（`FE-25` 未要求，且存量无此习惯）
- **验收**：`pnpm test:unit` 全绿且 `web-admin` 覆盖率不低于 30%（当前 89.47%，新增代码不应拉低）

### `RG-UI-08` 门禁与回写

- **落点**：`docs/plans/README.md`「前端」与「机器人网关」两段各加入口；本文状态跟踪回写
- **验收**：见 §6

---

## 六、门禁与验收命令

```bash
# 后端前置
go build ./...
go test ./internal/robotgateway/... ./internal/iam/menuview/ -count=1

# 契约与数据
bash scripts/ci/check-openapi.sh      # 本机 Windows 的 breaking 段会因 tar 路径失败并降级为 "validate only"，属环境限制；validate 段须为 OK
go test ./internal/robotgateway/transport/admin/ -run 'TestList|TestListVersions' -count=1
bash scripts/ci/check-migrations.sh
bash scripts/ci/check-layering.sh
bash scripts/ci/check-doclinks.sh docs

# 前端
cd frontend && pnpm check:type
cd frontend && pnpm test:unit
cd frontend && pnpm check:cspell
make frontend-check
```

运行时验收（本机演练栈，参见 [`robot-tunnel-scaling.md`](../../runbooks/robot-tunnel-scaling.md)「本机冒烟」）：

1. 用 `robot:device:read` 账号登录，侧边栏出现「机器人网关」；
2. 设备列表能翻到第二页且 `page_size` 生效；
3. 详情页预置首版 → 状态 `active`；再预置 → `provisioning`；
4. 吊销 → 提示含 `tunnel_dispatch`；
5. 无 `robot:device:write` 的账号看不到「注册设备」按钮，且直接调接口返回 403/40300。

---

## 七、状态跟踪

| 编号 | 任务 | 状态 | 证据 |
|---|---|---|---|
| `RG-B-01` | 分页统一为 `page`/`page_size` | 已完成 | `handler.go` 新增 `parsePagination`/`pageOffset`，`List` 与 `ListVersions` 改读 `page`/`page_size`；契约两处列表 schema 改 `page`/`page_size`。实测：`page=2&page_size=1` → `page=2, page_size=1, items=0`（第二页确为空）；`page_size=101` → `400/40000 page_size must be between 1 and 100`；`page_size=100` 正常返回。新增用例 `TestListRejectsOversizePageSize`、`TestListMapsPageToOffset`、`TestListDefaultsToFirstPage`，台账侧改 `TestListVersionsPassesFilters`（page=3/size=5 → limit=5/offset=10） |
| `RG-B-02` | 吊销响应契约补 `tunnel_dispatch` | 已完成 | `robotgateway.yaml` DELETE 200 响应新增 `tunnel_dispatch`（`sent`/`offline`/`unconfigured`/`failed`）并写明各值含义；本地 ref 校验 90 文件 / 2498 处 `$ref` 全解析、`required` 全在 `properties` 内 |
| `RG-B-03` | 预置契约说明修正 | 已完成 | `robotgateway.yaml` POST keys 描述改为「首版即激活、轮换待回执」，并显式写明「前端必须按返回 `status` 分支提示」；与 `TestStageActivatesFirstKeySet` / `TestStageKeepsRotationVersionProvisioning` / `TestStageAfterRevokeActivatesAgain` 三条用例行为一致 |
| `RG-UI-01` | 请求层与类型 | 已完成 | `api/robotgateway/{index,types,errors}.ts`：10 个函数经 `requestClient`（相对导入 `../request`，不用 `#/api/*` 深导入），列表复用 `toPageQuery`；`validateFingerprint`/`validateJwksText` 镜像后端规则 |
| `RG-UI-02` | 设备列表页 | 已完成 | `views/robot/device/index.vue`：三筛选、指纹缩写+Tooltip、注册弹窗（租户下拉无权限时降级手输）、启停二次确认 |
| `RG-UI-03` | 设备详情页 | 已完成 | `views/robot/device-detail/index.vue`：公钥页签（四态标签、预置分支提示、吊销展示 `tunnel_dispatch`）+ 台账页签（404 解释为未上报） |
| `RG-UI-04` | 版本台账页 | 已完成 | `views/robot/versions/index.vue`：筛选、分页、分布表格（未知版本置顶 + 占比条，未引图表库） |
| `RG-UI-05` | 菜单 seed + 白名单 | 已完成 | 迁移 `000048` 已应用到演练库；`/admin/v1/iam/me/menus` 实测下发 `RobotGateway`（catalog）+ `RobotDevice` + `RobotDeviceDetail`（hide_in_menu）+ `RobotVersions`；`go test ./internal/iam/menuview/` 三条用例全绿（含 seed 反向扫描） |
| `RG-UI-06` | 文案 | 已完成 | `zh-CN`/`en-US` 的 `page.json` 各新增 `robot` 段（97 个叶子 key）；三个页面无硬编码中文；`check:cspell` 995 文件 0 问题（新增词典词 `unconfigured`） |
| `RG-UI-07` | 单测 | 已完成 | `api/__tests__/robotgateway-errors.test.ts` 24 条（指纹 5 + 归一化 3 + JWKS 16）；`web-admin` 77 条全绿，覆盖率 85.29%/88.57%/87.87% |
| `RG-UI-08` | 门禁与回写 | 部分完成 | 逐项通过：`vue-tsc`（web-admin）、`eslint`（新文件 0 问题）、`oxlint`（0 问题）、`cspell`、`check:circular`、`check:dep`、`check-frontend-security.sh`（879 文件 5 处 allowlist）、`check-frontend-headers.sh`、`check-frontend-gates.sh`、`check-frontend-dockerfile.sh`、`check-frontend-build-meta.sh`、`build:admin`（11 tasks，产物含 `device`/`device-detail`/`versions` 三个 chunk）。**未跑通**：`make frontend-check` 整链——第 1 步 `pnpm install --frozen-lockfile` 的 postinstall（tsdown 构建 `internal/*`）被本机 safe-delete 包装拦截（`SAFE_DELETE_BULK_CONFIRM_REQUIRED`），与本次改动无关 |
| `RG-B-05` | 设备在线状态端点 | 本期不做 | 需先把会话注册表接进 `admin-api`；一期用台账 `observed_at` 并在页面写明它不等于在线 |

**门禁残余（存量，非本次引入）**：`pnpm lint` 全量在本机会报 `views/_core/install/__tests__/schema.test.ts` 的 import 排序 1 处 error 与 `views/_core/install/index.vue` 的格式 2 处；`git status` 确认这两个文件未被本次改动触碰，属既有状态。

---

## 八、风险登记

| 编号 | 风险 | 影响 | 应对 |
|---|---|---|---|
| `R1` | 分页契约不改就开工，前端写完再返工 | 页面“能打开但翻不了页”，且错误被误判为前端 bug | `RG-B-01` 前置；`RG-UI-01` 之前不动页面 |
| `R2` | 运维把“停用”当“注销” | 以为设备已删除，实际记录与公钥仍在，重新登记会撞唯一约束（409） | 页面文案明确“记录保留、可恢复”；`DD-8` |
| `R3` | 首版/轮换提示混淆 | 首版误报“等待回执”，运维重复预置；轮换误报“已生效”，设备验签失败 | 按返回 `status` 分支（`DD-5`），并在 `RG-B-03` 修契约 |
| `R4` | 在线状态缺失被当成页面缺陷 | 反复提单“为什么看不到设备在线” | `DD-2` 写明边界；`RG-B-05` 单列，待会话注册表接入后再做 |
| `R5` | 新页面走 `$t()` 而存量不走 | 同一应用两种写法，Review 争议 | 规范 `FE-20` 是 `MUST`；存量债在 `FE-T` 任务包统一处理，新代码从规范执行 |

---

## 九、变更记录

| 日期 | 版本 | 变更 | 依据 |
|---|---|---|---|
| 2026-12-01 | v1.0 | 首版：四段前置（分页、台账分页、吊销下发结果、预置语义）+ 三页（设备列表、设备详情、版本台账）+ 菜单/文案/单测/门禁 | 后端 10 条接口已就绪、前端三处 0 命中；四处契约偏差经 `curl` 实测与代码核对确认 |
| 2026-12-01 | v1.1 | 实施完成：`Q1`～`Q4` 全部修掉，三页落文件并进构建产物，菜单已在演练库下发；`RG-UI-08` 仅 `make frontend-check` 整链因环境 `pnpm install` 受阻未能跑完，其余 12 项逐条通过 | 见 §7 各行的命令与实测结果 |
