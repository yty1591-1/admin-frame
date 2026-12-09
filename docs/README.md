# 工程文档

本页是 `admin-frame` 工程文档的入口。按当前任务查阅对应文档，各专题内的规则编号、状态和验收证据由原文维护。

## 快速入口

- **本地开发**：[启动与调试](./guides/local-development.md)、[数据库迁移](./guides/migration-guide.md)。
- **架构与方案评审**：[架构总纲](./architecture/overview.md)、[架构决策记录](./adr/)、[领域设计](#领域设计)。
- **提交与发布**：[工程规范](./standards/README.md)、[发布检查清单](./release/CHECKLIST.md)、[供应链验证](./release/supply-chain.md)、[镜像保留策略](./release/retention.md)。
- **部署与演练**：[kind 部署验证](./guides/deploy-kind-verify.md)、[本机生产环境演练](./guides/prod-rehearsal.md)。
- **值班与事故**：[值班手册](./runbooks/README.md)、[告警目录](./runbooks/ALERTS.md)、[事故响应](./incident/README.md)、[排班与交接](./oncall/ROTATION.md)。
- **计划与追溯**：[活跃计划](./plans/README.md)、[历史归档](./archive/README.md)。

## 文档归属与效力

| 路径 | 内容 | 使用方式 |
|---|---|---|
| [`architecture/`](./architecture/) | 跨领域架构总纲 | 架构评审与分层门禁的依据 |
| [`standards/`](./standards/) | 工程硬约束、门禁与例外流程 | 按文首状态判断是否生效，草案的已有门禁按实际配置执行 |
| [`adr/`](./adr/) | 决策、理由、选项与后果 | 已接受的决策在其适用范围内生效，替代关系以 ADR 元数据为准 |
| [`design/`](./design/) | 领域边界、交互与实现设计 | 作为实现与评审依据，发现与代码不一致时核对契约并同步修订 |
| [`guides/`](./guides/) | 开发、部署、迁移和演练操作 | 按环境、前置条件与验证步骤执行 |
| [`reference/`](./reference/)、[`audit/`](./audit/)、[`iam/`](./iam/)、[`perf/`](./perf/)、[`codegen/`](./codegen/) | 清单、字典与基线 | 供查询和门禁对账，效力由对应规范定义 |
| [`runbooks/`](./runbooks/)、[`incident/`](./incident/)、[`oncall/`](./oncall/)、[`release/`](./release/) | 值班、事故与发布手册，含演练证据 | 流程按对应规范执行，演练记录用于追溯 |
| [`plans/`](./plans/) | 活跃方案、排期与验收 | 以计划正文的状态、范围与验收标准为准 |
| [`archive/`](./archive/) | 已关闭计划、历史评审与验收记录 | 用于追溯 |

### 领域设计

- 身份认证与联邦接入：[认证与会话](./design/identity/identity-authn.md)、[SLO 与容量](./design/identity/identity-slo.md)、[威胁模型](./design/identity/threat-model.md)、[IdP 配置模板](./design/identity/idp-config-templates.md)。
- 授权与租户：[IAM 权限模型](./design/iam/rbac-iam.md)、[租户数据生命周期](./design/tenant/tenant-data-lifecycle.md)。
- 文件与基础设施：[文件存储域](./design/filestore/filestore.md)、[对象存储驱动](./design/storage/storage-s3-oss.md)、[通知渠道](./design/notification/notification-channels.md)。
- 机器人网关：[平台四层接口目标态](./design/robotgateway/platform-api-surfaces.md)、[后端接入需求基线](./design/robotgateway/backend-integration-requirements.md)。
- 配置中心：[配置中心规划与评审](./plans/configcenter/config-center-plan.md)同时承载设计基线与后续计划，相关决策和约束见 [`adr/`](./adr/) 与[配置规范](./standards/config-standards.md)；管理台（web-config）接口与字段见[管理台接口与字段设计](./design/configcenter/admin-console-api.md)。

### 参考清单

- [数据资产清单](./reference/data-inventory.md)、[IAM 权限点](./iam/PERMISSIONS.md)、[审计事件](./audit/EVENTS.md)与[审计字段](./audit/FIELDS.md)。
- [生成物清单](./codegen/MANIFEST.md)、[微基准](./perf/BASELINES.md)与[全链路压测基线](./perf/LOAD_BASELINES.md)。

## 维护约定

1. **新增与命名。** 按上表选择目录，通用文件名使用小写短横线。目录入口使用 `README.md`，ADR 沿用四位编号，脚本消费的既有清单和制品路径按其约定维护。
2. **文首与结构。** 使用一个一级标题。维护中的规范、设计与计划在文首标明状态、适用范围、维护责任和最后更新日期。规范列出规则编号、对应门禁与例外流程。指南和 Runbook 写清前置条件、操作、预期结果与恢复方式。计划在正文集中维护状态、验收与证据。
3. **单一来源。** 一个结论由一份文档维护，其余入口链接到原文。更改约束时核对关联 ADR、Review 清单和 CI 脚本。移动文档时同步更新仓库内引用、告警中的手册路径和读取文档的脚本，再运行 `make check-doclinks` 和相应门禁。
4. **归档。** 事项已关闭、有效结论已回写、文档已退出排期与验收后，迁入 `archive/` 并登记索引。保留历史内容，失效的历史引用标明对应版本或提交。
5. **历史迁移。** 已存在的 SQL 迁移保留原始内容，避免仅修改注释导致校验和变化。其中旧路径 `docs/identity-authn.md`、`docs/rbac-iam.md`、`docs/filestore.md` 分别对应 `design/identity/`、`design/iam/`、`design/filestore/` 下的同名文件；`docs/config-center-plan.md` 对应 `plans/configcenter/config-center-plan.md`。
