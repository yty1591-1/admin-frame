---
name: pr-ready
description: >-
  Prepares Admin Frame changes for commit/MR: scope split, conventional commit
  message, and make gate checklist. Use when the user asks to commit, open MR/PR,
  合入前自检, 提交信息, pr-ready, make ci, or review staged changes for merge.
---

# 合入前就绪

把当前改动收敛到可评审、可门禁的状态。不替代用户明确的「请提交 / 请开 MR」指令。

## 必读（按需打开）

- `.cursor/rules/git-commit-message.mdc`（与 `.trae/rules/git-commit-message.md` 镜像）
- `docs/standards/git-standards.md`
- `docs/standards/README.md`（门禁入口索引）

## 流程

1. **取证**：`git status`、`git diff`、`git diff --cached`、最近 `git log`；只依据真实 diff，不编造 Issue/需求号。
2. **安全扫描感知识别**：若 diff 含疑似密钥、Token、私钥、生产连接串、真实 PII → **停止**，先要求移出并清理，不生成提交信息。
3. **拆分判定**：一个提交只回答一个问题。必须拆开的组合：
   - 功能 + 无关重构
   - 格式化 + 逻辑
   - 依赖升级 + 业务
   - 多无关 scope
   - 生成物与无关手改
4. **分类**：按 commit 规则选唯一 `type` / `scope`；破坏性变更加 `!` 与 `BREAKING CHANGE:`。
5. **门禁**：按改动面跑下方清单；失败先修。
6. **输出**：默认给出一条可直接使用的 Conventional Commit 消息（中文 subject，首行与 body 空行）；用户未要求则**不要**自行 `git commit` / `git push`。

## 按改动面的门禁

| 改动 | 至少执行 |
|------|----------|
| Go 业务 / 分层 | `make fmt`、`make lint`、`make check-layering` |
| transport import | `make check-transport` |
| OpenAPI | `make check-openapi` |
| 生成物 / MANIFEST | `make check-codegen` |
| migrations | `make check-migrations` |
| 前端 | `make frontend-check` |
| 合入前尽量 | `make ci`（需严格环境）；无 MySQL 全量时说明已跑子集 |

密钥相关还可：`make secrets`（gitleaks）。

## 提交信息要点

- 格式：`<type>(<scope>): <subject>`
- subject：动宾、动词开头、无句号、无 emoji；中文建议 ≤ 40 字
- body：写为什么与影响（配置/迁移/契约/兼容性必写）
- 禁止：`update` / `wip` / `修改` 等无信息量描述；禁止 AI 署名 footer

## 禁止

- `--no-verify` 绕过 hook（用户未明文要求时）
- 把临时调试文件、覆盖率产物、本地可执行文件纳入提交
- 未受请求时主动 commit / push / 改 git config
