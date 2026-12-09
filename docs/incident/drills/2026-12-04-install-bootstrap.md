# 安装 Bootstrap 联调（IB-07，2026-12-04）

> **归档/性质**：平台侧离线等价联调（非裸机/真机）。对应规划 `docs/plans/robotgateway/install-bootstrap-contract-plan.md` 任务 `IB-07`。  
> **结论**：InstallService 主路径（签发 → bootstrap → manifest 镜像 → 阶段上报 → 版本门禁 → redeem → install-status → tunnel 鉴权）通过；**外仓制品下载与真机 `tunnel_hello` 未覆盖**，不得据此宣称现场安装已验证。

## 1. 环境与口径

| 项 | 内容 |
|---|---|
| 环境 | 本机（Windows + WSL2 + Go）；无 Bootstrap 二进制、无测试机器人、无外仓制品拉取 |
| 等价口径 | 以 `TestInstallBootstrapDrillPath` 与门禁/进度单测替代机端引导器；镜像改写用固定 `MirrorBase` |
| 演练日期 | 2026-12-04 |
| 脚本 | `scripts/ops/robot-install-bootstrap-drill.sh --offline` |

## 2. 执行与结果

| 步骤 | 命令 / 断言 | 结果 |
|---|---|---|
| 1. 离线联调 | `bash scripts/ops/robot-install-bootstrap-drill.sh --offline --json --artifact docs/incident/drills/artifacts/2026-12-04-install-bootstrap.json` | 通过 |
| 2. 主路径单测 | `TestInstallBootstrapDrillPath`：bootstrap 阶段齐全、manifest 镜像、progress 五阶段、低版本 redeem 拒绝、合格版本绑证、status 无 token、绑证后证书鉴权成功 | 通过 |
| 3. 回归子集 | `TestInstallManifestExternalAndMirror` / `TestInstallRedeemVersionGate` / `TestInstallProgressAndStatus` | 通过 |
| 4. live 拒绝 | `--live --execute` | 预期失败：明确提示外仓二进制与真机待补 |

## 3. 未覆盖（须随真机窗口补做）

- Bootstrap Installer / `ros_gateway` 外仓制品实际下载与 sha256/Ed25519 验签；
- 机端写配置、证书材料落盘与 install / `:9443` 连通性检查；
- 真机 `POST /install/v1/redeem` 后 `tunnel_hello` 与会话建立；
- A 端「安装引导」页签与真机进度上报的联屏观测。

补做方式：具备外仓制品与测试设备时，按本节清单执行，回填证据到 `docs/incident/drills/artifacts/`，并更新规划 §七 `IB-07` 证据栏。

## 4. 三段耗时（OC-05）

| 字段 | 取值 | 说明 |
|---|---|---|
| 检测用时 | **N/A** | 离线等价联调，未注入生产告警链路 |
| 确认用时 | **N/A** | 无人工 ack；脚本与单测结果即确证 |
| 缓解用时 | **N/A** | 非故障注入事故；缺口见「未覆盖」清单 |

## 5. 证据

- 产物：[`artifacts/2026-12-04-install-bootstrap.json`](./artifacts/2026-12-04-install-bootstrap.json)
- 单测：`internal/robotgateway/app/install_test.go` → `TestInstallBootstrapDrillPath`
- 脚本：[`robot-install-bootstrap-drill.sh`](../../../scripts/ops/robot-install-bootstrap-drill.sh)
- 规划：[`install-bootstrap-contract-plan.md`](../../plans/robotgateway/install-bootstrap-contract-plan.md)

## 6. 相关链接

- [platform-api-surfaces §2.1.3](../../design/robotgateway/platform-api-surfaces.md)
- [robot-tunnel-install.yaml](../../../api/openapi/robot-tunnel-install.yaml)
