# 配置值类型 array / map / object 与原生 JSON 值模型

> 状态：已审阅通过

> 日期：2026-12-12
> 关联：[module-config-field-plan](../../plans/configcenter/module-config-field-plan.md)、[admin-console-api](../../design/configcenter/admin-console-api.md)、[config-center-plan](../../plans/configcenter/config-center-plan.md)
>
> **实现跟踪**：[实现计划](../plans/2026-12-12-config-value-types-array-map-object.md)（Task 1～9 已合入分支；Task 10 文档；Task 11 合入前门禁）。契约与运维说明见 [admin-console-api §2.9 / §3](../../design/configcenter/admin-console-api.md#29-快照-schema_version-与值哈希)、[config-center runbook](../../runbooks/config-center.md#原生-json-值模型schema_version2)。

## 1. 背景与目标

模块字段规划要求引入 `array<T>` / `map<T>` / `object`，并规定新类型直接映射到存储、快照与 API，不设长期双读双写。当前实现仅支持 `string` / `int` / `number` / `bool` / `duration` / `json`，值以 `config_item_version.value_text` 与快照 `map[string]string` 承载；`auth.jwt.audience` 等键借用 `json` 存放数组/对象。

本期目标：

1. 库表、快照、控制台/内部 API **全部改为原生 JSON 值模型**。
2. **同期落地** `array` / `map` / `object` 类型、校验、OpenAPI、配置台控件。
3. 将已明确的存量 `json` 键升格为结构化类型；`object` 先具备全链路能力，生产键随后续声明挂载。

## 2. 决策摘要

| 项 | 决定 |
|----|------|
| 范围 | `array` + `map` + `object` 同期完整落地 |
| 值承载 | 方案 A：统一 JSON 值模型 + 一次性切流 |
| 兼容 | 无长期双读；快照 JSON 增加 `schema_version=2` 硬切断 |
| 嵌套 | 本期不支持 `array<object>` / `map<object>` / 深层嵌套 |
| 密钥 | 仍走 `config_secret`，不进入普通值模型 |

## 3. 统一 JSON 值模型与存储

### 3.1 库表

- `config_item_version.value_text MEDIUMTEXT` → `value_json JSON NOT NULL`。
- 标量存 JSON 字面量：string → `"hello"`；int → `42`；number → `1.5`；bool → `true`；duration → `"10s"`（JSON string，语义由 `value_type` 解释）。
- `value_hash` = `SHA-256(canonical_json_bytes)`。canonical：UTF-8、无多余空白、对象键字典序；写入/发布共用同一序列化函数。
- 声明侧 `default` / `env_defaults` 改为 typed JSON；敏感键仍禁止默认值。

### 3.2 类型枚举

- 新增：`array`、`map`、`object`。
- 保留：`string` / `int` / `number` / `bool` / `duration` / `json`。
- `json` 仅用于确需开放结构的例外键；能表达为 `array`/`map`/`object` 的存量键本期迁出。

### 3.3 复合类型约束

约束进入声明与 `validation_json`（或等价结构化字段）：

| 类型 | 必备 | 可选 |
|------|------|------|
| `array` | `element_type`（仅基本类型：`string`/`int`/`number`/`bool`/`duration`） | `min_items` / `max_items` / `unique` |
| `map` | `map_value_type`（基本类型，同上）；键恒为 string | `min_keys` / `max_keys` |
| `object` | `fields[]`（子字段名 + 类型 + required） | 子字段沿用标量约束；本期子字段不嵌套 array/map/object |

### 3.4 不变量

- 写入、播种、发布前校验对结构化 JSON 执行，不以「未类型化纯文本」为主路径。
- 迁移完成后读路径只认 `value_json`。
- 不做双列 `value_text` + `value_json` 过渡窗。

## 4. 快照、客户端与 OpenAPI

### 4.1 快照线协议

- `Snapshot.Values`：`map[string]string` → `map[string]json.RawMessage`（响应中为原生 JSON，非二次转义字符串）。
- 快照 JSON **新增必填** `schema_version`（本期恒为 `2`）。缺失或小于 2：客户端丢弃本地灾备缓存并重新拉取；不尝试把旧字符串映射解读为 typed 值。
- 现有签名用常量 `PayloadVersion`（`v1`）可同步改为 `v2` 以免与文档混淆，但**切断以 `schema_version` 为准**（该常量原先不在线协议 JSON 中）。
- 单值完整性校验改为 canonical JSON 字节哈希；`snapshot_hash`（按 items 指纹聚合）算法不变。
- 内部拉取与控制台相关字段同步为 typed `value`；废除旧字符串形态，无适配层。

### 4.2 `pkg/config` 绑定

- `BindValues` 入参改为 `map[string]json.RawMessage`（或等价视图）。
- 标量从 JSON 字面量解码；duration 仍为 JSON string 再按现有 duration 语义解析。
- `[]T` / `map[string]T` 直接 `json.Unmarshal`；不再依赖「字符串里塞 JSON」的快照路径（`BindEnv` 对环境变量的 JSON 数组兜底可保留）。
- 绑定失败不把原文写入错误信息。

### 4.3 OpenAPI / 控制台契约

- `value_type` enum 增加 `array` | `map` | `object`。
- 请求/响应中的 `value`、`default` 改为 JSON 任意值。
- 目录/声明接口暴露复合约束（`element_type`、map 值类型、`fields` 等）供前端渲染。
- 同步修订 `admin-console-api.md` 与生成产物；提交信息标注破坏性变更。

### 4.4 切断与部署窗口

1. 迁移 DB。
2. 部署 config-api（只发 `schema_version=2`）。
3. 部署业务进程与 web-config。

旧客户端遇原生非字符串 JSON 或新客户端遇无 `schema_version` 的缓存均 fail-fast / 丢弃重拉。回滚为整包镜像回退 + 迁移 `down`，不做混合协议运行。

## 5. 存量迁移与候选字段

### 5.1 迁移原则

- 一次 SQL：全表按当时 `value_type` 将 `value_text` 转写为 `value_json`。
- 版本行就地改写（编码升级，不新增业务版本号）；迁移 `000066` **不**重算历史 `value_hash`（列注释改为 SHA-256(canonical value_json)，存量仍可能是旧文本哈希）。
- 对齐发生在快照 Load / 发布组装（按 `ValueJSON` 现场重算），禁止空 republish 照抄旧哈希；部署顺序：migrate → config-api → 对齐/重建生效快照 → 再滚动业务与 web-config。
- 键元数据升格（`json`→`array`/`map` 及 `validation_json`）由声明注册 / 启动对账在同发布中更新，不依赖手工改库。
- 无法解析：事务失败回滚，禁止半新半旧。

### 5.2 转写规则（按旧 `value_type`）

| 旧类型 | `value_json` |
|--------|----------------|
| `string` / `duration` | JSON string |
| `int` / `number` | JSON number |
| `bool` | JSON `true`/`false`（非法历史脏值则失败） |
| `json` | 解析后原样存入 JSON 文档 |

### 5.3 本期升格的键

| 键 | 新类型 | 约束要点 |
|----|--------|----------|
| `auth.jwt.audience` | `array` + `element_type=string` | `unique=true`；保留顺序 |
| `identity.m2m.allowed_scopes` | `array` + `element_type=string` | `unique=true`；业务侧仍禁通配 |
| `filestore.allowed_categories` | `array` + `element_type=string` | `unique=true`；pattern 对齐现有校验 |
| `identity.scim.group_role_map` | `map` + `map_value_type=string` | 键/值非空由校验与模块规则保证 |

### 5.4 `object` 策略

- 类型系统、校验、OpenAPI、配置台对象编辑器一并落地。
- 当前托管声明中尚无可安全升格的生产 `object` 键；本期不新造生产键。
- 用领域测试与 mock 目录覆盖 `object`；真实键随后续模块声明挂载。

### 5.5 回滚

- `down`：`value_json` → `value_text`（标量去 JSON 引号规则可逆；复合类型写回 compact JSON 文本）。
- 元数据 `value_type` 回滚依赖部署回退旧二进制，必要时附加数据订正。

## 6. 配置台控件与错误体验

| 类型 | 控件 | 提交 |
|------|------|------|
| 标量 | 保持现有控件；提交为原生 JSON 字面量 | typed JSON |
| `json` | 代码弹窗 | 解析后的 JSON |
| `array` | 列表编辑器（按 `element_type`）；增删排序；`unique` 前端拦截 | JSON 数组 |
| `map` | 键值表；禁空键 | JSON 对象 |
| `object` | 按 `fields[]` 固定表单；required 标星 | 仅已知字段的 JSON 对象 |

- 元数据必须带齐约束，前端不猜测。
- 校验：前端先拦 → 后端 `ValidateValue` 为准；错误指出键与路径（如 `[2]`、`fields.foo`），不回显敏感原文。
- 空集合 `[]` / `{}` 为合法显式值；与未设置（`current_version=0`）区分。
- 版本抽屉格式化只读展示；审计记键/类型/版本/hash 或元素个数，不记完整大对象明文。
- 本期不做：嵌套可视化、自由 JSON Schema 绘制、Excel 粘贴导入。

## 7. 测试、文档与验收

### 7.1 测试

- 领域校验、迁移（含脏数据失败）、快照 v2 完整性、`BindValues`、OpenAPI/handler、前端三编辑器与 mock（四键 + 一条 `object` 样例）。

### 7.2 同 MR 文档

- `admin-console-api.md`、`module-config-field-plan.md`（标注落地与 object 策略）、迁移/冒烟 runbook 短节。

### 7.3 验收标准

1. 库表仅 `value_json`；无双读。
2. 快照/API 为原生 JSON；`schema_version=2`。
3. 四键已改为 `array`/`map` 且配置台可编辑；`object` 全链路可测。
4. 业务进程可绑定新快照；非法复合值写入被拒。
5. 相关门禁通过；迁移 up/down 在干净库可逆。

### 7.4 非目标

- `array<object>` / 深层嵌套；长期双写；为凑数新造生产 `object` 键；密钥进入普通值模型。

## 8. 影响面（实现时核对）

- 后端：`pkg/configspec`、`pkg/configclient`、`pkg/config`、`internal/configcenter`（domain/app/transport/spec）、迁移 SQL、相关模块 `config/fields.go`。
- 契约：`api/openapi/**`、生成产物。
- 前端：`frontend/apps/web-config` 类型、mock、配置值编辑组件。
- 文档：见 §7.2。

## 9. 审阅检查清单

- [ ] §2 决策与方案 A 一致
- [ ] 无双读/双写表述残留；切断以 `schema_version` 为准
- [ ] 四键清单与 `object`「先基础设施」策略可接受
- [ ] 部署窗口与回滚可执行
- [ ] 非目标边界清晰
