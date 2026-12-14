---
name: frontend-feature
description: >-
  Implements Admin Frame frontend features in web-admin / web-biz under FE
  layering and make frontend-check. Use when editing frontend/**, Vue/TS pages,
  routes, permissions, API clients, or when the user mentions 前端、管理台页面、
  web-admin、web-biz、frontend-check.
---

# 前端功能变更

在现有前端工程内改功能；设计稿走 `admin-frame-page-design` / `open-pencil`，本技能只管实现。

## 必读（按需打开）

- `docs/standards/frontend-standards.md`（FE-*；草案条目以门禁与 Review 为准）
- `docs/standards/api-standards.md`（对接契约时）
- 应用：`frontend/apps/web-admin`、`frontend/apps/web-biz`
- 共享：`frontend/packages/**`
- 设计令牌：`frontend/packages/@core/base/design/src/design-tokens/`

## 边界

| 规则 | 要求 |
|------|------|
| FE-01 | `web-admin` 与 `web-biz` **禁止互相 import**；共享代码上移 `packages/**` |
| 端差异 | 只留在路由入口、页面、适配器 |
| 契约 | 以后端 OpenAPI / 已生成类型为准；不要手写漂移的 URL 与字段字典 |
| 权限 | 路由/菜单/按钮与 IAM 权限点对齐，禁止只靠隐藏按钮做鉴权 |

## 流程

1. 定应用（admin 或 biz）与页面/模块边界；能复用则进 `packages`，禁止两端互拷。
2. 对照同应用现有页面的数据请求、列表查询、权限与布局模式，保持一致。
3. 需要新后端字段/接口时，先走 `openapi-change` + 后端实现，再对接前端。
4. 样式优先用设计令牌与现有组件；不要平行发明一套视觉体系。
5. 文案与错误展示走统一信封字段（`code` / `message` / `trace_id`）。
6. 不做与任务无关的大范围格式化或依赖升级。

## 禁止

- `apps/web-admin` ↔ `apps/web-biz` 互相引用
- 把密钥、Token、生产连接串写进前端仓库或提交到 git
- 仅前端校验作为安全边界（写操作以后端鉴权为准）
- 为对齐设计而复制整页到另一端应用

## 完成门禁

```bash
make frontend-check
```

说明：`frontend-check` 未并入默认 `make ci`（网络/耗时）；合入仍依赖 CI `frontend` job。涉及契约时另跑 `make check-openapi`。
