# 配置值类型 array/map/object 与原生 JSON 值模型 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 将配置值改为统一原生 JSON 模型，同期落地 `array` / `map` / `object`，并升格四键 + 配置台控件，快照以 `schema_version=2` 硬切断。

**Architecture:** 库表 `value_json` + canonical JSON 哈希；领域 `ValidateValue` 接受 `json.RawMessage`；快照 `Values` 与控制台/内部 API 的 `value` 均为 typed JSON；`configspec`/`KeySpec` 携带复合约束；web-config 按类型渲染列表/键值/对象编辑器。无双读。

**Tech Stack:** Go 1.x、MySQL JSON、`pkg/configclient`、`pkg/config`、OpenAPI、Vue 3 + TypeScript（web-config）

**Spec:** `docs/superpowers/specs/2026-12-12-config-value-types-array-map-object-design.md`

## Global Constraints

- 无长期双读双写；切断以快照 JSON 必填 `schema_version=2` 为准
- 本期不支持 `array<object>` / `map<object>` / 深层嵌套
- 密钥仍走 `config_secret`，不进 `value_json` / 普通快照 `values`
- 注释与提交信息：简体中文；Conventional Commits；破坏性变更带 `!` 与 `BREAKING CHANGE:`
- 迁移序号：`000066`（当前最大为 `000065`）
- 与 DATA expand/contract 惯例的偏差：规格明确一次性切列，本计划接受同 MR 改名（须在 MR 说明）

---

## File Structure

| 路径 | 职责 |
|------|------|
| `pkg/configjson/`（新建） | canonical 序列化、`Hash`、标量/复合编解码助手 |
| `pkg/configspec/field.go` | `ValueType` 扩展、复合约束字段、`Default`/`EnvDefaults` 改为 `json.RawMessage` |
| `internal/configcenter/domain/value.go` | `HashValue` 改为哈希 canonical JSON 字节 |
| `internal/configcenter/domain/version.go` | `ValueText` → `ValueJSON json.RawMessage` |
| `internal/configcenter/domain/item.go` | `ValueType` 枚举扩展 |
| `internal/configcenter/domain/keyspec.go` | 复合约束 + `ValidateValue([]byte)` |
| `internal/configcenter/infrastructure/persistence/mysql.go` | 列读写 `value_json` |
| `internal/configcenter/infrastructure/memory/` | 内存仓储对齐 |
| `migrations/000066_config_item_version_value_json.{up,down}.sql` | 列迁移与数据转写 |
| `pkg/configclient/snapshot.go` | `schema_version`、`Values map[string]json.RawMessage` |
| `pkg/config/values.go` | `BindValues` 入参改为 RawMessage |
| `api/openapi/schemas/config/configcenter.yaml` 等 | `value`/`value_type`/约束 |
| `internal/*/config/fields.go` | 四键升格 |
| `frontend/apps/web-config/...` | 类型、mock、三编辑器 |
| `docs/design/configcenter/admin-console-api.md` 等 | 契约与计划标注 |

---

### Task 1: Canonical JSON 与哈希

**Files:**
- Create: `pkg/configjson/canonical.go`
- Create: `pkg/configjson/canonical_test.go`
- Modify: `internal/configcenter/domain/value.go`
- Modify: `internal/configcenter/domain/domain_test.go`（`TestHashValue`）

**Interfaces:**
- Produces: `configjson.Canonical(raw json.RawMessage) ([]byte, error)`；`configjson.Hash(raw json.RawMessage) (string, error)`；`domain.HashValueJSON(raw json.RawMessage) string`（内部调 configjson；非法 JSON panic 禁止，返回空并在 Validate 路径先校验）

- [ ] **Step 1: 写失败测试**

