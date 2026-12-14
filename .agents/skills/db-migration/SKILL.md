---
name: db-migration
description: >-
  Adds or reviews SQL schema migrations for Admin Frame. Use when editing
  migrations/**, cmd/migrate, schema/index/tenant columns, or when the user
  mentions 迁移、migration、up.sql、down.sql、check-migrations、expand/contract.
---

# 数据库迁移

唯一 schema 变更入口是 `migrations/` + `cmd/migrate`。禁止业务进程自动 migrate。

## 必读（按需打开）

- `docs/standards/data-standards.md`（DATA-01～DATA-08）
- `docs/architecture/overview.md` §十四
- 现有文件：`migrations/*.up.sql` / `*.down.sql`

## 命名与成对

```text
migrations/<NNNNNN>_<desc>.up.sql
migrations/<NNNNNN>_<desc>.down.sql
```

- 序号：六位十进制，单调递增
- 描述：小写蛇形（如 `add_config_releases_index`）
- 每个 up **必须**有对称 down；不可逆变更须 ADR，且 down 显式失败并注明 ADR 编号

## 流程

1. 查看当前最大序号，分配下一个 `NNNNNN`。
2. 优先 expand（加表/加列/加索引），避免一次 MR 混入无关域的大表变更。
3. 商户相关表具备 `merchant_id`（或等价）及索引；列表/更新/删除路径的 SQL **必须**带租户条件。
4. SQL 一律参数化占位由应用层保证；迁移文件本身写清约束与索引。
5. 发布顺序：expand → 部署兼容代码 → contract（删旧列/索引须确认无流量）。
6. 代码侧仓储/查询与迁移同 MR 或按兼容顺序拆分；实现走 `go-feature-change`。
7. MR/说明中写清：背景、影响表、是否锁表、回滚方式。

## 禁止

- 在 `cmd/*-api` / `cmd/worker` 启动路径 AutoMigrate 或自动执行迁移
- 把「手工改生产库」当常规手段
- 只有 up 没有 down（除非 ADR 声明不可逆且 down 显式失败）
- 破坏性删列与不兼容代码同一步上线（须 expand/contract）

## 完成门禁

```bash
make check-migrations
make check-migration-gate   # 若改动触及门禁脚本覆盖面
```

本地验证（环境已就绪时）：`make local-migrate` 或文档中的 migrate 入口；不要在提示词里编造连接串。
