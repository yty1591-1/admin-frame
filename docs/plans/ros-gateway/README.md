# 网关平台端接入文档包

本包是 `ros-gateway` 面向**平台后端（云侧）开发者**的接入文档集合，用于平台侧独立完成隧道接入、身份校验、授权裁剪、业务分派、遥测接收与运维排障。

| 项 | 值 |
| --- | --- |
| 网关版本 | `0.1.0` |
| 文档快照 | 仓库提交 `1975a65` |
| 打包日期 | 2026-12-01 |
| 文档语言 | 简体中文 |
| 文件数 | 19（含本文件） |

## 1. 阅读顺序

按这个顺序读，可以最快形成可落地的实现心智模型：

| 顺序 | 文档 | 读它解决什么问题 | 建议投入 |
| --- | --- | --- | --- |
| ① | [隧道通道协议 · 平台端接入](docs/integration/tunnel-protocol.md) | **主契约**。平台要实现的全部行为：mTLS 建连、登录、授权、业务帧、遥测、心跳、错误码处置，含可运行 Python 骨架与 18 条自测用例 | 通读，§1–§10 必读，§12 直接抄 |
| ② | [后端接入要求](docs/integration/backend-integration-requirements.md) | 鉴权、Scope、WebSocket 入口与联调验收的总要求，用来对齐平台整体接入面 | 通读 |
| ③ | [能力清单与授权](docs/integration/capability-manifest.md) | `capability_manifest` / `capability_ack` 的字段语义与授权裁剪方式，决定平台下发什么权限 | 按需查 |
| ④ | [平台 Registry OpenAPI 草案](docs/integration/openapi/platform-registry-openapi.yaml) | 发号、签证、路由激活、凭证签发的 HTTP 接口定义，写给注册中心的实现者 | 交给写注册中心的同学 |
| ⑤ | [远程控制与 OTA 平台设计](docs/architecture/robot-control-platform-design.md) | 平台整体方案：射频容灾、凭证体系、策略网关、控制仲裁、急停分层、OTA 与视频通道 | 架构与方案评审 |
| ⑥ | [机载网关架构](docs/architecture/ros2-rust-gateway-architecture.md) | 设备侧组件边界与运行时设计，用于解释"设备为什么这样表现" | 排障时查 |
| ⑦ | [网关能力与调用流程](docs/guides/capabilities-and-flows.md) | 当前能力清单、入口选择、协议速查、联调路径 | 联调前速查 |
| ⑧ | [RK3588 网关映射](docs/reference/rk3588-gateway-mapping.md) | `rk3588` profile 的实际转发范围与冲突策略，是"能控哪些话题"的权威清单 | 配置授权时查 |
| ⑨ | [设备 SN 分配与下发规范](docs/operations/sn-provisioning.md) | SN 生成规则、证书承载方式、产线与平台侧校验点，身份体系落地依据 | 与产线/CA 对齐 |
| ⑩ | 其余参考文档 | ROS 图实测记录、ros_web 直连接口、P0/P1 验证记录、RK3588 部署手册 | 按需 |

## 2. 建议的联调最小闭环

1. 平台起 TLS 监听（`CERT_REQUIRED`），从设备证书中提取 SN。
2. 设备 `tunnel_hello` → 平台核对证书 SN 与 `robot_id`、查 Registry 状态 → 回 `tunnel_login_ack`（**登录后第一行，紧凑 JSON**）。
3. 设备 `capability_manifest` → 平台按租户裁剪 → 回 `capability_ack`（成功时设备**不回任何帧**，不要等确认）。
4. 平台下发 `subscribe` 订阅一个非运动话题（如 `/battery_state`）→ 收到遥测 `publish`。
5. 平台切 `SHARED` → 申领租约（TTL 5 s）→ 以 10–20 Hz 下发带 `generation` 的 `/cmd_vel_limited` → 5 s 内主动收尾。
6. 断开连接，确认设备按退避重连，并重走第 2–3 步。

跑通这 6 步即具备接入条件；完整验收见主契约 §13 的 18 条用例。

## 3. 包内未包含的内容

以下内容与本包目标读者无关，已刻意剔除：

- `docs/contributing/`：仓库内部文档与提交规范。
- `docs/milestones/ros-web-control-migration.md`：内部迁移工作清单。
- `docs/operations/build-and-smoke-rk3588.md`：设备侧编译冒烟步骤。
- 源码目录：平台侧不需要读 Rust 实现，协议行为以主契约为准。

## 4. 已知限制

- 文档描述的是**协议契约**，不是某个平台产品的实现；字段以正文表格为准，示例仅示意。
- 设备固件版本若与本包快照不一致，先看主契约 §14（兼容与变更）判断字段差异是否影响。
- 本包已移除指向源码目录的链接（改为行内代码），源码实现细节不在包内。

## 5. 反馈

协议疑问请先对照主契约附录 A 的"设备侧边界"自查；仍无法解释时，带上设备 SN、固件版本、会话时间窗与原始帧文本反馈。