```go
func TestCanonicalObjectKeyOrder(t *testing.T) {
	got, err := configjson.Canonical(json.RawMessage(`{"b":1,"a":2}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"a":2,"b":1}`)
	if !bytes.Equal(got, want) {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestHashStableForReorderedObject(t *testing.T) {
	h1, err := configjson.Hash(json.RawMessage(`{"z":true,"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	h2, err := configjson.Hash(json.RawMessage(`{"a":1,"z":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 {
		t.Fatalf("hash mismatch %s vs %s", h1, h2)
	}
}
```

- [ ] **Step 2: 运行确认失败**

Run: `go test ./pkg/configjson/ -count=1`  
Expected: FAIL（包不存在或函数未定义）

- [ ] **Step 3: 最小实现**

`Canonical`：`json.Unmarshal` 到 `any`，再递归按 map 键排序后 `json.Marshal`（无 HTML escape）。`Hash`：对 Canonical 结果做 SHA-256 小写 hex。`domain.HashValue` 保留为「对字符串字节哈希」的过渡期包装仅用于未改完的调用点时，**本 Task 末尾**改为 `HashValueJSON`，并更新 `ItemVersion.Validate` 依赖（若尚未改字段，可先只加新函数，旧 `HashValue` 标注释「待 Task 3 删除」）。

推荐本 Task 只交付 `pkg/configjson` + `domain.HashValueJSON`，暂不改 `ItemVersion`。

- [ ] **Step 4: 测试通过**

Run: `go test ./pkg/configjson/ ./internal/configcenter/domain/ -count=1 -run 'Canonical|Hash'`

- [ ] **Step 5: Commit**

```bash
git add pkg/configjson internal/configcenter/domain/value.go internal/configcenter/domain/domain_test.go
git commit -F- <<'EOF'
feat(configcenter): 新增配置值 canonical JSON 哈希

- 背景：原生 JSON 值模型需要稳定 value_hash
- 影响：后续 version/快照共用 configjson.Hash
- 回滚：删除 pkg/configjson 即可
EOF
```

---

### Task 2: ValueType 与 KeySpec 复合校验

**Files:**
- Modify: `internal/configcenter/domain/item.go`（`ValueType` 常量与 `Valid`）
- Modify: `internal/configcenter/domain/keyspec.go`
- Modify: `internal/configcenter/domain/keyspec_test.go`
- Modify: `pkg/configspec/field.go`（同步枚举；复合字段；Default 仍可先保持 string，Task 6 再切 RawMessage——**本 Task 仅 domain 侧**）

**Interfaces:**
- Produces:
  - `ValueTypeArray` / `ValueTypeMap` / `ValueTypeObject`
  - `KeySpec` 新增：`ElementType ValueType`；`MapValueType ValueType`；`MinItems, MaxItems *int`；`UniqueItems bool`；`MinKeys, MaxKeys *int`；`ObjectFields []ObjectField`
  - `type ObjectField struct { Name string; ValueType ValueType; Required bool; ...标量约束可复用子集 }`
  - `func (s KeySpec) ValidateValue(raw json.RawMessage) error`（替换 `ValidateValue(string)`）

- [ ] **Step 1: 写失败测试**

```go
func TestKeySpecValidateValueArrayUnique(t *testing.T) {
	spec := KeySpec{
		Namespace: "platform", Key: "auth.jwt.audience",
		ValueType: ValueTypeArray, ElementType: ValueTypeString, UniqueItems: true,
		Description: "aud", Owner: "platform",
	}
	if err := spec.ValidateValue(json.RawMessage(`["a","a"]`)); err == nil {
		t.Fatal("expected unique violation")
	}
	if err := spec.ValidateValue(json.RawMessage(`["a","b"]`)); err != nil {
		t.Fatal(err)
	}
}

