# 配置中心管理台接口与字段设计（web-config）

> **状态**：已评审通过（2026-12-09），生效中。
> **适用范围**：`frontend/apps/web-config` 五个页面（概览、配置项、发布单、审计；版本历史并入配置项抽屉）所需的配置台接口 `/config/v1/*` 与审计查询 `/admin/v1/audit/events`，以及配置台登录鉴权与超级管理员引导（§9）。
> **承载进程**：目标态由 **config-api 控制台面**承载上述接口与登录接口，admin-api 不再注册配置管理路由；其它服务取配置的方式不变（§9.1）。
> **效力**：前端联调与后端改造的依据。与 [配置中心规划与评审](../../plans/configcenter/config-center-plan.md) §6.7「M0 冻结契约」冲突的条目已在本文拍板，实施时按 §7 同步修订 OpenAPI 与规划文档。
> **关联**：OpenAPI `api/openapi/config.yaml`、`api/openapi/paths/config/configcenter.yaml`、`api/openapi/schemas/config/configcenter.yaml`；后端路由 `internal/configcenter/transport/admin/router.go`；前端 mock `frontend/apps/web-config/src/api/configcenter/*`；设计稿 `designs/config-center/config-center.pen`（Spec 帧）。

## 0. 结论摘要

1. 前端共需要 25 个配置业务接口：**8 个后端现成可用**，**16 个路径保留但要补字段或改校验**，**1 个新增**（概览聚合，可选，也可由列表接口拼装）；另有 **4 个废弃**（发布单与密钥的送审 / 审批）。此外配置台需要 8 个登录鉴权接口（§4 A1～A8，复用 identity / iam）。ID 统一改为 JSON 字符串后，全部配置接口的 ID 字段类型都会变（§2.3）。
2. 产品已拍板「配置相关不设审批流」，保留审计、配置项历史版本、发布单快照回滚。后端的 `submit` / `approve` 链路与 `pending_review` / `approved` 状态需收敛，这是**破坏性契约变更**。
3. 四处语义差异必须先对齐，否则联调必出错：
   - 配置项列表不返回值，但列表页逐行行内编辑值；
   - 回滚接口路径里的 `{id}` 是**回滚目标**（历史快照），前端按钮挂在**当前生效单**上；
   - 密钥轮换后端只收明文，前端按算法分三种（自动生成 / 生成密钥对 / 上传文件）；
   - 审计查询要求时间窗必填、动作精确匹配；页面需补时间范围筛选（默认最近 7 天），且只看配置中心动作。
4. 写操作的「原因」只服务审计留痕，统一走请求体的 `reason` 字段（§2.6）。
5. 配置管理与配置台登录迁入 config-api，复用 identity 统一认证；首个账号由环境变量引导，首登强制改密后成为全平台唯一、不可修改的超级管理员（§9）。原「固定账号 + 演练口令」的 identity 引导下线，但「创建首个账号」的事务逻辑仍需要，改为参数化后由 config-api 调用（§9.5）。

## 1. 页面与接口映射

| 页面 / 浮层 | 触发 | 接口 |
|---|---|---|
| 概览 | 进入页面 | 统计卡片：§4 #23（可选），或由 #1、#3、#14、#11 的 `total` 拼装 |
| 配置项 · 命名空间条 | 进入页面 | #1 命名空间列表 |
| 配置项 · 列表 | 进入、切换环境 / 命名空间、查询 | #2 声明键、#3 配置项列表、#14 密钥列表（并行） |
| 配置项 · 行内保存 | 点「保存」 | #6 更新值（带 `expected_version`） |
| 配置项 · 开关抽屉（480） | 点开关行 | 无新读取；保存走 #6 |
| 配置项 · JSON 编辑（弹窗） | 点「编辑 JSON」 | 保存走 #6 |
| 配置项 · 新建配置键（480 抽屉） | 点「新建配置键」 | #2 选未登记的声明键 → #4 创建 |
| 配置项 · 版本抽屉（480） | 点行内「版本」 | #8 版本列表；查看 #9；归档 #7 |
| 配置项 · 冲突弹窗（420） | #6 返回 `40900` | 「查看变更」重新拉 #3 |
| 配置项 · 密钥抽屉（480，四页签） | 点密钥行 / 「更多」 | #15 详情、#16 版本、#18 授权、#21 访问 |
| 密钥 · 轮换弹窗（420） | 点「轮换 / 轮换密钥对 / 上传凭据」 | #17 轮换 |
| 密钥 · 新增授权弹窗（420） | 页签「授权」点「新增授权」 | #19 新增授权 |
| 密钥 · 吊销授权 | 授权行点「吊销」 | #20 吊销授权 |
| 发布单 · 列表 | 进入、筛选 | #11 发布单列表 |
| 发布单 · 新建（800 宽弹窗） | 点「新建发布单」 | #2、#3（候选项）→ #10 创建 |
| 发布单 · 详情抽屉 | 点行 | #12 详情 |
| 发布单 · 发布确认（420） | 草稿行点「发布」 | #13 发布 |
| 发布单 · 回滚（420，原因必填） | 生效行点「回滚」 | #11 查回滚目标 → #13b 回滚 |
| 审计 | 进入、筛选 | #22 审计事件查询 |

## 2. 通用约定

### 2.1 响应信封

沿用全局信封，不另造：

```json
{ "code": 0, "message": "ok", "data": {}, "trace_id": "7f3a9c2e..." }
```

- 列表 `data` 统一为 `{ items, total, page, page_size }`。不分页的小列表（命名空间、声明键、授权）至少返回 `{ items, total }`。
- 前端只认 `code` 和 `trace_id`，**不把 `message` 原文画进界面**；失败提示是固定中文短句加缩短的 `trace_id`。

### 2.2 分页

- 请求 `page`（从 1 起）、`page_size`（默认 20，可选 20 / 50 / 100，上限 100，超过返回 `40000`）。
- **例外（已定）**：配置项页一次拉某命名空间下**全部**配置项与密钥，合并成分组树后在前端分页，不改服务端分页。单命名空间配置键可能超过 100 个，因此 #3、#14 在同时给出 `env` 与 `namespace` 时支持 `all=true`：忽略 `page` / `page_size`，一次返回该命名空间全部记录（`total` 为实际条数）。服务端设防滥用硬上限 **5000 条**（已定），超出返回 `40000`，不受 100 条上限约束。

### 2.3 时间与编码

- 时间字段一律 RFC 3339 UTC 字符串（如 `2026-12-07T08:20:00.000Z`），前端按 Asia/Shanghai 显示到分钟。
- 主键是雪花 ID，**JSON 中一律以字符串传输（已定，§7 第 17 项已落地）**，与 iam、tenant、notification 等域一致。配置台契约 `4.0.0` / 内部面 `2.0.0`：雪花 ID 为 `type: string`；乐观锁 `version`、`release_no`、`item_version`、指针版本等计数仍为 integer。

### 2.4 错误码

复用规划附录 B，不新增：

| code | HTTP | 含义 | 前端处理 |
|---|---|---|---|
| `40000` | 400 | 参数错误 / 校验失败 | 停在原处，保留已填内容，字段级提示 |
| `40100` | 401 | 未登录 / 会话过期 | 弹登录过期框，不丢当前页 |
| `40300` | 403 | 无权限 | 整页 403 或隐藏按钮 |
| `40400` | 404 | 资源不存在 | 轻提示并刷新列表 |
| `40900` | 409 | 乐观锁冲突 / 状态冲突 / 发布指针 CAS 失败 | 打开冲突弹窗，主动作「查看变更」 |
| `42900` | 429 | 限流 | 按钮进入倒计时 |
| `50000` | 500 | 内部错误 | 固定短句 + trace_id |
| `50300` | 503 | 依赖不可用（KMS、config-api） | 固定短句 + trace_id |

> 前端 mock 目前用 `error.code === 'conflict'` 判断冲突，接真实接口时改为判断 `code === 40900`。

### 2.5 权限码

