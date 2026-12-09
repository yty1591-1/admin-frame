# 机端 Stage-0 安装脚本（获客入口）

> **定位**：L2 运维/联调手册。说明平台仓 `deploy/robot/install.sh` 如何下载并启动 `ros-gateway-bootstrap`。  
> **状态**：维护中。  
> **边界**：本脚本 **不是** 引导器，也 **不是** 正式 `ros-gateway`；不调用 `/install/v1/*`，不下载主程序，不签发设备证。  
> **上游**：机端仓 `ros_gateway` 的 `docs/milestones/install-bootstrap-plan.md` 与 `docs/operations/install-artifacts.md`；平台 [install-bootstrap-contract-plan](../plans/robotgateway/install-bootstrap-contract-plan.md)、[robot-tunnel-install.yaml](../../api/openapi/robot-tunnel-install.yaml)。  
> **关联**：[local-development.md](./local-development.md)（`make local-tunnel` / `ROBOT_INSTALL_*`）。

---

## 1. 三角色

| 角色 | 产物 | 做什么 |
|---|---|---|
| Stage-0 | `deploy/robot/install.sh` | 探测 arch/os → 拉 `ros-gateway-bootstrap-{ver}-{os}-{arch}` → 校验 → `exec` |
| 引导器 | `ros-gateway-bootstrap`（机端 `gw-install`） | `/install/v1/*` 全流程、下主程序、本地签设备证、redeem |
| 正式进程 | `ros-gateway` | 出站 mTLS / `tunnel_hello`；**禁止** redeem |

产线若镜像已预装引导器，可跳过 Stage-0，直接执行引导器 CLI。

---

## 2. 制品约定（bootstrap）

与机端归一化一致：`aarch64`→`arm64`，`x86_64`→`amd64`；OS 为 `linux` / `darwin`。

发版目录示例：

```text
dist/
  factory-ca/
    ca.crt
    ca.key                                          # 联调/产线 CA；Stage-0 自动拉取
  {version}/
    ros-gateway-bootstrap-{version}-linux-arm64
    ros-gateway-bootstrap-{version}-linux-amd64
    ros-gateway-bootstrap-{version}-linux-arm64.sig # 可选；Ed25519 签名 hex/base64
    ros-gateway-{version}-linux-arm64               # 主程序：仅引导器下载
    SHA256SUMS
    ed25519.pub
  robot/
    install.sh
```

`SHA256SUMS`（GNU `sha256sum` 两空格格式）须同时包含 bootstrap 与（若同目录发布）主程序条目。

Ed25519 载荷（与机端 `RG-DD-5` 相同）：

```text
{version}\n{sha256}\n
```

平台环境变量（Stage-0 / 联调）：

| 变量 | 含义 |
|---|---|
| `ROBOT_INSTALL_PUBLIC_BASE_URL` | Admin 签发 bootstrap URL 的 HTTP 基址（tunnel install 口，机端可达） |
| `ROBOT_INSTALL_BOOTSTRAP_BASE_URL` | Stage-0 下载引导器制品的目录基址（含 `SHA256SUMS`） |
| `ROBOT_INSTALL_FACTORY_CA_BASE` | 可选；`ca.crt`/`ca.key` 目录，缺省 `<artifact-origin>/factory-ca` |
| `ROBOT_INSTALL_BOOTSTRAP_PUBKEY` | 可选；Stage-0 验签公钥路径 |
| `ROBOT_INSTALL_ARTIFACT_*` | **主程序** manifest（tunnel `GET /install/v1/manifest`），与 Stage-0 下载引导器无关 |

`ROBOT_INSTALL_ARTIFACT_URL` 指向的是 `ros-gateway-…`，不要把 Stage-0 的 bootstrap URL 填进 manifest。

---

## 3. 与 Admin 签发联动

1. A 端发号 → `POST /admin/v1/robots/devices/{robot_id}/install-links`。  
2. 响应（只展示一次；**勿**写入审计明文）：
   - `install_url`：`{ROBOT_INSTALL_PUBLIC_BASE_URL}/install/v1/bootstrap?token=…`
   - `stage0_command`：服务端按环境变量组装的一键命令（见下）；未配齐时为空，`stage0_available=false`
3. Admin 签发弹窗：优先「复制命令」；备选「复制 URL」（机端已预装引导器）。

签发侧需配置（admin-api / tunnel 装配同一套 env 亦可，命令由 IssueLink 读取）：

| 变量 | 作用 |
|---|---|
| `ROBOT_INSTALL_STAGE0_SCRIPT_URL` | 公开 `install.sh` |
| `ROBOT_INSTALL_BOOTSTRAP_BASE_URL` | bootstrap 制品目录 |
| `ROBOT_INSTALL_TUNNEL_ENDPOINT` | 可选；缺省由 `PUBLIC_BASE_URL` host + `:9443` 推导 |
| `ROBOT_INSTALL_TUNNEL_SERVER_NAME` | 可选 SNI |
| `ROBOT_INSTALL_ARTIFACT_VERSION` | `--gateway-version` |
| `ROBOT_INSTALL_FACTORY_CA_BASE` | 可选；缺省由制品基址推导为 `<origin>/factory-ca` |