func TestKeySpecValidateValueMapAndObject(t *testing.T) {
	mapSpec := KeySpec{
		Namespace: "identity", Key: "identity.scim.group_role_map",
		ValueType: ValueTypeMap, MapValueType: ValueTypeString,
		Description: "map", Owner: "identity",
	}
	if err := mapSpec.ValidateValue(json.RawMessage(`{"":"x"}`)); err == nil {
		t.Fatal("empty key")
	}
	obj := KeySpec{
		Namespace: "test", Key: "demo.object",
		ValueType: ValueTypeObject,
		ObjectFields: []ObjectField{
			{Name: "host", ValueType: ValueTypeString, Required: true},
			{Name: "port", ValueType: ValueTypeInt, Required: true},
		},
		Description: "obj", Owner: "test",
	}
	if err := obj.ValidateValue(json.RawMessage(`{"host":"h"}`)); err == nil {
		t.Fatal("missing port")
	}
	if err := obj.ValidateValue(json.RawMessage(`{"host":"h","port":1}`)); err != nil {
		t.Fatal(err)
	}
}
```

同步改写既有 `TestKeySpecValidateValue`：入参改为 `json.RawMessage`（int 用 `5` 而非 `"5"`；bool 用 `true`；string/duration 用 `"..."` JSON 字符串；旧 json 类型用对象）。

- [ ] **Step 2: 运行确认失败**

Run: `go test ./internal/configcenter/domain/ -count=1 -run 'ValidateValue'`

- [ ] **Step 3: 实现 Valid + ValidateValue 分支**

规则：
- `array`：必须 JSON array；逐元素按 `ElementType` 校验；`UniqueItems` 对 canonical 元素去重；min/max items
- `map`：必须 object；键非空 string；值按 `MapValueType`
- `object`：必须 object；未知键拒绝；required 缺失拒绝；已知字段按类型校验
- 标量：按 JSON 种类解码（string 类型拒绝 JSON number 等）
- `json`：仅 `json.Valid`

更新所有 `ValidateValue(` 调用方签名（编译通过）；临时可在 app 层 `json.RawMessage(version.ValueText)` 若 version 未改——优先在本 Task 把调用改为准备接 `ValueJSON`。

- [ ] **Step 4: 测试通过**

Run: `go test ./internal/configcenter/domain/ -count=1`

- [ ] **Step 5: Commit**

```bash
git commit -F- <<'EOF'
feat(configcenter): 扩展 ValueType 与复合值校验

- 变更：新增 array/map/object；ValidateValue 改为 json.RawMessage
- 影响：所有写入校验调用方需同步
- 回滚：回退本提交
EOF
```

---

### Task 3: ItemVersion 改 ValueJSON 并贯通仓储/服务

**Files:**
- Modify: `internal/configcenter/domain/version.go`
- Modify: `internal/configcenter/domain/domain_test.go`
- Modify: `internal/configcenter/infrastructure/persistence/mysql.go`（INSERT/SELECT 列名与扫描类型）
- Modify: `internal/configcenter/infrastructure/memory/*.go`
- Modify: `internal/configcenter/app/item_service.go`、`release_service.go`、`snapshot_service.go`、`bootstrap.go` 等所有 `ValueText`
- Modify: 相关 `*_test.go`

**Interfaces:**
- Produces: `ItemVersion.ValueJSON json.RawMessage`；`Validate` 使用 `configjson.Hash` / `HashValueJSON`
- Consumes: Task 1–2

- [ ] **Step 1: 改领域模型与失败测试**

```go
// version.go
ValueJSON json.RawMessage

func (v ItemVersion) Validate() error {
	// ...
	canonicalHash, err := HashValueJSONErr(v.ValueJSON) // 返回 error 的变体
	if err != nil || v.ValueHash != canonicalHash {
		return fmt.Errorf("configcenter: value_hash does not match value_json")
	}
}
```

全仓替换标识符 `ValueText` → `ValueJSON`（测试夹具用 `json.RawMessage(`"10s"`)` 等）。

- [ ] **Step 2: 编译/测试暴露缺口**

Run: `go test ./internal/configcenter/... -count=1`  
Expected: 大量编译错误或失败 → 逐个修到绿（本 Task 目标）。

- [ ] **Step 3: MySQL 读写**

在代码中列名改为 `value_json`（迁移尚未执行时本地测试用 memory；集成测依赖 Task 4）。driver 扫描：`[]byte` → `json.RawMessage`。

- [ ] **Step 4: 全包测试通过（memory）**

Run: `go test ./internal/configcenter/... -count=1`

- [ ] **Step 5: Commit**

```bash
git commit -F- <<'EOF'
refactor(configcenter): 配置版本值改为 ValueJSON

- 变更：ItemVersion 与仓储/服务贯通 json.RawMessage
- 影响：须配合 000066 迁移后方可连真实库
- 回滚：回退本提交
EOF
```

---

### Task 4: 迁移 000066

**Files:**
- Create: `migrations/000066_config_item_version_value_json.up.sql`
- Create: `migrations/000066_config_item_version_value_json.down.sql`

**Interfaces:**
- Produces: 表结构 `value_json JSON NOT NULL`；存量按 `config_item.value_type` 转写

- [ ] **Step 1: 编写 up.sql**

逻辑要点（MySQL 8）：
1. `ADD COLUMN value_json JSON NULL`
2. 按 join `config_item` 的 `value_type` UPDATE：
   - string/duration/json：`CAST(value_text AS JSON)` 前需保证文本是合法 JSON 文档——对 string/duration 使用 `JSON_QUOTE(value_text)`；对已是 JSON 文本的 `json` 类型用 `CAST(value_text AS JSON)`
   - int/number：`CAST(value_text AS JSON)`（数字文本）
   - bool：仅允许 `true`/`false` 文本，转 JSON 布尔
3. 校验无 NULL 后 `MODIFY value_json JSON NOT NULL`
4. `DROP COLUMN value_text`
5. 注释更新

若纯 SQL 过脆：up 仅加列，转写由 `cmd/migrate` 同版本 Go 钩子或一次性 `scripts/` 工具——**优先纯 SQL**；bool/json 失败行使迁移报错。

- [ ] **Step 2: 编写 down.sql**

`ADD value_text`，从 `value_json` 回写：标量 `JSON_UNQUOTE`，复合 `CAST(value_json AS CHAR)` compact，再 `DROP value_json`。

- [ ] **Step 3: 门禁**

Run: `make check-migrations`  
Expected: PASS

- [ ] **Step 4: Commit**

```bash
git commit -F- <<'EOF'
build(migrations): 配置版本值列迁为 value_json

- 背景：原生 JSON 值模型
- 影响：部署前必须执行 000066；与 config-api 同窗口
- 回滚：迁移 down + 回退二进制
EOF
```

---

### Task 5: 快照 schema_version=2 与 configclient

**Files:**
- Modify: `pkg/configclient/snapshot.go`
- Modify: `pkg/configclient/http_source.go`
- Modify: `pkg/configclient/*_test.go`
- Modify: `pkg/configclient/store.go`（加载时检查 schema_version）
- Modify: `internal/configcenter/app/snapshot_service.go`（填充 Values 为 RawMessage、SchemaVersion: 2）
- Modify: 内部 REST 快照响应 DTO

**Interfaces:**
- Produces:
```go
type Snapshot struct {
	SchemaVersion int `json:"schema_version"`
	// ...
	Values map[string]json.RawMessage `json:"values"`
}
```
- `ValidateIntegrity`：对每个 value 用 canonical hash 与 items 比对
- 加载本地快照：`schema_version != 2` → 视为无效，删除/忽略并重拉

- [ ] **Step 1: 失败测试**

```go
func TestSnapshotRejectsMissingSchemaVersion(t *testing.T) {
	raw := []byte(`{"env":"local","namespace":"platform","values":{"k":"v"},"items":[],"snapshot_size":0,"snapshot_hash":"..."}`)
	// store.Load 或专用 Parse：期望错误或 ok=false
}
func TestSnapshotValuesNativeArray(t *testing.T) {
	s := Snapshot{
		SchemaVersion: 2,
		Values: map[string]json.RawMessage{"aud": json.RawMessage(`["a"]`)},
		// items/hash 对齐
	}
	// ValidateIntegrity 在 hash 对齐时通过
}
```

- [ ] **Step 2: 实现并跑测**

Run: `go test ./pkg/configclient/... ./internal/configcenter/app/ -count=1 -run 'Snapshot|Integrity'`

- [ ] **Step 3: Commit**

```bash
git commit -F- <<'EOF'
feat(configclient)!: 快照值改为原生 JSON 并要求 schema_version=2

BREAKING CHANGE: Snapshot.Values 类型变更；缺少 schema_version 的缓存失效
EOF
```

---

### Task 6: BindValues 与 configspec 默认值类型化

**Files:**
- Modify: `pkg/config/values.go`、`values_test.go`、`loader.go`
- Modify: `pkg/configspec/field.go` 及所有 `internal/*/config/fields.go` 构造辅助函数
- Modify: `internal/configcenter` 中 Field→KeySpec 适配（Default/EnvDefaults 转 RawMessage）

**Interfaces:**
- Produces: `BindValues(target any, values map[string]json.RawMessage) error`
- `configspec.Field.Default json.RawMessage`；`EnvDefaults map[string]json.RawMessage`
- 辅助：`configspec.StringDefault("x")` → `json.RawMessage(`"x"`)` 等，避免手写出错

- [ ] **Step 1: BindValues 测试**

```go
func TestBindValuesNativeJSONTypes(t *testing.T) {
	var cfg struct {
		Retries int `yaml:"retries"`
		Audience []string `yaml:"audience"`
	}
	err := config.BindValues(&cfg, map[string]json.RawMessage{
		"retries": json.RawMessage(`3`),
		"audience": json.RawMessage(`["admin"]`),
	})
	// assert
}
```

- [ ] **Step 2: 实现解码分支**（slice/map 直接 Unmarshal；标量按 kind）

- [ ] **Step 3: 批量改 Field 默认值字面量**（`Default: "info"` → `Default: json.RawMessage(`"info"`)`）

- [ ] **Step 4: 测试**

Run: `go test ./pkg/config/... ./pkg/configspec/... ./internal/platform/config/... ./internal/identity/config/... ./internal/filestore/config/... -count=1`

- [ ] **Step 5: Commit**

```bash
git commit -F- <<'EOF'
feat(pkg)!: BindValues 与字段默认值改为原生 JSON

BREAKING CHANGE: BindValues 入参与 configspec.Field.Default 类型变更
EOF
```

---

### Task 7: OpenAPI 与 HTTP 编解码

**Files:**
- Modify: `api/openapi/schemas/config/configcenter.yaml`（及 internal 快照 schema 若分离）
- Modify: `internal/configcenter/transport/rest/*.go`、`transport/admin/*.go`
- Run: `make openapi-artifacts` 或仓库惯用生成命令
- Modify: 生成客户端若入库

**Interfaces:**
- `value_type` enum + `array|map|object`
- `value` / `default`：无 type 限制的 JSON
- 声明/目录增加 `element_type`、`map_value_type`、`object_fields`、`unique_items` 等

- [ ] **Step 1: 改 YAML 契约**
- [ ] **Step 2: `make check-openapi`**（允许 breaking，按脚本要求基线）
- [ ] **Step 3: handler 用 `json.RawMessage` 绑定 body.value**
- [ ] **Step 4: handler 测试更新**
- [ ] **Step 5: Commit**

```bash
git commit -F- <<'EOF'
feat(api)!: 配置值与 value_type 支持原生 JSON 及复合类型

BREAKING CHANGE: ConfigItem.value 由 string 改为任意 JSON；枚举扩展
EOF
```

---

### Task 8: 四键声明升格 + object 测试夹具

**Files:**
- Modify: `internal/platform/config/fields.go`（`auth.jwt.audience`）
- Modify: `internal/identity/config/fields.go`（`allowed_scopes`、`group_role_map`）
- Modify: `internal/filestore/config/fields.go`（`allowed_categories`）
- Modify: 对应 `fields_test.go`
- Modify: `internal/configcenter/spec/env_defaults.go` overlay 默认值为 RawMessage 数组
- Add: domain 或 spec 测试中的 mock `object` 键（不进入生产 Fields 清单也可放在 `keyspec_test` / mock registry）

- [ ] **Step 1: 改声明为 Array/Map + 约束**（`UniqueItems: true` 等）
- [ ] **Step 2: 覆盖测试断言 ValueType**
- [ ] **Step 3: `go test` 相关包**
- [ ] **Step 4: Commit**

```bash
git commit -F- <<'EOF'
feat(configcenter): 升格 audience/scopes/categories/group_role_map 类型

- 变更：json → array/map；object 由测试夹具覆盖
- 影响：启动对账更新库内 value_type 元数据
EOF
```

---

### Task 9: web-config 类型、mock 与编辑器

**Files:**
- Modify: `frontend/apps/web-config/src/api/configcenter/types.ts`
- Modify: `frontend/apps/web-config/src/api/configcenter/mock-store.ts` 及 mock API
- Create: `frontend/apps/web-config/src/views/configcenter/components/ArrayValueEditor.vue`
- Create: `frontend/apps/web-config/src/views/configcenter/components/MapValueEditor.vue`
- Create: `frontend/apps/web-config/src/views/configcenter/components/ObjectValueEditor.vue`
- Modify: 配置项编辑入口组件（定位现有 json 弹窗并分支）
- Modify: `VersionDrawer.vue`、releases 类型标签
- Test: `frontend/apps/web-config/src/api/configcenter/__tests__/mock-api.test.ts` + 组件测（若项目有 vitest 组件测惯例则跟随）

**Interfaces:**
- `ConfigValueType` 扩展；`value: unknown`
- 目录项带 `element_type?`、`map_value_type?`、`object_fields?`、`unique_items?`

- [ ] **Step 1: 扩展 types + mock 四键与一条 object 样例**
- [ ] **Step 2: 单测 mock 读写原生 JSON**
- [ ] **Step 3: 实现三个编辑器，提交 `unknown` JSON**
- [ ] **Step 4: `make frontend-check`（或 web-config 包内 check 脚本）**
- [ ] **Step 5: Commit**

```bash
git commit -F- <<'EOF'
feat(configcenter): 配置台支持 array/map/object 编辑器

- 变更：原生 JSON 提交；mock 覆盖四键与 object 样例
EOF
```

---

### Task 10: 文档与验收

**Files:**
- Modify: `docs/design/configcenter/admin-console-api.md`
- Modify: `docs/plans/configcenter/module-config-field-plan.md`（标注本期落地）
- Modify: `docs/runbooks/config-center.md`（若存在；否则短节加入 configcenter runbook）— 迁移顺序、冒烟、回滚
- Modify: spec 状态已是「已审阅通过」；计划完成后可在 spec 加「实现跟踪」链接

- [x] **Step 1: 更新 admin-console-api：value_type、控件表、value 类型、schema_version**
- [x] **Step 2: 更新 module-config-field-plan 进度句**
- [x] **Step 3: runbook：部署顺序 DB → config-api → 业务/web-config；冒烟四键**
- [x] **Step 4: Commit**

```bash
git commit -F- <<'EOF'
docs(configcenter): 同步 array/map/object 与原生 JSON 契约说明
EOF
```

---

### Task 11: 合入前门禁

- [ ] **Step 1:** `go test ./pkg/configjson/... ./pkg/configclient/... ./pkg/config/... ./pkg/configspec/... ./internal/configcenter/... -count=1`
- [ ] **Step 2:** `make check-migrations`
- [ ] **Step 3:** `make check-openapi`（记录 breaking 已声明）
- [ ] **Step 4:** 前端 check
- [ ] **Step 5:** 本地若有 DB：`make local-migrate` 后手动冒烟 audience 读写与发布（无连接串写入文档）

---

## Spec coverage（自检）

| 规格章节 | 任务 |
|----------|------|
| §3 值模型/存储/约束 | Task 1–4 |
| §4 快照/BindValues/OpenAPI | Task 5–7 |
| §5 迁移与四键/object 策略 | Task 4、8 |
| §6 配置台控件 | Task 9 |
| §7 测试文档验收 | Task 2/5/6/9/10/11 |
| 非目标嵌套/双写/密钥 | Global Constraints |

## Placeholder scan

无 TBD；迁移若纯 SQL 不足允许改用 Go 转写但须在 Task 4 提交说明中写明实际策略。
