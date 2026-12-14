# 注释规范（生产级硬约束）

> 本文件是 `.cursor/rules/comment-standards.mdc` 的镜像；修改须同时提交两处，并与 `docs/standards/comment-standards.md` 保持一致。
> 适用范围：本仓库全部代码注释（含 Go godoc、脚本说明、AI 新写/改写的注释）。
> 效力：与 `docs/standards/comment-standards.md` 同级；冲突时以该文档为准并同步修订本规则。

---

## 1. 语言（C-11，MUST）

- **注释正文必须使用简体中文**。
- 禁止以英文句子作为注释主体（含包注释、导出/非导出说明、`nolint` 原因、忽略 error 说明）。
- 允许保留原文的仅限：标识符、类型名、错误码、配置键、算法名、协议/API 字段等专有名词。
- 同一段注释内不得中英整句混排（专有名词除外）；中文句子以 `。` 结尾。

```go
// ❌ BAD
// EnsureAutoSecrets seeds missing secrets for prod-like environments.

// ✅ GOOD
// EnsureAutoSecrets 对敏感键按声明缺项策略幂等补齐。
```

---

## 2. 结构硬约束（摘要）

| ID | 约束 |
|----|------|
| C-01 | 非 `main` / 非 `_test` 包必须有包注释 |
| C-02 | 导出符号必须有 godoc |
| C-03 | 导出注释必须以声明名称开头 |
| C-05 | 禁止无意义复述型注释 |
| C-06 | `//nolint` 必须写 linter 名 + 简短中文原因 |
| C-07 | 忽略 error 必须注释说明为何可忽略 |
| C-10 | 改行为必须同 MR 改注释 |

完整条款见 `docs/standards/comment-standards.md`。

---

## 3. AI 执行要求

1. **新写或改写注释默认简体中文**；发现英文整句注释时，在触及该文件的同一变更中改为简体中文（除非用户明确要求只改逻辑、不动注释）。
2. 导出 godoc：`// Name 中文说明。`，说明写行为/边界/不变量，不复述标识符。
3. 不编造需求编号；不把 PR 说明里的背景只留在对话里——关键不变量写进代码注释。
4. 生成代码时同步补齐 C-01/C-02；不要留下英文 TODO/FIXME 正文（可用「待办：…」）。