| 权限码 | 用途 |
|---|---|
| `config:read` | 命名空间、声明键、配置项、版本、发布单读 |
| `config:write` | 配置项创建 / 改值 / 归档，发布单创建 / 取消 |
| `config:publish` | 发布、回滚 |
| `config:secret:read` | 密钥元数据、版本、授权、访问记录读 |
| `config:secret:write` | 密钥轮换、授权、吊销授权 |
| `audit:read` | 审计页（审计域通用查询接口） |
| `config:console:access`（新增） | 登录配置台；无此码不签发令牌（§9.2） |

- 无权限的按钮**直接不渲染**，不画禁用态。前端从当前用户权限码列表判断。
### 2.6 写操作原因

- 回滚、密钥轮换、新增授权、归档、吊销授权必须带原因；原因为空前端不可提交，后端也要校验（返回 `40000`）。
- 字段统一叫 `reason`（必填，1～500 字符，去首尾空白后非空）。后端现有接口用的是 `comment`，改造期**同时接受 `comment`**，两者都有时以 `reason` 为准，一个版本后移除 `comment`。
- 原因只写入审计事件 `reason` 字段，不进业务表、不回显到列表。

### 2.7 乐观锁

- 配置项改值、状态迁移带 `expected_version`（取自列表或详情的 `version`）。不一致返回 `40900`，**不静默覆盖**。
- 发布、回滚可带 `expected_pointer_version`。前端当前不持有指针版本，可不传，由服务端按当前指针做 CAS；CAS 失败同样返回 `40900`。

### 2.8 敏感信息

- 配置项接口永不返回 `sensitive=true` 项的 `value`；敏感值必须走密钥子域。
- 密钥接口永不返回明文、密文、`nonce`、`wrapped_dek`、`kek_key_id`；只返回指纹、版本、算法、状态与时间。
- 审计事件的 `reason` / `attrs` 不得包含明文。

### 2.9 快照 schema_version 与值哈希

