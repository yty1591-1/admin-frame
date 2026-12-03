# 文档中心

本目录是文档包内的分册导航；仓库级导航见[包根说明](../README.md)。

## 平台接入 · `integration/`

- [隧道通道协议 · 平台端接入](integration/tunnel-protocol.md)：面向平台后端的单一实现依据，给出职责清单、行帧格式、会话时序、控制帧与业务帧契约、遥测接收、心跳重连、错误码处置与实现骨架。
- [后端接入要求](integration/backend-integration-requirements.md)：鉴权、Scope、WebSocket、隧道与联调验收。
- [能力清单与授权](integration/capability-manifest.md)：`capability_manifest` 与 `capability_ack` 的字段语义及授权裁剪。
- [平台 Registry OpenAPI 草案](integration/openapi/platform-registry-openapi.yaml)：发号、签证、路由激活与凭证签发接口。

## 架构设计 · `architecture/`

- [Gateway 开发契约](https://gitea.xiaosu.org.cn/xiaosu-robot/ros_gateway/src/branch/main/docs/architecture/gateway-development-contract.md)：服务端隧道全量、B 端凭证 scope 子集的目标模型及实现验收差距。
- [远程控制与 OTA 平台设计](architecture/robot-control-platform-design.md)：上游平台整体方案，含射频容灾、凭证、策略网关、仲裁、急停、OTA 与视频。
- [机载网关架构](architecture/ros2-rust-gateway-architecture.md)：设备侧组件边界、运行时设计与关键决策。

## 使用指南 · `guides/`

- [网关能力与调用流程](guides/capabilities-and-flows.md)：当前能力、入口选择、协议速查与联调路径。

## 参考资料 · `reference/`

- [RK3588 网关映射](reference/rk3588-gateway-mapping.md)：历史迁移快照；当前目标见 Gateway 开发契约。
- [ros_web ROS 2 接口契约](https://gitea.xiaosu.org.cn/xiaosu-robot/ros_gateway/src/branch/main/docs/reference/ros-web/ros2-interface-contract.md)：ros_web ROS2 topic、service、发布和订阅的唯一事实源；本仓库其他文档不得复制该接口清单。

## 部署与运维 · `operations/`

- [设备 SN 分配与下发规范](operations/sn-provisioning.md)：设备身份规则、网关校验与上线检查。
- [RK3588 部署手册](operations/deploy-rk3588.md)：构建、安装、配置、systemd 与真机验收（设备侧参考）。

## 里程碑记录 · `milestones/`

- [P0 基础闭环](milestones/p0-foundation.md)与 [P1 ROS 2 探针计划](milestones/p1-spike.md)、[历史探针报告](milestones/p1-spike-report.md)：早期范围与验证方法。
