# Task 11 Report：合入前门禁

**Status:** PARTIAL（核心 Go/迁移/OpenAPI/本地 migrate 通过；前端全量与 typecheck 未过；冒烟未做）  
**Commit:** `68edd736` — `docs(configcenter): 澄清迁移后 value_hash 须 republish 对齐`  
**Date:** 2026-12-12

---

## Summary

按 Task 11 brief 跑合入前门禁：config 相关 Go 测试、`check-migrations`、`check-openapi` 通过；澄清设计规格 §5.1 与 runbook 一致（`000066` 不重算 `value_hash`，须 republish/rebuild）。全量 `make frontend-check` 失败；`web-config` vitest 通过、typecheck 失败。补跑 `make local-migrate` 成功（应用 `000066`）；audience 读写/发布冒烟未做（需 config-api 等进程在线）。

---

## Gate results

| # | 命令 | 结果 | 备注 |
|---|------|------|------|
| 1 | `go test ./pkg/configjson/... ./pkg/configclient/... ./pkg/config/... ./pkg/configspec/... ./internal/configcenter/... -count=1` | **PASS** | 全部 `ok` / `no test files`；exit 0 |
| 2 | `make check-migrations` | **PASS** | 含 `000066` 配对；DATA-03 OK |
| 3 | `make check-openapi` | **PASS** | validate OK；`WARN: no git base ref; skipping breaking checks`（breaking 已在契约中声明，本机无 base ref 未跑 oasdiff breaking） |
| 4a | `make frontend-check` | **FAIL** | lint 失败（oxlint/oxfmt/eslint）；含 web-config 与 web-admin 既有/WIP 问题；exit 1 |
| 4b | `pnpm --filter @vben/web-config typecheck` | **FAIL** | `items/index.vue` 三处 `unknown` 赋值（432/823/849）；exit 2 |
| 4c | `pnpm --filter @vben/web-config exec vitest run` | **PASS** | 2 files / 17 tests |
| 5a | `make local-migrate` | **PASS** | 初判超时跳过；Docker 探测事后成功（`local.env` 已存在）。补跑：`up: 1 migration(s)` → `000066_config_item_version_value_json` OK（422ms）；未编造连接串 |
| 5b | audience 读写/发布冒烟 | **SKIPPED** | 仅 migrate；未拉起 config-api/业务进程做手动冒烟 |

### Go test 包明细

- `pkg/configjson` ok
- `pkg/configclient` ok
- `pkg/config` ok
- `pkg/configspec` no test files
- `internal/configcenter/{app,domain,infrastructure/memory,observability,spec,transport/admin,transport/rest}` ok
- `internal/configcenter/infrastructure/persistence` no test files

### Frontend FAIL 摘要（不全量粘贴）

- `make frontend-check`：`ERROR Lint failed`（oxlint type-aware、oxfmt check、eslint）；示例含 `mock-api.test.ts` non-null assertion、`items/index.vue` nested ternary / union sort、`web-admin` IAM import style 等。
- typecheck：`Type 'unknown' is not assignable to type 'string' | SelectValue | …`（配置项编辑控件）。

---

## Docs fix

| 文件 | 变更 |
|------|------|
| `docs/superpowers/specs/2026-12-12-config-value-types-array-map-object-design.md` §5.1 | 澄清：`000066` 不重算历史 `value_hash`；部署后须 republish/重建快照对齐 canonical JSON |

Commit message（若提交）：

```text
docs(configcenter): 澄清迁移后 value_hash 须 republish 对齐

- 背景：§5.1 原写「迁移重算 value_hash」，与 000066 实现及 runbook 矛盾
- 变更：写明 000066 不重算存量哈希，须重新发布或重建生效快照
- 影响：仅设计规格措辞；无代码/契约行为变化
- 回滚：无需回滚
```

---

## Follow-ups

1. ~~修复 `web-config` typecheck（`items/index.vue` unknown）并收敛 lint~~（见下方 Frontend type/lint fix）。
2. 拉起 config-api 后按 runbook 对 audience 等四键读写与发布冒烟，并 republish 对齐 `value_hash`（`000066` 已在本机库应用）。
3. CI 有 git base ref 时复跑 `make check-openapi` 的 breaking 检查（本机已声明跳过）。
4. 收敛其余 WIP：`web-admin` IAM import style、web-config `audit/releases/secrets/auth` 既有 oxlint、未提交的 releases/mock-store 改动，再跑通 `make frontend-check`。

---

## Frontend type/lint fix（Task 11 阻塞项）

**Status:** DONE（web-config typecheck + vitest；全量 frontend-check 仍因 out-of-scope WIP 失败）  
**Commit:** `fix(configcenter): 修复配置台原生 JSON 编辑的类型与 lint`

### 变更

- `items/index.vue`：`drafts` 保持 `unknown`；复合/json 草稿保留结构化值；标量控件经 `draftAsText`/`setDraftText` 收窄；去掉 nested ternary；修正 length / union 排序。
- `MapValueEditor.vue` / `FlagDrawer.vue` / `mock-api.test.ts`：去掉 non-null assertion，补 length 检查。
- 编辑器与测试文件 oxfmt。

### 验证

| 命令 | 结果 |
|------|------|
| `pnpm --filter @vben/web-config typecheck` | **PASS** |
| `pnpm --filter @vben/web-config exec vitest run` | **PASS**（2 files / 17 tests） |
| `make frontend-check` | **FAIL**（out-of-scope） |

### Out-of-scope WIP（未纳入本提交）

- `web-admin` IAM：`import(consistent-type-specifier-style)`
- web-config 既有/WIP：`audit.ts` / `releases.ts` / `secrets.ts` / `items.ts` / `auth.ts` 等 `no-await-expression-member`；工作区未提交的 `releases/index.vue`、`mock-store.ts` 功能改动
- oxfmt check 仍报其它未暂存文件格式问题
