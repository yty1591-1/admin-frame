---
name: openapi-change
description: >-
  Changes Admin Frame OpenAPI contracts and keeps implementation in sync.
  Use when editing api/openapi/**, adding/changing HTTP endpoints, DTO fields,
  error codes in contracts, or when the user mentions OpenAPI、契约、API 变更、
  check-openapi、oasdiff、breaking change.
---

# OpenAPI 契约变更

契约优先：先改分端 OpenAPI 源，再改实现；同 MR 对齐。派生产物不入库。

## 必读（按需打开）

- `docs/standards/api-standards.md`（API-01～API-13）
- `docs/standards/codegen-standards.md`（GEN-01～GEN-07）
- `docs/codegen/MANIFEST.md`
- 源目录：`api/openapi/`

## 源结构

| 端 | 入口 | 路径前缀 |
|----|------|----------|
| A | `api/openapi/admin.yaml` | `/admin/v1` |
| 配置台 | `api/openapi/config.yaml` | `/config/v1` |
| B | `api/openapi/biz.yaml` | `/biz/v1` |
| C | `api/openapi/c.yaml` | `/c/v1` |

- 入口只做装配；具体 operation 在 `paths/<端>/<域>.yaml`
- 模型在 `schemas/<端>/<域>.yaml`；共用组件仅 `components.yaml`
- **API-13**：`paths/{biz,c}` 与 `schemas/{biz,c}` 不得引用 `schemas/admin`；跨端共享在本端维护同名副本
- 响应信封：`code` / `message` / `data` / `trace_id`；错误码与 `internal/shared/apperr` 同步（只增不减）
- 列表：`page`、`page_size`（上限 100）；C 端写操作契约要求 `Idempotency-Key`

## 流程

1. 确认端与域；破坏性变更须提升该端 `info.version` **major**，并写清迁移路径。
2. 改对应 `paths/`、`schemas/`，再在入口加 `$ref`（若新文件）。
3. 弃用字段标 `deprecated: true` + `x-deprecated-since`（ISO 日期）。
4. 同步实现：`internal/<domain>/transport/<channel>/` 与 app 用例；禁止长期「先上线后补契约」。
5. 需要本地预览/客户端类型时：`make openapi-artifacts`（输出 `dist/`，**不提交**）。
6. 生成的 `Code generated` / `DO NOT EDIT` 文件禁止手改业务；改源后按 MANIFEST 重新生成。

## 禁止

- 改实现却不同步 OpenAPI（或反向长期漂移）
- B/C 契约引用 admin schema
- C 端暴露运营内部字段；B 端信任客户端伪造的跨商户范围
- 把 `dist/openapi/**` 派生产物提交进仓库
- 用手改生成文件绕过 GEN-03

## 完成门禁

```bash
make check-openapi
make check-codegen    # 触及生成物 / MANIFEST 时
```

实现层改动另按 `go-feature-change` 跑 `make lint` / `make check-layering`。
