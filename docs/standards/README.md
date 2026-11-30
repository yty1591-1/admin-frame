# 工程规范

返回[工程文档](../README.md)。架构与分层规则见[架构总纲](../architecture/overview.md)。适用范围、规则编号、门禁和例外流程以各规范正文为准。落地进度与人工治理事项见[规范路线图](./standards-roadmap.md)。

## 开发与评审

- [代码风格](./code-style.md)与[注释](./comment-standards.md)由格式检查和 `golangci-lint` 校验。
- [前端](./frontend-standards.md)规范的生效状态见正文，已配置的检查可通过 `make frontend-check` 执行。
- [API](./api-standards.md)与[代码生成](./codegen-standards.md)分别对应 `make check-openapi` 和 `make check-codegen`。
- [测试](./testing-standards.md)与[性能](./performance-standards.md)分别对应 `make test-ci` 和 `make check-perf`。
- [依赖](./dependency-standards.md)与[许可证](./license-standards.md)分别对应 `make check-deps` 和 `make check-license`。

## 合入与发布

- [Git](./git-standards.md)覆盖分支保护、提交与 PR，仓库侧检查入口为 `make check-git`。
- [持续集成](./ci-standards.md)定义托管平台的必跑项，本地入口为 `make ci`。
- [发布](./release-standards.md)覆盖制品、验签与回滚，检查入口包括 `make check-release` 和 `make check-sbom`。

## 生产治理

- [安全](./security-standards.md)与[审计](./audit-standards.md)覆盖安全基线、审计契约与保留边界。
- [配置](./config-standards.md)与[数据](./data-standards.md)覆盖配置来源、变更与数据库迁移要求。
- [可靠性](./reliability-standards.md)、[可观测性](./observability-standards.md)与[值班手册](./runbook-standards.md)覆盖运行保障、告警和事故响应。