一键命令会带 `--factory-ca-base`；脚本自动把 `ca.crt`/`ca.key` 拉到机端 `<install-root>/factory/`。**不会**默认带 `--skip-fetch` / `--insecure-skip-sig`。

托管 `install.sh`：将本仓 `deploy/robot/install.sh` 发布到 `ROBOT_INSTALL_STAGE0_SCRIPT_URL` 指向的路径。

---

## 4. 本地 compose 联调

```bash
make local-up
make local-tunnel
```

要点：

1. **`ROBOT_INSTALL_PUBLIC_BASE_URL`** 必须是**机端可达**地址。同机 curl 可用 `http://127.0.0.1:8091`；真机/另一台工装须改为宿主机局域网 IP，例如 `http://192.168.1.10:8091`，并写入 `deploy/compose/local.env` 后重建 admin-api / robot-tunnel。  
2. 真机连 `:9443` 时，证书 SAN 需含该 IP：`LOCAL_TUNNEL_SERVER_SAN_IPS=192.168.1.10 make local-certs`（必要时 `FORCE_REGEN=1`）。  
3. Stage-0 制品基址可另起静态服务（勿与 install API 混淆）：

```bash
# 示例：把已构建的 bootstrap 放进本地 dist
mkdir -p /tmp/robot-dist/0.1.0
cp /path/to/ros-gateway-bootstrap /tmp/robot-dist/0.1.0/ros-gateway-bootstrap-0.1.0-linux-amd64
(cd /tmp/robot-dist/0.1.0 && sha256sum ros-gateway-bootstrap-0.1.0-linux-amd64 > SHA256SUMS)
python3 -m http.server 8765 --directory /tmp/robot-dist

# 同网机执行（factory-ca 与 version 目录同静态站）
# 推荐：Admin 签发的 stage0_command；或本地：
bash deploy/robot/install.sh \
  --artifact-base 'http://<host>:8765/0.1.0' \
  --factory-ca-base 'http://<host>:8765/factory-ca' \
  --bootstrap-url 'http://<host>:8091/install/v1/bootstrap?token=…' \
  --tunnel-endpoint '<host>:9443' \
  --gateway-version 0.1.0 \
  --allow-sha256-only \
  --install-root /tmp/ros-gateway-install \
  --bin-dir /tmp/ros-gateway-bin \
  --skip-fetch
```

省略 `--factory-ca-base` 时，脚本会用 `artifact-base` 的 origin + `/factory-ca`。已有本地 CA 时可改传 `--device-ca-cert` / `--device-ca-key` / `--platform-ca`。

联调才允许 `--allow-sha256-only` / `--skip-fetch` / `--insecure-skip-sig` / `--dry-run`；生产默认不要带这些开关。

主程序 manifest 仍配 `ROBOT_INSTALL_ARTIFACT_*`（见 `local.env` / tunnel 环境）；与 `ROBOT_INSTALL_BOOTSTRAP_BASE_URL` 分开。

---

## 5. 失败排查

| 现象 | 排查 |
|---|---|
| `SHA256SUMS 中无条目` / SHA 不匹配 | 包名是否为 `ros-gateway-bootstrap-{ver}-{os}-{arch}`；arch 是否为 `arm64` 而非 `aarch64` |
| `下载失败` | 机端能否访问 `--artifact-base`；TLS/代理；基址是否误写成仅本机 `127.0.0.1` |
| `发现 .sig` / 公钥下载失败 | 制品目录需有 `ed25519.pub`（脚本会自动拉）；或显式 `--bootstrap-pubkey`；联调可 `--allow-sha256-only` |
| `Ed25519 验签失败` | 载荷是否为 `{version}\n{sha256}\n`；version 是否与 `--gateway-version` 一致 |
| `exec` 后引导器报 token/401 | `ROBOT_INSTALL_PUBLIC_BASE_URL` 与 `--bootstrap-url` 主机是否可达；token 是否过期或已 redeem |
| 引导器 redeem / 隧道失败 | 属引导器或平台问题，不是 Stage-0；查 progress / install-status |

安全：脚本与文档示例中的 token 不要提交进 git；排障日志用「已 redact」的 URL。

---

## 6. 验收对照

- [ ] 脚本源码不出现对 `/install/v1/bootstrap|manifest|progress|redeem` 的请求  
- [ ] 只下载 bootstrap；校验通过后 `exec`  
- [ ] RK3588 → `linux-arm64` 包名  
- [ ] token 不落盘、不 `echo` 完整 URL  
- [ ] 生产不默认 insecure；`--allow-sha256-only` 等为显式 opt-in  
- [ ] 引导器拿到参数后可继续安装（可用已构建 bootstrap + `--skip-fetch` 验证 exec）
