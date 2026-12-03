# 活跃计划

返回[工程文档](../README.md)。本页按领域提供入口，状态、范围、负责人和验收证据以各计划正文为准。已关闭并完成回写的计划见[历史归档](../archive/README.md)。

## 跨领域

- [剩余工作规划](./remaining-work-plan.md)汇总 `v1.5.0` 之后的 P0 收口、robot-gateway 契约对齐、前端取证与触发式 P2。

## 平台与配置中心

- [生产就绪实施计划](./platform/production-readiness-implementation-plan.md)维护平台能力缺口、触发条件与验收状态。
- [公共能力包路线图](./platform/pkg-roadmap.md)登记 `pkg/` 能力与按需补齐项。
- [配置中心规划与评审](./configcenter/config-center-plan.md)同时记录已评审的设计基线与后续里程碑。

## 前端

- [前端规范与门禁整改](./frontend/frontend-remediation-plan.md)记录前端工程治理任务及验收条件。
- [公共内核立项](./frontend/frontend-app-kernel-brief.md)与[迁移清单](./frontend/frontend-app-kernel-migration.md)分别维护立项边界、迁移差异和回归矩阵。
- [机器人网关管理页面规划](./frontend/robotgateway-admin-pages-plan.md)把后端已就绪的设备、验签公钥与版本台账接口落成 `web-admin` 页面，含 3 条阻断前端的契约缺陷（分页参数、吊销下发结果、首版预置语义）与三页信息架构。

## 文件存储

- [文件存储整改计划](./filestore/filestore-remediation-plan.md)记录已关闭的整改项和剩余运维挂账。

## 机器人网关

- [ROS 网关接入文档包](./ros-gateway/README.md)是 `ros-gateway` 0.1.0 面向平台后端的上游契约快照（隧道协议、接入要求、能力清单、Registry OpenAPI），只读参考，不在本仓库回写状态；本仓库侧的落地任务见[剩余工作规划](./remaining-work-plan.md) `RW-10`～`RW-17`。
- [机器人网关契约对齐开发规划](./robotgateway/contract-alignment-plan.md)把 `RW-10`～`RW-17` 落成按序执行的 `GA-01`～`GA-13`，含 `RW-10` 裁决、双版本兼容策略与控制面/数据面分期。
- [GA-12/GA-13 任务清单](./robotgateway/ga12-ga13-task-list.md)把隧道多副本会话亲和（ADR-0023）展开为 `T1`～`T13`，含动手前 5 条裁决、注册表数据契约与验收矩阵。
- [机器人 Admin 监控与控制台规划](./robotgateway/admin-control-console-plan.md)规划 A 端用户经 admin-api 安全调用 robot-tunnel 的监控、命令式操作与后续受限运动控制，含权限、安全、审计和灰度验收。
- [管理页面（A 端）前端规划](./frontend/robotgateway-admin-pages-plan.md)是上述后端能力的界面侧落地：设备列表/详情、验签公钥治理与版本台账三页，前置修 3 条契约偏差。