- 内部拉取与本地灾备快照 JSON **必填** `schema_version`（本期恒为 `2`）。`Values` 为 `map[string]json.RawMessage`（原生 JSON，非字符串包一层）。
- 缺失或小于 2：客户端丢弃本地缓存并重新拉取；不把旧 `map[string]string` 解读为 typed 值。
- 迁移 `000066` 将 `value_text` 转为 `value_json` 后，**历史行的 `value_hash` 仍可能是旧文本哈希**；Task 3 对 legacy 展示串的过渡兼容在 `schema_version=2` 后已结束。快照 Load / 发布组装 **必须** 按 `ValueJSON` 重算条目哈希与 `snapshot_hash`，禁止照抄存量 `value_hash`。部署后仍建议对受影响 env/namespace **重新发布或重建生效快照**，把 release 行落成 canonical 哈希；顺序见 [config-center runbook](../../runbooks/config-center.md#原生-json-值模型schema_version2)。

## 3. 枚举

| 枚举 | 取值 | 中文 | 说明 |
|---|---|---|---|
| `env` | `local` `dev` `test` `staging` `prod` | 同值 | 顶部环境切换 |
| `value_type` | `string` `int` `number` `bool` `duration` `json` `array` `map` `object` | 字符串 / 整数 / 小数 / 开关 / 时长 / 开放 JSON / 数组 / 映射 / 对象 | 决定行内控件，见下方控件表；复合类型约束见声明键字段 |
| `reload_mode` | `hot` `startup` | 热更 / 需重启 | 新建发布单的「生效方式」列与影响面统计 |

配置值统一为**原生 JSON**（非二次转义字符串）：标量按字面量（`string`/`duration` → JSON string；`int`/`number` → JSON number；`bool` → JSON boolean）；`array`/`map`/`object`/`json` 为对应 JSON 结构。`value_hash` = `SHA-256(canonical JSON 字节)`（对象键字典序、无多余空白）。快照线协议必填 `schema_version=2`（见 §2.9）。

| `value_type` | 配置台控件 | 提交形态 |
|---|---|---|
| 标量（`string`/`int`/`number`/`bool`/`duration`） | 沿用现有行内控件；有 `enum` 时下拉 | 原生 JSON 字面量 |
| `json` | 代码弹窗 | 解析后的 JSON 文档 |
| `array` | 列表编辑器（按 `element_type`）；增删排序；`unique_items` 前端拦截 | JSON 数组 |
| `map` | 键值表；禁空键 | JSON 对象 |
| `object` | 按 `object_fields[]` 固定表单；required 标星 | 仅已知字段的 JSON 对象 |
| 配置项 `status` | `draft` `active` `deprecated` `archived` | 草稿 / 生效 / 废弃 / 归档 | 迁移见 §6.12 |
| 发布单 `status`（目标态） | `draft` `active` `superseded` `rolled_back` `cancelled` | 草稿 / 已生效 / 已替换 / 已回滚 / 已取消 | `pending_review` `approved` `rejected` 下线 |
| 发布 `strategy` | `all` | 全量 | 灰度为 P1，本期只有全量 |
| 密钥 `status` | `draft` `active` `revoked` `destroyed` `cancelled` | 草稿 / 生效 / 已吊销 / 已销毁 / 已取消 | `pending_review` `rejected` 不再产生；存量转 `cancelled` |
| 密钥版本 `status` | `active` `grace` `revoked` `destroyed` | 生效 / 宽限 / 已吊销 / 已销毁 | 轮换后旧版本进入 `grace` |
| 密钥 `algorithm` | `random-bytes` `rsa-pem` `fcm-sa-json` | 随机字节 / RSA 密钥对 / FCM 服务账号 | 决定轮换弹窗形态，见 §6.8 |
| 审计 `outcome` | `success` `failure` 等（以审计域为准） | 成功 / 失败 | 前端只区分成功与否 |

> 前端发布单状态筛选当前只列 草稿 / 已生效 / 已回滚 / 已取消，需补「已替换」（`superseded`）的标签，否则列表里会出现英文原值。

## 4. 接口清单

「现状」列含义：**已有** 可直接用；**需改** 路径保留但要补字段或改校验；**新增**；**废弃**。

| # | 方法 | 路径 | 权限 | 用途 | 现状 |
|---|---|---|---|---|---|
| 1 | GET | `/config/v1/namespaces` | `config:read` | 命名空间列表与键数量 | 需改：补 `title` |
| 2 | GET | `/config/v1/namespaces/{namespace}/keys` | `config:read` | 代码声明的配置键（元数据） | 需改：补 `group`、`related_keys` |
| 3 | GET | `/config/v1/items` | `config:read` | 配置项分页列表 | 需改：支持 `keyword`；支持 `include_value=true` 返回非敏感值；支持 `all=true` 整命名空间返回 |
| 4 | POST | `/config/v1/items` | `config:write` | 新建配置键（首版本） | 已有 |
| 5 | GET | `/config/v1/items/{id}` | `config:read` | 配置项详情（含当前值） | 已有 |
| 6 | PUT | `/config/v1/items/{id}` | `config:write` | 改值，追加新版本 | 已有 |
| 7 | POST | `/config/v1/items/{id}/transition` | `config:write` | 状态迁移（含归档） | 需改：补 `reason` |
| 8 | GET | `/config/v1/items/{id}/versions` | `config:read` | 版本历史 | 需改：列表返回非敏感 `value`（对比用） |
| 9 | GET | `/config/v1/items/{id}/versions/{version}` | `config:read` | 单版本详情 | 已有 |
| 10 | POST | `/config/v1/releases` | `config:write` | 创建发布单（草稿） | 已有 |
| 11 | GET | `/config/v1/releases` | `config:read` | 发布单分页列表 | 需改：补 `item_count` |
| 12 | GET | `/config/v1/releases/{id}` | `config:read` | 发布单详情（含成员） | 需改：`reviews` 字段下线 |
| 13 | POST | `/config/v1/releases/{id}/publish` | `config:publish` | 发布，切换生效指针 | 需改：允许从 `draft` 直接发布 |
| 13b | POST | `/config/v1/releases/{id}/rollback` | `config:publish` | 回滚到 `{id}` 指向的历史快照（可选任意历史快照） | 需改：`reason` 必填；下线 `break_glass` |
| 13c | POST | `/config/v1/releases/{id}/cancel` | `config:write` | 取消草稿 | 已有（前端暂未接入，见 §8） |
| — | POST | `/config/v1/releases/{id}/submit` | `config:write` | 送审 | **废弃** |
| 14 | GET | `/config/v1/secrets` | `config:secret:read` | 密钥元数据列表 | 需改：补 `algorithm`、`last_rotated_at`；支持 `all=true` |
| 15 | GET | `/config/v1/secrets/{id}` | `config:secret:read` | 密钥详情 | 需改：同 #14 |
| 16 | GET | `/config/v1/secrets/{id}/versions` | `config:secret:read` | 密钥版本元数据 | 已有 |
| 17 | POST | `/config/v1/secrets/{id}/rotate` | `config:secret:write` | 轮换 | 需改：按算法支持生成 / 明文 / 文件三种来源；文件走 `multipart/form-data` |
| 18 | GET | `/config/v1/secrets/{id}/grants` | `config:secret:read` | 服务授权列表 | 需改：只返回未吊销授权 |
| 19 | POST | `/config/v1/secrets/{id}/grants` | `config:secret:write` | 新增授权 | 需改：补 `reason` |
| 20 | POST | `/config/v1/secrets/{id}/grants/{grant_id}/revoke` | `config:secret:write` | 吊销授权 | 需改：`reason` 必填 |
| 21 | GET | `/config/v1/secrets/{id}/accesses` | `config:secret:read` | 解析访问记录 | 已有 |
| — | POST | `/config/v1/secrets/{id}/submit` | `config:secret:write` | 送审 | **废弃** |
| — | POST | `/config/v1/secrets/{id}/approve` | `config:secret:approve` | 审批 | **废弃** |
| 22 | GET | `/admin/v1/audit/events` | `audit:read` | 审计事件查询 | 需改：支持 `action_prefix`、`resource_keyword`、`actor_name`；返回 `actor_name`；见 §6.11 |
| 23 | GET | `/config/v1/overview` | `config:read` | 概览统计 | **新增（可选）** |

> 后端已有但本期页面不用的接口（`POST /secrets`、`/secrets/{id}/revoke`、`/secrets/{id}/versions/{version}/activate`）保持不动，不在本文展开。

登录鉴权接口（config-api 控制台面，复用 identity / iam 现有 handler，路径与 admin-api 一致）：

| # | 方法 | 路径 | 鉴权 | 用途 | 现状 |
|---|---|---|---|---|---|
| A1 | POST | `/admin/v1/auth/login` | 匿名 | 账号密码登录；需改密时返回 `password_change_ticket`，需 MFA 时返回 MFA 票据 | 需改：签发前校验配置台登录权限（§9.2） |
| A2 | POST | `/admin/v1/auth/password/change` | 票据或 Bearer | 无 `Authorization` 时按强制改密票据完成首登改密；带 Bearer 为自助改密 | 已有（config-api 侧装配） |
| A3 | POST | `/admin/v1/auth/refresh` | 刷新令牌 | 续期 | 需改：在配置台刷新时复核准入权限 |
| A4 | POST | `/admin/v1/auth/logout` | Bearer | 登出当前会话 | 已有 |
| A5 | POST | `/admin/v1/auth/mfa/setup`、`/mfa/verify` | 票据或 Bearer | MFA 绑定与两步校验（根账号沿用全局策略） | 已有 |
| A6 | GET | `/admin/v1/me` | Bearer | 当前账号资料（顶栏头像、昵称） | 已有 |
| A7 | GET | `/admin/v1/iam/me/permissions` | Bearer | 当前权限快照；前端据此渲染按钮与菜单 | 已有 |
| A8 | GET / DELETE | `/admin/v1/auth/sessions`、`/sessions/{id}` | Bearer | 我的会话（个人中心） | 已有 |

账号、角色、授权的管理接口（`/admin/v1/auth/accounts/*`、`/admin/v1/iam/*`）**不在** config-api 暴露，仍只在 admin 端维护。

## 5. DTO / VO 字段说明

约定：「必」= 请求必填 / 响应必有；「选」= 可选或可能为 `null`。「状态」列标 **新增** 的字段为后端需补。

### 5.1 NamespaceVO（#1）

| 字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `namespace` | string | 必 | 命名空间编码，如 `platform` | |
| `title` | string | 必 | 中文名，如「通知通道」；命名空间条的悬浮提示 | **新增** |
| `key_count` | int | 必 | 该命名空间已登记配置项 + 密钥数 | |

### 5.2 DeclaredKeyVO（#2）

代码里声明的配置键清单，是配置项页的元数据来源，也是「新建配置键」的候选来源。

| 字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `key` | string | 必 | 完整键名，如 `notification.channels.email.from` | |
| `group` | string | 必 | 分组，列表树按它折叠；缺省取 `key` 最后一个点之前的部分 | **新增** |
| `value_type` | enum | 必 | 见 §3（含 `array` / `map` / `object`） | |
| `default` | any (JSON) | 选 | 代码默认值（typed JSON）；敏感键省略；开关抽屉展示 | |
| `description` | string | 必 | 中文说明，列表第二行与校验提示用 | |
| `owner` | string | 必 | 负责团队 | |
| `reload_mode` | enum | 必 | `hot` / `startup` | |
| `hot_whitelist` | bool | 必 | 是否在热更白名单（ADR-0015） | |
| `sensitive` | bool | 必 | 为真时不得作为普通配置项创建 | |
| `required` | bool | 必 | 必填键 | |
| `deprecated` | bool | 必 | 已废弃声明 | |
| `enum` | string[] | 选 | 枚举可选值；有值时行内渲染下拉 | |
| `related_keys` | string[] | 选 | **开关的关联键**：本键为 `bool` 且值为 `true` 时，这些键必须非空。见 §6.3 | **新增** |
| `element_type` | enum | `array` 必 | 元素标量类型：`string`/`int`/`number`/`bool`/`duration` | **新增** |
| `unique_items` / `min_items` / `max_items` | bool / int | 选 | 仅 `array` | **新增** |
| `map_value_type` | enum | `map` 必 | 映射值标量类型（键恒为 string） | **新增** |
| `min_keys` / `max_keys` | int | 选 | 仅 `map` | **新增** |
| `object_fields` | object[] | `object` 必 | 子字段：`name`、`value_type`、`required` 及标量约束；本期不嵌套 array/map/object | **新增** |

### 5.3 配置项

#### ConfigItemVO（#3 #5 #6 #7）

| 字段 | 类型 | 必 | 说明 |
|---|---|---|---|
| `id` | id | 必 | 主键 |
| `env` | enum | 必 | 环境 |
| `namespace` | string | 必 | 命名空间 |
| `key` | string | 必 | 键名，等宽显示 |
| `value_type` | enum | 必 | 值类型 |
| `description` | string | 必 | 说明 |
| `owner` | string | 必 | 负责人 |
| `status` | enum | 必 | 见 §3 |
| `current_version` | int | 必 | 当前值的版本号（版本抽屉标「当前」用） |
| `version` | int | 必 | **乐观锁版本**，改值、迁移时作为 `expected_version` 回传；与 `current_version` 不是一回事 |
| `sensitive` | bool | 必 | 为真时不返回 `value` |
| `expires_at` | time | 选 | 开关到期时间；`null` 表示永久开关 |
| `value` | any (JSON) | 选 | 当前值（原生 JSON）。详情必返回（非敏感）；**列表仅在 `include_value=true` 时返回** |
| `value_hash` | string | 选 | 当前值哈希（canonical JSON 的 SHA-256；展示可加 `sha256:` 前缀），版本抽屉与发布单成员展示 |
| `created_by` / `updated_by` | string | 必 | 操作人 |
| `created_at` / `updated_at` | time | 必 | 时间 |

#### ConfigItemListQuery（#3）

| 参数 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `env` | enum | 必 | | |
| `namespace` | string | 必 | | |
| `status` | enum | 选 | | |
| `keyword` | string | 选 | 匹配 `key` 或 `description`，大小写不敏感，≤ 64 字符 | **新增** |
| `include_value` | bool | 选 | 为真时返回非敏感项的 `value` 与 `value_hash`；默认假 | **新增** |
| `page` / `page_size` | int | 选 | | |

#### ConfigItemCreateDTO（#4）

| 字段 | 类型 | 必 | 校验 |
|---|---|---|---|
| `env` | enum | 必 | 取页面当前环境 |
| `namespace` | string | 必 | 取页面当前命名空间 |
| `key` | string | 必 | 必须是该命名空间已声明且未登记的键；`sensitive=true` 的键拒绝（`40000`，提示走密钥） |
| `value` | any (JSON) | 选 | 按声明的 `value_type` / 复合约束 / `enum` 校验；缺省取声明 `default` |
| `description` | string | 选 | 缺省取声明说明 |
| `owner` | string | 选 | 缺省取声明 owner |
| `status` | enum | 选 | 缺省 `active` |
| `expires_at` | time | 选 | 仅开关类有意义 |
| `change_summary` | string | 选 | 首版本摘要，缺省「首次登记」 |

响应：ConfigItemVO（HTTP 201）。同 `env + namespace + key` 已存在返回 `40900`。

#### ConfigItemUpdateDTO（#6）

| 字段 | 类型 | 必 | 校验 |
|---|---|---|---|
| `value` | any (JSON) | 必 | 按 `value_type` 校验：标量为原生 JSON 字面量；`duration` 为 Go duration 字符串（如 `"10s"`）；`array`/`map`/`object` 按声明约束；`json` 可解析；有 `enum` 时必须命中；空集合 `[]`/`{}` 为合法显式值 |
| `expected_version` | int | 必 | 前端始终传 |
| `change_summary` | string | 选 | 前端默认「保存配置值」 |

响应：ConfigItemVO（含新 `value`、`version`、`current_version`）。

#### ConfigItemTransitionDTO（#7）

| 字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `to` | enum | 必 | 目标状态；本期前端只用 `archived` | |
| `expected_version` | int | 必 | | |
| `reason` | string | 归档时必 | 写入审计 | **新增** |

### 5.4 ConfigItemVersionVO（#8 #9）

| 字段 | 类型 | 必 | 说明 |
|---|---|---|---|
| `id` | id | 必 | |
| `item_id` | id | 必 | |
| `version` | int | 必 | 版本号，倒序 |
| `value_hash` | string | 必 | 前端缩写显示 `sha256:9c…ab`（canonical JSON 哈希） |
| `value` | any (JSON) | 选 | 非敏感项返回（原生 JSON）；版本抽屉的「查看 / 对比」弹窗用。**列表需返回** |
| `change_summary` | string | 必 | 变更摘要 |
| `created_by` | string | 必 | 作者 |
| `created_at` | time | 必 | |

### 5.5 发布单

#### ConfigReleaseVO（#10 #11 #12 #13 #13b）

| 字段 | 类型 | 必 | 说明 |
|---|---|---|---|
| `id` | id | 必 | |
| `env` / `namespace` | | 必 | |
| `release_no` | int | 必 | 同 env + namespace 内单调递增，前端显示 `R-{release_no}` |
| `name` | string | 必 | 发布名称 |
| `description` | string | 必 | 说明，可空串 |
| `status` | enum | 必 | 见 §3 目标态 |
| `strategy` | enum | 必 | 本期恒为 `all` |
| `snapshot_hash` | string | 必 | 快照哈希 |
| `snapshot_size` | int | 必 | 快照字节数 |
| `based_on_release_id` | id | 选 | 回滚产生的发布单指向被恢复的快照 |
| `created_by` | string | 必 | |
| `published_at` | time | 选 | 发布时间 |
| `created_at` / `updated_at` | time | 必 | 列表「更新时间」列 |
| `item_count` | int | 必 | 成员条数；列表「条目」列直接读取（**新增**，已定） |
| `items` | ReleaseItemVO[] | 详情必 | 列表接口不返回；前端改读 `item_count`，不再用 `items.length` |

以下字段随审批流下线，前端不再读取：`submitted_by`、`approved_by`、`approved_at`、`reviews`。`target_rule_json`、`snapshot_key_id`、`snapshot_signature` 保留，前端不展示。

#### ReleaseItemVO

| 字段 | 类型 | 说明 |
|---|---|---|
| `item_id` | id | 配置项 ID |
| `item_version` | int | 快照引用的版本 |
| `config_key` | string | 冗余键名，便于展示 |
| `value_hash` | string | 该版本值哈希 |

#### ReleaseListQuery（#11）

`env`（必）、`namespace`（选）、`status`（选）、`keyword`（选，匹配名称与说明）、`page`、`page_size`。

#### ReleaseCreateDTO（#10）

| 字段 | 类型 | 必 | 校验 |
|---|---|---|---|
| `env` / `namespace` | | 必 | 取弹窗内选择 |
| `name` | string | 必 | 1～64 字符 |
| `description` | string | 选 | ≤ 500 字符 |
| `strategy` | enum | 选 | 缺省 `all` |
| `entries` | `{item_id, item_version}[]` | 必 | 至少 1 条；每个 `item_id` 必须属于同 env + namespace，`item_version` 必须存在；同一 `item_id` 不可重复 |

前端勾选配置项时，`item_version` 取该项的 `current_version`。响应：ConfigReleaseVO（201，`status=draft`）。

#### ReleasePublishDTO（#13）

| 字段 | 类型 | 必 | 说明 |
|---|---|---|---|
| `expected_pointer_version` | int | 选 | 不传则服务端按当前指针 CAS |

请求体可为空。前端发布前弹 420 确认框，这是确认而非审批。

#### ReleaseRollbackDTO（#13b）

| 字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `reason` | string | 必 | 回滚原因，写审计 | **新增**（兼容 `comment`） |
| `expected_pointer_version` | int | 选 | | |

`break_glass` / `break_glass_reason` 随审批流**下线**（已定）：无审批后回滚本就直接生效，破玻璃没有可绕过的环节。改造期后端忽略这两个字段，一个版本后传入返回 `40000`。

路径 `{id}` 是**要恢复到的历史发布单**，不是当前生效单，可为同 env + namespace 下任意曾发布过的快照，见 §6.7。

### 5.6 密钥

#### ConfigSecretVO（#14 #15）

| 字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `id` | id | 必 | | |
| `env` / `namespace` | | 必 | | |
| `name` | string | 必 | 如 `notification.smtp.password`；列表显示最后一段 | |
| `description` | string | 必 | | |
| `owner` | string | 必 | 负责人 | |
| `status` | enum | 必 | | |
| `algorithm` | enum | 必 | 决定轮换形态与按钮文案 | **新增**（现状只在版本上有） |
| `active_version` | int | 选 | `null` 视为「未配置」，列表标黄 | |
| `version` | int | 必 | 乐观锁 | |
| `fingerprint` | string | 必 | 当前版本指纹（SHA-256 前 8 位） | |
| `rotate_interval_days` | int | 必 | 建议轮换周期 | |
| `dual_version` | bool | 必 | 验签类双版本 | |
| `last_rotated_at` | time | 选 | 最近轮换时间；前端现用 `updated_at` 顶替，口径不准 | **新增** |
| `expires_at` | time | 选 | | |
| `created_by` / `updated_by` / `created_at` / `updated_at` | | 必 | | |

随审批流下线：`pending_action`、`submitted_by`。

#### ConfigSecretVersionVO（#16）

`version`、`fingerprint`、`status`、`algorithm`、`created_by`、`created_at`、`revoked_at`（选）。

#### SecretRotateDTO（#17）

同一路径按 `Content-Type` 接收两种请求体（已定），响应都是 JSON 信封：

`application/json`（`source=generate` / `plaintext`）：

| 字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `source` | enum | 必 | `generate`（服务端按 `secret_rule` 生成，含 `rsa-pem` 生成密钥对）/ `plaintext`（一次性输入） | **新增** |
| `plaintext` | string | `source=plaintext` 时必 | 明文只收一次，不落日志、不回显 | |
| `reason` | string | 必 | | **新增**（兼容 `comment`） |

`multipart/form-data`（`source=file`）：

| 表单字段 | 类型 | 必 | 说明 | 状态 |
|---|---|---|---|---|
| `source` | text | 必 | 固定 `file` | **新增** |
| `file` | file | 必 | 凭据文件，≤ 64 KB；文件名只用于审计摘要；`fcm-sa-json` 须为合法 JSON 且含 `type=service_account` | **新增** |
| `reason` | text | 必 | | **新增** |

后端约束：该路由单独设请求体上限（如 128 KB），文件内容只在内存中加密入库，不落临时盘、不写日志；OpenAPI 为该操作同时声明两种 `requestBody.content`，契约扫描需放行。

各算法允许的 `source`：

| `algorithm` | 允许 `source` | 前端弹窗 |
|---|---|---|
| `random-bytes` | `generate`；声明允许手输时也可 `plaintext` | 「轮换密钥」，显示掩码占位 |
| `rsa-pem` | `generate` | 「轮换密钥对」，私钥不回显 |
| `fcm-sa-json` | `file` | 「上传凭据」，只选文件，不在页面打开内容 |

响应：ConfigSecretVO（只含新指纹与版本，无明文）。

#### ConfigSecretGrantVO（#18 #19 #20）

`id`、`env`、`namespace`、`service_identity`、`permission`（本期恒为 `resolve`）、`expires_at`（选）、`created_by`、`created_at`。

列表**只返回未吊销的授权**（已定，`revoked_at IS NULL`），因此响应不再带 `revoked_at`。已过期但未吊销的授权仍返回，由前端按 `expires_at` 展示。现状 `ListBySecret` 返回该密钥的全部授权，需改为过滤。

#### SecretGrantCreateDTO（#19）

| 字段 | 类型 | 必 | 校验 | 状态 |
|---|---|---|---|---|
| `service_identity` | string | 必 | 服务身份，禁止通配符；同 env + namespace + secret 唯一，重复返回 `40900` | |
| `expires_at` | time | 选 | 前端暂不提供 | |
| `reason` | string | 必 | | **新增** |

#### SecretGrantRevokeDTO（#20）

| 字段 | 类型 | 必 | 说明 |
|---|---|---|---|
| `reason` | string | 必 | 已定必填；前端现状一键吊销，需补 420 原因弹窗，后端为空返回 `40000` |

#### ConfigSecretAccessVO（#21）

`occurred_at`、`service_identity`、`secret_name`、`secret_version`、`result`、`trace_id`。分页参数同 §2.2，前端默认取最近 20 条。

### 5.7 审计事件（#22）

页面列与审计域 `EventDTO` 的映射：

| 页面列 | 来源字段 | 说明 |
|---|---|---|
| 时间 | `occurred_at` | |
| 动作 | `action` | 等宽显示，如 `config.release.publish` |
| 资源 | `resource_type` + `resource_id`，或 `attrs.resource_path` | 设计稿显示 `dev/platform/R-1024` 这类路径。**建议配置中心写审计时在 `attrs` 带 `resource_path`**（`{env}/{namespace}/{key 或 R-编号 或密钥名}`），前端优先显示它，缺失时退回 `resource_type:resource_id` |
| 操作者 | `actor_name`（缺失时退回 `actor_id`） | 已定：审计事件冗余 `actor_name`（**新增**），写入时取操作者账号的展示名快照，之后改名不回写 |
| 结果 | `outcome` | |
| trace_id | `trace_id` | 显示前 8～12 位 |

查询参数（页面筛选 → 接口）：

| 页面筛选 | 参数 | 说明 | 状态 |
|---|---|---|---|
| （隐含）仅配置中心 | `action_prefix=config.` | 现状只支持 `action` 精确匹配 | **新增** |
| 动作 | `action` | 下拉选具体动作时传，精确匹配 | |
| 操作者 | `actor_name` | 已定：输入用户名；按 `actor_name` 精确匹配（忽略大小写） | **新增** |
| 资源 | `resource_keyword` | 模糊匹配 `resource_id` 与 `attrs.resource_path` | **新增** |
| 时间范围 | `from` / `to` | 审计域必填。已定：筛选区露出时间范围选择器，默认最近 7 天；跨度上限以审计域为准 | 前端**新增**控件 |

`actor_name` 的口径：取账号**展示名**（昵称），不是登录主体。登录主体（邮箱 / 手机号）在 identity 中加密存储、属 PII，不得明文冗余进审计。`actor_name` 建议落为审计表独立列并建索引，而不是只放 `attrs`，否则按用户名过滤要扫 JSON。

动作下拉选项由前端常量维护（取自 `internal/shared/audit/actions.go` 的 `config.*`），不为此新增接口：`config.change`、`config.item.create`、`config.item.archive`、`config.release.create`、`config.release.publish`、`config.release.rollback`、`config.secret.rotate`、`config.secret.grant`、`config.secret.grant.revoke`、`config.secret.resolve`。其中 `config.item.create`、`config.item.archive`、`config.release.create`、`config.secret.grant.revoke` 目前未在常量里登记，需后端补齐或以实际写入的动作名为准。

### 5.8 OverviewVO（#23，可选）

| 字段 | 类型 | 说明 |
|---|---|---|
| `item_total` | int | 当前环境配置项总数 |
| `namespaces` | int | 命名空间数 |
| `active_secrets` | int | `status=active` 的密钥数 |
| `pending_releases` | int | `status=draft` 的发布单数 |

查询参数：`env`（必）。不做此接口时，前端用 `page_size=1` 并行请求 #1、#3、#14（`status=active`）、#11（`status=draft`）取 `total` 拼装；四次请求在概览可以接受。

## 6. 逻辑说明

### 6.1 配置项列表加载

1. 进入页面：读 URL 上的 `env` / `namespace` / `status` / `keyword`（刷新保留筛选），缺省 `dev` / `platform`。
2. 先拉 #1 渲染命名空间条；再并行拉 #2（声明键）、#3（`include_value=true&all=true`）、#14（同 env + namespace，`all=true`）。
3. 前端按 `group` 合并配置项与密钥为分组树，组内按键名排序，按每页 20 行前端分页。
4. 切换环境或命名空间：替换 URL query（同一页签，不新开），回到第 1 页并重新加载。
5. 任一请求失败：整块显示错误态「加载配置项失败，请稍后重试。」+ trace_id + 重试。

### 6.2 行内保存与冲突

1. 行内控件按 `value_type` / `enum` / 复合约束渲染（§3 控件表）；`array`/`map`/`object` 打开对应编辑器，元数据须带齐约束，前端不猜测。前端先做类型校验，不合法不提交；后端 `ValidateValue` 为准。
2. 调 #6，请求体 `value` 为原生 JSON；`expected_version` 取该行 `version`。
3. 成功：轻提示，用响应替换该行，留在当前位置。
4. `40900`：打开冲突弹窗「{键名} 的版本已经变了，不能覆盖刚才的修改。」，主动作「查看变更」重新拉 #3，取消则保留本地草稿。

### 6.3 开关与关联键校验

1. 声明键 `related_keys` 非空、类型为 `bool` 的键视为「开关」。
2. 开关当前值（含未保存的草稿）为 `true` 时，`related_keys` 中每个键：
   - 行内输入框标红，下方提示「开启开关后必须填写{说明}」；
   - 开关行下方显示警示条，列出仍为空的关联键。
3. 保存开关或关联键时，**后端须做同样校验**：开关将变为 `true` 而任一关联键当前值为空，返回 `40000`。前端校验只是体验，不可作为唯一防线。
4. 关联关系只来自代码声明（`related_keys`），不提供界面配置。

### 6.4 新建配置键

1. 抽屉 480；配置键下拉只列 #2 中「已声明、未登记、非敏感」的键。
2. 选中后带出类型、默认值、说明、负责人；值控件按类型渲染。
3. 提交 #4；成功关闭抽屉并刷新列表。敏感键不出现在下拉里，后端仍须拒绝。

### 6.5 版本抽屉与归档

1. 行内「版本」打开 480 抽屉，拉 #8（`page_size=50`），倒序展示；`version == current_version` 标「当前」。
2. 「查看」「对比」用居中弹窗，**不叠第二层抽屉**。对比缺省取相邻较新版本。
3. 抽屉底栏「归档」打开 420 弹窗，原因必填 → #7（`to=archived`）。成功关闭抽屉、刷新列表。归档是终态，只能新建恢复。
4. 旧路由 `/configcenter/versions?id=` 重定向到配置项页并自动打开对应抽屉，兼容书签。

### 6.6 发布单创建与发布

1. 新建弹窗（800）：选环境与命名空间后拉 #2、#3 作为候选；表格列为配置键、生效方式、版本、类型。
2. 勾选后实时显示影响面：热更 N 项、需重启 M 项（`reload_mode=hot` 或 `hot_whitelist=true` 记热更）。
3. 提交 #10 得到草稿。
4. 草稿行「发布」→ 420 确认框「确认全量发布？发布后实例将在刷新周期内切换到该快照。无审批环节；操作写入审计。」→ #13。
5. 发布成功：同 env + namespace 原生效单变为 `superseded`，本单变为 `active`，写审计 `config.release.publish`。
6. 指针 CAS 失败（他人刚发布）返回 `40900`，前端提示后刷新列表。

### 6.7 回滚

后端语义：`POST /releases/{id}/rollback` 的 `{id}` 是**要恢复的历史快照**，服务端据此新建一张发布单（`based_on_release_id = {id}`）并发布，原生效单变为 `rolled_back`。

前端改造：

1. 「回滚」按钮仍挂在 `active` 行；点击时用 #11 查同 env + namespace 下曾发布过的历史发布单（`status` 为 `superseded` 或 `rolled_back`，按 `published_at` 倒序）作为候选。
2. 420 弹窗内用下拉选择回滚目标（已定：允许任意历史快照），默认选中最近一张 `superseded`；选项显示「R-{编号} · {名称} · {发布时间}」，原因必填。
3. 没有可回滚目标时，按钮不渲染（首个发布单）。
4. 后端校验目标与当前生效单同 env + namespace、曾发布过（`published_at` 非空）、且不是当前生效单，否则返回 `40000`。

### 6.8 密钥轮换

1. 按 `algorithm` 打开对应弹窗（§5.6 表）。
2. 原因必填；`fcm-sa-json` 还须选了文件才可提交。
3. 文件凭据以 `multipart/form-data` 直接提交 #17（`source=file`、`file`、`reason`），**不在页面读取或渲染文件内容**；其余来源走 JSON。
4. 成功：轻提示「已轮换（明文不回显）」，刷新抽屉内版本与概览，旧版本进入 `grace`。
5. 无审批；写审计 `config.secret.rotate`，`attrs` 只记算法、新版本号与指纹，不记明文或文件内容。

### 6.9 授权与吊销

1. 新增授权：服务身份 + 原因 → #19；写审计 `config.secret.grant`。
2. 吊销授权：点「吊销」打开 420 弹窗，原因必填 → #20；写审计 `config.secret.grant.revoke`。
3. 授权变更即时生效于下次解析；已发出的短租约到期失效。

### 6.10 访问记录

只读，按时间倒序，前端显示「身份 · v版本」与 trace 前 8 位。保留期 ≥ 180 天（规划 §6.7）。

### 6.11 审计查询

1. 进入页面默认 `action_prefix=config.`、时间范围最近 7 天、第 1 页 20 条。
2. 筛选区：时间范围、动作、操作者（用户名）、资源。筛选写入 URL（时间范围存 `from` / `to`），刷新保留；时间范围与动作变化即查询，输入框回车或点「查询」；「重置」回到最近 7 天。
3. 审计域的查询本身也会写 `audit.query` 事件，属正常行为。

### 6.12 状态机（目标态）

配置项（后端现有矩阵，不变）：

```text
draft ──► active ──► deprecated
  │         │  ▲          │
  │         │  └──────────┘
  └────► archived ◄───────┘    archived 为终态
```

发布单（去掉审批）：

| 当前 | 动作 | 目标 | 守卫 |
|---|---|---|---|
| `draft` | publish | `active` | `config:publish`；指针 CAS 成功；快照哈希校验 |
| `draft` | cancel | `cancelled` | `config:write` |
| `active` | 同 env + namespace 新单发布 | `superseded` | 自动 |
| `active` | rollback（以某历史单为目标） | `rolled_back` | `config:publish`；原因必填 |

禁止：`active → draft`、`rolled_back → active`、`cancelled → *`。

密钥（去掉审批）：`draft → active → revoked → destroyed`；`cancelled` 只由迁移写入。轮换不改密钥状态，只新增版本。

## 7. 后端改造清单

按依赖顺序，建议拆为独立 MR（**对账日期 2026-12-12**：1～18 后端主路径均已落地，见下表与「真实缺口」）：

| 序 | 改造 | 涉及 | 破坏性 |
|---|---|---|---|
| 1 | 发布单去审批：`publish` 接受 `draft`；下线 `submit` / `approve` 路由；`pending_review` / `approved` / `rejected` 不再产生；详情去掉 `reviews`；回滚下线 `break_glass`，允许回滚到任意曾发布的快照 | `domain/release.go`、`app`、`transport/admin/router.go`、OpenAPI、迁移（存量 `pending_review` / `approved` 一律转 `cancelled`） | **已完成**：publish 仅 draft；路由无 submit/approve；迁移 `000060` 取消旧态 |
| 2 | 密钥去审批：轮换 / 授权直接生效；下线 `secrets/{id}/submit` / `approve` 与 `config:secret:approve` | 同上（存量 `pending_review` 同样转 `cancelled`） | **已完成**：轮换/授权即生效；权限码已删（迁移 `000062`） |
| 3 | 写操作统一 `reason`：回滚、轮换、授权、吊销授权、归档均必填；兼容 `comment` 一个版本 | handler 请求体、app 入参、审计 `reason` | **已完成**：五类写路径 `reason` 必填；`comment` 兼容窗已在 config API `3.0.0` 关闭 |
| 4 | 配置项 / 密钥列表：`keyword`、`include_value`、`all=true` 整命名空间返回 | `ListItems`、`ListSecrets`、仓储查询 | **已完成**：`all=true` 上限 5000 |
| 5 | 版本列表返回非敏感 `value` | `ListVersions` | **已完成**：敏感项省略 `value` |
| 6 | 声明键补 `group`、`related_keys`；命名空间补 `title` | `spec` 注册表、`ListDeclaredKeys`、`ListNamespaces` | **已完成** |
| 7 | 开关关联键服务端校验 | `app` 改值入口 | **已完成**：`ensureRelatedValues` / 开关联键 |
| 8 | 密钥 VO 补 `algorithm`、`last_rotated_at`；轮换支持 `source`，文件来源走 `multipart/form-data`；发布单列表补 `item_count`；授权列表只返回未吊销 | `secretResponse`、`RotateSecret`、`secret_rule` 生成器、`ListReleases`、`ListBySecret` | **已完成** |
| 9 | 审计查询 `action_prefix`、`resource_keyword`、`actor_name`；审计事件新增 `actor_name` 列（展示名快照）；配置中心审计 `attrs.resource_path`；补齐缺失的 `config.*` 动作常量 | `internal/audit`（迁移加列与索引）、`internal/shared/audit/actions.go`、`configcenter/app` | **已完成**：迁移 `000063`；查询三字段与 `resource_path` 已接 |
| 10 | （可选）`GET /config/v1/overview` | 新 handler | **已完成**（config API `3.6.0`） |
| 11 | config-api 增加控制台监听，装配 identity / iam / configcenter 管理面；admin-api 移除 `configcenteradmin.Register` | `cmd/config-api`、`cmd/admin-api/register.go`、部署清单 | **已完成**：`:8086` 控制台面；admin-api 仅保留热更装配 |
| 12 | config-api 本地加载身份域密钥与 Redis 连接（不经 HTTP 自取快照） | `cmd/internal/configboot`、`configcenterruntime` | **已完成**：`LoadConsoleBootstrap` / Peek；ADR-0016 已修订 |
| 13 | 配置台令牌隔离与准入：签发 / 校验独立 audience；配置台登录 / 刷新签发前校验准入权限码 | config-api 鉴权配置、`identity/app` 登录钩子、`iam` 权限目录与种子迁移 | **已完成（2026-12-11）**：aud=`config-console`；LoginGate 校验 `config:console:access` |
| 14 | 超级管理员引导：参数化 `bootstrap.EnsureAdmin`，环境变量提供主体与初始口令，标记根账号 | `internal/identity/bootstrap`、`identityruntime`、迁移 | **已完成（M4，2026-12-11）**（破坏性：移除固定默认账号） |
| 15 | 根账号不可变约束：账号处置、角色绑定、`system_admin` 角色写路径全部拦截 | `identity/app/account_service.go`、`iam/app` | **已完成（2026-12-11）**：根账号处置 / 目标会话、`system_admin` 独占与角色写路径返回 40300 |
| 16 | 根账号离线恢复命令 | `cmd/` 下运维子命令、运行手册 | **已完成（2026-12-11）**：`bootstrap.RecoverRoot` + `cmd/root-admin-recover`；runbook `docs/runbooks/root-admin-recover.md` |
| 17 | 配置中心 ID 改为 JSON 字符串，与其他域一致 | `transport/rest` 各 VO / DTO、OpenAPI schema `type: string` | **已完成（2026-12-11）**：config API `4.0.0` / internal `2.0.0`；雪花 ID 改 string，乐观锁计数仍为 integer |
| 18 | 启动时按模块声明补齐托管配置，下线安装向导、旧安装接口及代理，移除 `CONFIG_INSTALL_SETUP_TOKEN` | `cmd/config-api`、`cmd/internal/configboot`、`cmd/admin-api`、web-admin、web-config、OpenAPI、相关 ADR、部署清单和运行手册 | **已完成（M4，2026-12-11）** |

#### 真实缺口（对账后勿重复开工主路径）

后端 §7 主能力已齐；对账缺口表已清空。本机联调见 [admin-console-acceptance.md](./admin-console-acceptance.md)（2026-12-12：迁移 000065 干净重建，冒烟与 actor_name 落库均已通过）。

| 优先级 | 缺口 | 说明 |
|---|---|---|
| P1 | 前端接真实接口 | **已完成（本轮）**：web-config 双客户端 `/admin/v1`+`/config/v1`→`:8086`；鉴权接真；配置/发布/密钥/审计 HTTP；`all=true`/`include_value`/`item_count`/`40900`；`VITE_USE_MOCK` 可回退 |
| P2 | 规划文档滞后 | **已完成（本轮）**：`config-center-plan.md` 升 v0.5，去审批权限/状态机/附录说明与 §7 对齐 |
| P3 | domain 审批死字段 | **已完成（本轮）**：删除 `SubmittedBy`/`ApprovedBy`/`ApprovedAt`/`ReviewDecision`；仓储停读写；迁移 `000065` 删列与 review 表 |
| P3 | 整密钥吊销仍用 `comment` | **已完成（本轮）**：`POST /secrets/{id}/revoke` 改为必填 `reason`；config API `5.0.0`；不再接受 `comment` |
| P3 | `actor_name` 过滤大小写 | **已完成（本轮）**：查询改为 `LOWER(actor_name) = LOWER(?)`，与「精确匹配且忽略大小写」口径一致 |
| P3 | 根账号空 `display_name` 导致审计无 `actor_name` | **已完成（本轮）**：引导默认写入「根管理员」；已有根账号空昵称启动幂等补齐；不覆盖用户已改昵称 |
| P3 | 配置台 UX 边角 | **已完成（本轮）**：回滚目标下拉（path id=历史快照）、吊销授权 420 原因弹窗、审计时间范围（默认 7 天）+ `actor_name` 筛选/展示 |
| 已收口 | OpenAPI 发布详情文案 | 曾误写「返回 reviews」，已改为无审批表述 |

前端对应改造（接真实接口时，**主路径已落地**）：冲突判断改 `code === 40900`；ID 类型改 `string`；配置项与密钥列表改用 `all=true`；发布单状态补「已替换」，「条目」列读 `item_count`；轮换按 `source` 组装请求，文件走 `multipart/form-data`；审计改调 `/admin/v1/audit/events`（默认近 7 天）；安装向导已下线。边角见上表 P3 UX。

## 8. 决策记录

已定（2026-12-09）：

| # | 问题 | 决定 | 落点 |
|---|---|---|---|
| 1 | 单命名空间配置键超过 100 个 | 允许；配置项页仍一次拉全量、前端分页，不改服务端分页 | §2.2、§6.1 |
| 2 | 雪花 ID 的 JSON 类型 | 与其他域一致，用字符串 | §2.3、§7 第 17 项 |
| 3 | 操作者筛选 | 输入用户名；审计冗余 `actor_name` | §5.7 |
| 4 | 回滚破玻璃 `break_glass` | 下线 | §5.5 |
| 5 | 文件凭据上传格式 | `multipart/form-data` | §5.6 |
| 6 | 吊销授权原因 | 必填 | §5.6、§6.9 |
| 7 | 审计时间窗 | 默认 7 天，筛选区露出时间范围 | §5.7、§6.11 |
| 8 | 发布单列表 `item_count` | 补 | §5.5 |
| 9 | 回滚目标 | 允许任意曾发布的历史快照 | §6.7 |
| 10 | 存量 `pending_review` / `approved` | 转 `cancelled` | §7 第 1、2 项 |
| 11 | 配置台准入权限码 | `config:console:access` | §2.5、§9.2 |
| 12 | 引导环境变量 | `CONFIG_BOOTSTRAP_ADMIN_SUBJECT`、`CONFIG_BOOTSTRAP_ADMIN_PASSWORD`，口令接受明文 | §9.3 |
| 13 | config-api 启动自举（2026-12-10 修订） | 从部署环境读取最小参数，在启动时自动补齐配置，移除安装向导及 Token | §9.1、§7 第 18 项 |
| 14 | 根账号创建时机 | 启动落库并强制改密（方案 A） | §9.3 |
| 15 | 两端令牌 | 不互通，按 audience 隔离、各自登录 | §9.2 |
| 16 | `system_admin` | 由根账号独占 | §9.4 |
| 17 | 根账号 MFA | 沿用全局策略，不单独强制 | §9.3 |
| 18 | 根账号恢复 | 只能经离线命令 | §9.4 |
| 19 | ABAC | 首期只做 RBAC，ABAC 放二期 | §9.2 |
| 20 | 授权列表口径 | 后端只返回未吊销授权 | §5.6 |
| 21 | `all=true` 硬上限 | 5000 条，超出返回 `40000` | §2.2 |

## 9. 部署形态、认证与超级管理员

### 9.1 进程与监听

config-api 一个进程开两个监听，职责隔离：

| 监听 | 地址（暂定） | 路由 | 传输 | 访问方 |
|---|---|---|---|---|
| 内部面（现状） | `:8085` | `/internal/v1/configs/*`、`/internal/v1/configs/repair/*` | mTLS | 各服务拉配置 |
| 控制台面（新增） | `:8086` | §4 A1～A8、`/config/v1/*`、`/admin/v1/audit/events` | 服务端 TLS，不要求客户端证书 | 浏览器（web-config） |

config-api 从部署环境读取 `CONFIGCENTER_ENV`、`ADMIN_FRAME_DB_DRIVER`、`ADMIN_FRAME_DB_DSN`、`ADMIN_FRAME_ID_NODE_ID` 等自举参数，验证环境、数据库连通性及迁移状态，再按模块声明和当前环境补齐数据库中缺失的托管配置。默认值优先级见[模块配置字段重构规划 §2](../../plans/configcenter/module-config-field-plan.md#2-字段声明契约)，启动顺序和幂等规则见[同一规划 §4](../../plans/configcenter/module-config-field-plan.md#4-config-api-启动自举)。

第 18 项移除内部面的 `/internal/v1/install/*`、admin-api 安装代理、web-admin 安装页面及部署脚本中的 `CONFIG_INSTALL_SETUP_TOKEN`。web-config 直接进入登录页，根账号沿用 §9.3 的首登改密流程。

- 控制台面与内部 mTLS 面独立监听。入口网关仅暴露控制台面。
- 两个监听共用进程但限流、请求体上限、数据库连接池上限分开配置，避免控制台流量挤占服务拉配置。
- 其它服务（admin / biz / c / worker）取配置方式不变（ADR-0016 拉取模型）。
- 审计查询在 config-api 只开放配置中心动作（服务端强制 `action_prefix=config.`），全量审计仍在 admin 端。

### 9.2 认证复用与登录闸门

- config-api 装配 identity 运行时（channel `admin`），与 admin-api 共用 `identity_*`、`iam_*` 表和 Redis。账号在 admin 端创建、授权，在配置台登录。
- **密钥前提**：登录主体是加密存储的，config-api 必须与 admin-api 使用同一套 `subject.keys`、PII 摘要密钥和业务 JWT 密钥，否则同一账号两端查不到。实现上由 `LoadConsoleBootstrap` 在启动补齐后进程内 `PeekActivePlaintext` / `Snapshots.Load` 读取（不经 HTTP 自调用）；内部 mTLS 面仍用占位自举、不消费快照。
- **启动顺序**：启动补齐完成并验证本地快照、身份密钥与 Redis 后，按 §9.3 检查并按需创建根账号，再开放配置台登录。
- **令牌隔离（已定：不互通）**：配置台令牌使用独立 audience（暂定 `config-console`），管理台令牌 audience 不变；两端各自登录，令牌互不认。各进程的 AuthMW 只接受本端 audience，管理台令牌调配置台直接 `40100`，反之亦然。账号、会话、吊销状态仍共表，任一端禁用账号或「登出全部设备」，两端会话都失效。
- **配置台准入（已定）**：新增权限码 `config:console:access`。由于只有配置台自己签发 `config-console` 令牌，准入**只在签发处校验**：配置台登录（A1）与刷新（A3）时读取权限快照，不含该码返回 `40300` 且不签发。管理端撤销该权限后，已签发令牌最迟在访问令牌到期、下次刷新时失效；各配置接口仍按自身权限码（`config:read` 等）逐请求校验。identity 登录流程目前不查 IAM，需要加一个登录闸门钩子。
- **ABAC（已定：二期）**：现有数据范围只有商户维度。配置台若要「某角色只能改 dev / test」「prod 只读」，需在 iam 扩展按环境 / 命名空间的条件；首期只做 RBAC。

### 9.3 超级管理员引导

环境变量（已定）：`CONFIG_BOOTSTRAP_ADMIN_SUBJECT`（登录主体）、`CONFIG_BOOTSTRAP_ADMIN_PASSWORD`（初始口令，**明文**）。只经部署密钥（如 Kubernetes Secret、compose 的 env 文件，不入库）注入，不得写入日志、审计、配置中心。

接受明文的配套约束：进程读取后立即计算 Argon2id 哈希并清空内存中的明文副本；`/debug`、启动日志、配置导出等任何输出都不得回显该值；根账号改密完成后，这个口令即作废，运维应从部署清单中移除该变量（启动日志会提示）。

已定方案 A（启动落库 + 强制改密）：

1. config-api 补齐配置并验证身份依赖后检查根账号。库中无根账号时，单事务创建账号（主体加密、默认展示名「根管理员」）、Argon2id 口令凭据、`must_change_password=1`、根账号标记、`system_admin` 绑定，并写 `auth.account.created` 审计（不含主体明文）。并发启动以数据库唯一约束保证全库只有一个根账号。
2. 库中已有根账号时完全忽略环境变量，环境变量变更也不会覆盖，启动日志提示可移除；若根账号 `display_name` 仍为空则幂等补齐默认展示名（不覆盖用户已设置昵称），保证后续审计可落 `actor_name`。
3. 无根账号且环境变量缺失或口令不满足密码策略：prod-like 环境启动失败（失败关闭），不提供默认值。
4. 首次登录返回 `password_change_ticket`（现有流程：5 分钟、一次性）；前端进入改密引导页，调 A2 完成改密。新口令须满足策略且不得等于初始口令；成功后清除标记、撤销旧会话、签发令牌（或进入 MFA 绑定）。
5. 改密完成前该账号拿不到任何访问令牌，功能上等同于「改密成功后才成为超级管理员」；初始口令在改密后即失效。

未采用方案 B（改密成功后才落库），原因：首登需要一条绕开 identity 的「对照环境变量校验」登录路径，锁定、限流、审计都要另写，多副本下还有并发创建竞争。

### 9.4 根账号不可变约束

- 标记：账号表增加根账号标记，全库至多一个（唯一约束实现待定）。
- 任何人（含其他持有高权限者、含根账号本人）都不能：
  - 解除根账号的 `system_admin` 绑定，或为其增删其它角色；
  - 禁用、锁定、删除根账号，或由他人重置其口令、MFA；
  - 修改 `system_admin` 角色的权限集、数据范围、状态，或删除该角色；
  - 把 `system_admin` 授予其他账号（已定：根账号独占，其他人需要高权限时用自定义角色）。
- 根账号本人可以：自助改密、绑定或更换 MFA、管理自己的会话。
- 拦截点放在 identity 账号用例与 iam 角色 / 绑定写路径（应用层），返回 `40300`，拦截尝试写审计。前端对根账号隐藏相关操作按钮。
- 「拥有平台全部权限」沿用现有基线：`system_admin` 逐项授予全部 A 端权限，不写通配符（`iam.security.allow_wildcard=false`，见 `migrations/000005` 注释）。新增权限的迁移必须同时授予 `system_admin`，建议补一项启动对账或 CI 检查，防止漏授。
- 恢复：不提供在线找回。根账号丢失口令或 MFA 时，用离线运维命令 `cmd/root-admin-recover`（需数据库写权限；不改加密主体字段故可不持主体密钥）重置为临时口令、清除 MFA、撤销会话并置强制改密，写审计。处置步骤见 [`docs/runbooks/root-admin-recover.md`](../../runbooks/root-admin-recover.md)。

### 9.5 对现有代码的影响

| 位置 | 现状 | 调整 |
|---|---|---|
| `internal/identity/bootstrap` | `EnsureAdmin` 固定主体 `admin@example.com`，写死演练口令哈希，`must_change_password=1`，绑定 `system_admin` | 保留事务骨架（账号、凭据、绑定、审计），主体与口令改为入参，增加根账号标记；删除固定主体与口令哈希常量；第 16 项新增 `RecoverRoot` 离线恢复 |
| `cmd/root-admin-recover` | 无 | 第 16 项：离线重置临时口令 / 清 MFA / 撤会话 / 写审计；见 runbook |
| `cmd/internal/identityruntime` `ensurePlatformAdmin` | admin-api 启动时创建默认管理员 | 移除；admin-api 首启不再建号，依赖 config-api 先完成根账号引导 |
| `cmd/config-api/main.go` | 仅内部面路由，占位 JWT 密钥 | 增加控制台监听（`:8086`），装配 identity / iam / 配置管理面；第 12 项已用本地 Peek / 快照加载 JWT、身份密钥与 Redis；根账号引导见第 14 项 |
| `cmd/admin-api/register.go` | 注册 `configcenteradmin` 管理路由与安装代理 | 第 11 项移除配置管理路由注册（保留进程内刷新）；安装代理移除见第 18 项 |
| `internal/testdb/mysql.go` | 测试夹具调用 `EnsureAdmin` | 改调参数化版本，测试主体与口令由夹具提供 |
| `migrations` | `000005` 注释描述 admin-api 引导 | 新迁移增加根账号标记与配置台登录权限码，并授予 `system_admin` |
| 文档 | ADR-0016 / 0017、identity-authn | 新增 ADR 记录「config-api 承载控制台与根管理员」，修订 ADR-0016 中 config-api 不消费快照的表述 |

风险：config-api 是全部服务的配置源，现在又暴露浏览器登录面，爆炸半径变大。缓解手段是 §9.1 的监听隔离、独立限流与连接池上限，以及控制台面单独的入口网关策略。
