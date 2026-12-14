---
name: go-feature-change
description: >-
  Implements or modifies Go domain/app/infrastructure/transport code under
  Admin Frame layering and make gates. Use when changing internal/*/app|domain|
  infrastructure|transport, cmd/*, pkg/*, shared contracts, or when the user
  mentions 后端功能、Go 用例、Handler、仓储、分层、check-layering.
---

# Go 功能变更

按本仓库分层实现或修改 Go 业务。规范正文是真相源，本技能只给流程与门禁。

## 必读（按需打开，勿整份粘贴进回复）

- `docs/architecture/overview.md` §三～§六（目录、端、分层、依赖）
- `docs/standards/code-style.md`（S-01～S-12）
- `docs/standards/comment-standards.md`（触及导出符号时）
- 同域现有代码：`internal/<domain>/{domain,app,infrastructure,transport}`

对照样例域（就近选一个读结构，勿另起目录习惯）：`iam`、`identity`、`tenant`、`configcenter`。

## 落点规则

| 内容 | 位置 |
|------|------|
| 业务规则 / 聚合 / 仓储接口 | `internal/<domain>/domain/` |
| 用例、事务、幂等 | `internal/<domain>/app/` |
| DB/MQ/外部客户端实现 | `internal/<domain>/infrastructure/` |
| HTTP DTO / Handler / 路由 | `internal/<domain>/transport/{admin,biz,c}/`（或同层 `rest`） |
| 本仓库横切契约（错误码、信封、Principal） | `internal/shared/` |
| 可跨项目复用的原语 | `pkg/`（禁止 import `internal/*`） |
| 进程装配 | `cmd/<process>/`（只注册本端 transport） |

依赖方向：`transport → app → domain ← infrastructure`；`platform` 由 `cmd` 注入。

## Transport 文件布局（MUST）

真相源：`docs/architecture/overview.md` §5.2。全业务域适用。

1. **DTO/VO 与 Handler 分文件**：请求/响应/列表信封进 `dto.go` 或同包 `*_dto.go`；禁止在 Handler 方法内嵌协议 `struct`。
2. **按端维护**：只改本端 transport；禁止跨端 import Token / DTO / Handler。
3. **按资源拆分**：域面窄时 `handler.go` + `dto.go` + `router.go` 即可；代码量或资源面增大后按资源拆同包文件（如 `item_handler.go`、`secret_dto.go`），不为拆文件另建子包。
4. 映射函数（`toXxxView`）可与对应 Handler 同文件；协议类型本身必须在 dto 文件。

新增/改动 HTTP 面时：先确认落点端与资源文件，再写 DTO，最后写 Handler/路由。

## 流程

1. 定域与端（`admin` / `biz` / `c`）。禁止跨端复用 Token、DTO、Handler。
2. 先改 `domain` / `app`，再写 `infrastructure` 实现，最后加本端 `transport`（DTO 与 Handler 分文件）。
3. 错误与信封走 `internal/shared/apperr`、`internal/shared/apiresp`；禁止业务里散落裸 `errors.New` 或直写 `pkg/httpx` 自造码。
4. 权限判定复用 `pkg/rbac` + `internal/shared/authz` + `internal/security`，禁止域内另起一套。
5. B 端查询/变更 SQL 必须带租户条件；C 端强制资源归属。
6. 测试：表驱动单测优先；需要则补 `tests/` 或域内 integration。Helper 调 `t.Helper()`。
7. 涉及 OpenAPI / 迁移 / 配置密钥时，停下来改走对应技能，勿与无关重构混提交。

## 禁止

- `domain` / `app` 依赖具体 Web 框架、SQL 驱动细节或他端 `transport`
- transport 编写业务规则或开事务
- 在 Handler 文件内定义/内嵌请求响应 DTO；跨端共享 DTO 包
- 请求路径裸飞 goroutine；后台任务进 `cmd/worker`
- 无说明忽略 error；日志打印密钥 / PII 明文
- 为抽象而抽象的多余接口；接口定义在消费侧

## 完成门禁

按改动面选择执行（失败先修再继续）：

```bash
make fmt
make lint
make check-layering
make check-transport   # 若改了 transport import
```

租户 / 鉴权相关再跑：`make check-tenant`、`make check-authz`。合入前按 `pr-ready` 技能收敛。
