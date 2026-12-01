# 设备 SN 生成与下发规范

> **状态**：维护中。适用于产线/MES、平台后端、网关固件和售后运维人员。
>
> [平台 Registry OpenAPI 草案](../integration/openapi/platform-registry-openapi.yaml) · [后端接入要求](../integration/backend-integration-requirements.md) · [RK3588 部署手册](deploy-rk3588.md) · [平台总体设计](../architecture/robot-control-platform-design.md)

本文定义 `robot_id`（即设备 SN）的**生成规则、下发流程、网关侧校验**与**已知缺口处置**。网关侧校验已由代码实现并有自动化测试覆盖；文中标 ⚠ 的仅剩尚未由代码实现、需要产线或平台侧补齐的部分。

---

## 1. `robot_id` 在本项目中承担什么

`robot_id` 不是普通名字，它是三处硬绑定的同一个值：

| 用途 | 位置 | 校验方式 |
| --- | --- | --- |
| JWT `aud` 期望值 | `crates/gw-session/src/jwt.rs`（`AuthConfig::expected_aud`） | 字符串**精确相等**，无前缀/大小写/空格容错 |
| 出站隧道应用层登录身份 | `crates/gw-net/src/tunnel.rs`（`tunnel_hello`） | 平台须校验 mTLS 证书身份 == `robot_id` |
| 设备证书绑定 | 本文 §4 | 证书 `CN` / `SAN` 派生身份 == SN |
| 配置默认值 | `crates/gw-bin/src/config.rs` | `SN-UNCONFIGURED`（未配置哨兵值） |

由此推出 SN 的硬约束：

1. **全局唯一**：多工厂、多产线不得撞号；
2. **终身不变**：换主板不得换 SN，否则已签发的 token 全部失效、台账断裂；
3. **不可猜测复用**：`aud` 是授权受众，SN 相同即等同同一台被授权设备；
4. **可离线校验**：产线扫码、现场手抄、售后核对都要能在无网络时发现录入错误；
5. **不在 SN 里编码客户/租户/项目**：归属可变，SN 不可变。归属放平台绑定表。

---

## 2. SN 格式

### 2.1 规范格式（固定 16 位）

```
X S R 3 1 2 6 4 7 0 0 0 0 1 6 8
└─┘ └───┘ └────┘ └───────┘ └──┘
品牌  型号  生产周   流水号    校验
 2     3     4        5        2
```

| 段 | 位置 | 位数 | 规则 |
| --- | --- | --- | --- |
| 品牌 | `[0..2]` | 2 | 固定枚举，当前为 `XS`；白标/OEM 须先在 §2.4 登记 |
| 型号 | `[2..5]` | 3 | `<形态族><载荷级><代次>`，见 §2.4（如 `R31`、`Q51`） |
| 生产周 | `[5..9]` | 4 | 数字，`YYWW`（ISO 周，`WW` 取值 `01`–`53`），用于保修与批次追溯 |
| 流水号 | `[9..14]` | 5 | 数字，同型号同周内递增，零填充，`00001`–`99999` |
| 校验位 | `[14..16]` | 2 | 十进制两位，见 §2.2 |

**机器可读形式（配置/stdout/JWT `aud` 统一使用）**：`XSR3126470000168`
**人工展示形式（铭牌、包装、客服界面）**：`XS-R31-2647-00001-68`

两者是同一个 SN 的两种书写，不得在配置或 token 里混用带分隔符的形式。

> 定位：品牌 + 型号 + 生产周把「哪条产品线的哪一代、哪一批」编码进 SN，使售后台账、备件预测、固件兼容矩阵都可以只靠 SN 前缀检索，无需反查 BOM。

### 2.2 字符集与校验位

- 字符集：**Crockford Base32**，即 `0123456789ABCDEFGHJKMNPQRSTVWXYZ`（去掉了 `I` `L` `O` `U`）；
- 归一化输入：小写转大写；`I`/`L` → `1`，`O` → `0`；去掉 `-`、`_`、空格、`:`；
- 校验位：**ISO 7064 MOD 97-10 变体**——把前 14 位按 32 进制取值后乘 100，加上两位校验数字，整体对 97 取模必须等于 1；
- 实测强度：对单个字符替换**全部可检出**，相邻字符易位**全部可检出**（见 §9 验证样例）。

参考实现（Python，可直接给产线/客服工具用）：

```python
ALPH = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
VAL = {c: i for i, c in enumerate(ALPH)}

def value_of(data: str) -> int:
    rem = 0
    for ch in data:
        rem = (rem * 32 + VAL[ch]) % 97
    return rem

def check_digits(body: str) -> str:          # body 为前 14 位
    return "%02d" % ((1 - value_of(body) * 100) % 97)

def is_valid(sn: str) -> bool:
    return (value_of(sn[:-2]) * 100 + int(sn[-2:])) % 97 == 1
```

### 2.3 为什么不用这些做法

| 做法 | 否决理由 |
| --- | --- |
| MAC / CPU ID / 主板序列号派生 | 换主板即换 SN，`aud` 失效、台账断裂 |
| 数据库自增 ID 当 SN | 泄露出货量；多产线必撞号 |
| UUID / 纯随机串 | 产线与售后无法人工核对，无法按批次追溯 |
| SN 内编码客户/租户/项目 | 转售或改绑后不可用；归属应放平台绑定表 |
| 产线本地拼号 | 多工厂并发必撞号，SN 必须由单一发号权威分配 |
| 用 SN 保密实现防伪 | SN 印在铭牌上；防伪靠私钥不出芯片 + 平台白名单 |

### 2.4 型号命名规范（型号段 3 位）

型号段是 **结构化编码**，不是型号名本身。结构 `<形态族><载荷级><代次>`：

```
R 3 1
│ │ └─ 代次：1–9，同一形态族的重大平台换代（底盘/算力/结构重做才进位）
│ └─── 载荷级：1–7，单调递增的额定载荷上限，永不复用
└───── 形态族：R/Q/A/H/M
```

#### 形态族（第 1 位）

| 码 | 形态族 | 说明 | 典型轮径/尺寸 |
| --- | --- | --- | --- |
| `R` | Rover | 轮式底盘机器人，差速/阿克曼/全向 | 4″–8″ |
| `Q` | Quadruped | 四足机器人 | 小型/中型/大型 |
| `A` | AGV | 顶升、牵引、移载平台 | 潜伏式/叉车式 |
| `H` | Humanoid | 双足人形 | 1.2–1.8 m |
| `M` | Manipulator | 固定式机械臂/复合工作站 | 桌面/落地 |

`X` 与 `D`、`E`、`V` 为**保留**：`DEV` 是开发专用段（见 §5.2），不得用作真实型号。

#### 载荷级（第 2 位）

按**额定载荷上限**分档，包含机身自重之外的携带能力；上界单调递增，且**只增不改**——新产品超过当前档位就新开一档，绝不把旧档位的语义抬高，否则历史 SN 的报表口径会变。

| 码 | 载荷上限 | 典型场景 |
| --- | --- | --- |
| `1` | ≤ 5 kg | 桌面/室内轻载，巡检 |
| `2` | ≤ 20 kg | 商用配送、引导接待 |
| `3` | ≤ 50 kg | 工业巡检、中型搬运 |
| `4` | ≤ 100 kg | 重载搬运、户外巡检 |
| `5` | ≤ 200 kg | 四足/人形主力平台 |
| `6` | ≤ 500 kg | 大载荷 AGV |
| `7` | > 500 kg | 特殊定制 |

#### 代次（第 3 位）

`1`–`9`，表示同一形态族 + 同一载荷级的**重大平台换代**。判定标准（满足任一即进位）：

- 主控 SoC/计算平台换代（如 RK3588 → 下一代）：影响固件兼容矩阵；
- 底盘结构或悬挂重做：影响备件与工装；
- 电池体系/充电架构变更：影响充电桩配套；
- 传感器套件变更导致标定流程不同。

仅 PCBA 改版、线束走向、外壳颜色、内存/存储扩容**不进位**，记录在 BOM 修订号里。

#### 命名示例

| 型号段 | SN 片段 | 含义 |
| --- | --- | --- |
| `R31` | `XSR3126470000168` | 轮式 · ≤50 kg · 第 1 代 |
| `R32` | `XSR3226470000107` | 轮式 · ≤50 kg · 第 2 代 |
| `Q51` | `XSQ5126010000112` | 四足 · ≤200 kg · 第 1 代 |
| `A21` | `XSA2126010000193` | AGV · ≤20 kg · 第 1 代 |
| `H11` | `XSH1126010000136` | 人形 · ≤5 kg（携带） · 第 1 代 |
| `M73` | `XSM7326010000148` | 机械臂 · >500 kg · 第 3 代 |
| `DEV` | `XSDEV26010000124` | 开发样机，仅 `dev_mock=true` |

#### 规则约束

1. **型号段必须与 BOM 主型号 1:1**。Registry 维护 `model_code ↔ 市场型号名` 映射表（如 `R31 → XS-Rover-50`），禁止一号多名；
2. **不得复用**。停产的型号段永久占用，不得分配给新机型；
3. **不得编码客户**。同一硬件卖给不同客户仍用同一型号段，客户差异走 SKU 后缀，不进 SN；
4. **网关侧强校验**：品牌必须在 `sn::BRANDS` 枚举内，型号必须能按上述结构解析（`sn::parse_model`），非法即拒绝启动；
5. 新增形态族需同时改 `crates/gw-domain/src/sn.rs` 的 `Family` 枚举与本文表格——这是**唯一**需要动代码的变更。

---

## 3. 发号（SN 分配）

单一发号权威 = 平台 **Device Registry**。产线不自行拼号。

```
Device Registry（唯一发号器，唯一索引 (型号, SN)）
      ↑ 内部鉴权 API，按「型号 + 年周」预分配号段
产线 MES / 产测工装（本地缓存号段，断网可继续烧录）
```

| 规则 | 说明 |
| --- | --- |
| 号段预分配 | 一次取 N 个（建议 500），剩余 <20% 预警；避免产线断网阻塞 |
| 唯一索引 | Registry 对 `sn` 建唯一索引，重复即拒绝写入 |
| 状态机 | `created` → `provisioned` → `active` → `retired` / `blacklisted` |
| 审计 | 号段申请、烧录、作废均记录产线、工位、操作员、时间、工装编号 |
| 作废 | 烧录失败或质检不合格的 SN 置 `void`，永不复用 |

接口契约见 [平台 Registry OpenAPI 草案](../integration/openapi/platform-registry-openapi.yaml)：

| 环节 | 接口 |
| --- | --- |
| 型号目录（型号段 ↔ 市场型号名） | `GET /api/v1/models` |
| 申请号段（返回含校验位的完整 SN 列表） | `POST /api/v1/sn/batches` |
| 号段余量看板 | `GET /api/v1/sn/batches` |
| 作废未烧录号段 | `POST /api/v1/sn/batches/{batch_id}/void` |
| 上报烧录 + 硬件指纹 | `POST /api/v1/devices/{sn}/provision` |
| 签发设备证书（CSR → CRT） | `POST /api/v1/certificates/issue` |
| 隧道登录前置校验 | `POST /api/v1/devices/{sn}/tunnel/activate` |
| 签发 scoped JWT（`aud` = SN） | `POST /api/v1/tokens` |
| JWKS 分发 / 轮换 | `GET /api/v1/keys/jwks`、`POST /api/v1/keys/rotate` |

---

## 4. 下发（Provisioning）流程

```mermaid
sequenceDiagram
    autonumber
    participant MES as 产线 MES / 工装
    participant REG as Device Registry
    participant CA as 设备 CA
    participant DEV as 机器人（TPM / 安全元件）
    participant GW as ros-gateway
    participant PLT as 平台

    MES->>REG: 申请号段(型号, 年周)
    REG-->>MES: 号段 + 一次性 provision token（短时效）
    MES->>REG: 上报烧录 SN + 硬件指纹
    MES->>CA: 申请设备证书（CN/SAN 派生自 SN）
    CA-->>MES: device.crt（私钥在 DEV 内生成，不出芯片）
    MES->>DEV: 写入 SN + 证书 + 平台地址 + 根 CA 指纹
    Note over DEV: 首启自检：证书身份 == 本地 SN，否则拒启
    DEV->>GW: 启动网关，读取 SN
    GW->>GW: 校验 SN 格式/校验位；校验证书身份 == SN
    GW->>PLT: mTLS 建连
    GW->>PLT: tunnel_hello{robot_id: SN, firmware_version, ros_profile}
    PLT->>PLT: 校验证书身份 == robot_id，SN 已注册且 active
    PLT-->>GW: tunnel_login_ack{ok:true}
    PLT-->>GW: auth.keys（JWKS）
    Note over GW: JWKS 就绪前所有 WS 鉴权 fail-closed
    PLT-->>GW: 签发 JWT（aud = SN）
```

### 4.1 关键原则

| # | 原则 | 理由 |
| --- | --- | --- |
| P1 | SN 由平台发号，产线只烧录 | 单一权威，避免撞号 |
| P2 | 私钥在设备内生成，永不出芯片 | 平台只签证书，不接触私钥 |
| P3 | 证书身份可推导出 SN，且 1:1 | 隧道登录才有可校验的身份锚点 |
| P4 | 首启自检：证书身份 == 本地 SN | 防止刷错镜像/贴错铭牌 |
| P5 | 首次登录即激活，之后禁止静默改绑 | 改绑走工单 + 审计 |
| P6 | 校验顺序 fail-closed | 证书 → SN 注册表 → 状态 → 才下发 JWKS |
| P7 | 退役/丢失 = 吊销证书 + `auth.revoke_keys` | 隧道登录直接 `ok:false` |

### 4.2 证书身份字段（推荐）

| 字段 | 推荐值 | 说明 |
| --- | --- | --- |
| `CN` | `sn:<SN>` 或直接 `<SN>` | 网关按前缀剥离后比对 |
| `SAN` | `URI:sn:<SN>`（首选）、`DNS:<SN>`（兼容） | 结构化，避免与主机名混用 |
| `EKU` | `clientAuth` | 设备作为 mTLS 客户端 |
| 有效期 | ≤ 825 天 + 轮换 | 轮换时 SN 不变，仅换证书 |

⚠ 网关当前**只**认 `CN` 与 `SAN URI/DNS` 中的 SN；若平台使用私有 `otherName` OID，需同步修改 `crates/gw-net/src/identity.rs`。

### 4.3 双层身份：SN 与 device_id 分开

| 字段 | 生命周期 | 用途 |
| --- | --- | --- |
| `sn`（=`robot_id`） | 硬件终身唯一、不可变 | JWT `aud`、隧道身份、证书绑定 |
| `device_id` | 平台内部 UUID，返修可重建 | 业务库外键、工单、审计 |
| `tenant_id` | 可变（转售/换客户） | 授权范围 |

返修换整机 → 新 SN 新设备；只换主板 → **整机 SN 不变**，平台维护 `整机SN ↔ 主板SN` 的 BOM 关系。

---

## 5. 网关侧校验（已实现）

启动时按以下顺序校验，任一失败即拒绝启动（`--check-config` 同样生效）：

| # | 校验 | 实现位置 | 失败输出 |
| --- | --- | --- | --- |
| 1 | SN 来源解析（`env:` / `file:` / 直写），失败不回退 | `crates/gw-bin/src/sn_source.rs` | `robot_id 解析失败: ...` |
| 2 | 长度 / 字符集 / 品牌枚举 / 型号结构 / 校验位 / 拒绝 `SN-UNCONFIGURED` | `crates/gw-domain/src/sn.rs` | `robot_id=... 校验失败：...` |
| 3 | 生产配置（`dev_mock=false`）禁止 `DEV` 型号段 | `crates/gw-bin/src/main.rs`（`validate_production_sn`） | `... 属于 DEV 型号段，生产配置禁止使用` |
| 4 | 设备证书 `CN`/`SAN` 身份 == `robot_id`（配置了 `tunnel` 时） | `crates/gw-net/src/identity.rs` | `设备证书身份校验失败...` |
| 5 | `wait_for_tunnel_keys` 必须搭配出站 `tunnel` | `crates/gw-bin/src/main.rs` | `配置错误：wait_for_tunnel_keys 需要启用出站 tunnel` |

第 4 项在 `dev_mock=true` 时跳过，避免本地自签证书阻塞联调。

### 5.1 镜像不烧 SN：三种注入方式

同一份镜像要装到多台机器，因此**生产配置不得写死 SN**。`robot_id` 支持三种写法：

```json
"robot_id": "XSR3126470000168"                 // 直写（仅限单机调试/示例）
"robot_id": "env:GW_ROBOT_SN"                   // 环境变量注入（systemd EnvironmentFile 推荐）
"robot_id": "file:/etc/ros-gateway/device-sn"   // 首次开机由 provision 服务写文件
```

推荐产线流程：

```bash
# provision 服务在首次开机写入 SN（0640 root:rosgw）
echo "XSR3126470000168" | sudo tee /etc/ros-gateway/device-sn
sudo chmod 0640 /etc/ros-gateway/device-sn

# systemd 侧注入（不改镜像）
# /etc/ros-gateway/env
GW_ROBOT_SN=XSR3126470000168
# /etc/ros-gateway/gateway.json
#   "robot_id": "env:GW_ROBOT_SN"
```

`--check-config` 会打印**解析后**的 SN 与来源，便于产线核对：

```text
robot_id=XSR3126470000168 sn_source=file bind=0.0.0.0:8080 ...
```

⚠ `env:` / `file:` 解析失败**不回退**到默认值，直接拒绝启动——避免"用错身份上线"。  
⚠ `file:` 来源要求单行；provision 写入的尾随换行会被裁剪。多行文件视为配置错误。

### 5.2 开发配置

`dev_mock=true` 时允许使用 `DEV` 型号段的 SN（仍必须通过校验位），例如 `XSDEV26010000124`。  
非开发配置若使用 `DEV` 段或 `SN-UNCONFIGURED`，启动即失败。

---

## 6. 日志与审计口径

| 可记录 | 不可记录 |
| --- | --- |
| SN、证书 SHA-256 指纹、`tunnel_hello` 时间 | JWT 原文、PoP 签名、私钥 |
| 登录结果码（`ok` / `rejected` / `mismatch`） | 完整 JWKS |
| SN 来源（`inline` / `env` / `file`） | provision token |

统一格式，便于平台与设备日志对齐：

```text
sn=XSR3126470000168 source=file cert_fp=sha256:3f9a…c21b result=ok
sn=XSR3126470000168 source=env  cert_fp=sha256:3f9a…c21b result=mismatch
```

---

## 7. 上线检查清单

| # | 检查 | 期望 |
| --- | --- | --- |
| 1 | `--check-config` 输出的 `robot_id` | 16 位、通过校验位、与铭牌一致 |
| 2 | `--check-config` 输出的 `sn_source` | 生产为 `env` 或 `file`，不是 `inline` |
| 3 | 同批次两台机器的 `robot_id` | 不相同 |
| 4 | 证书 `CN`/`SAN` 派生的 SN | 与配置 SN 完全一致 |
| 5 | 平台 Registry 中该 SN | 存在且状态 `active` |
| 6 | 首次 `tunnel_hello` | 平台返回 `ok:true` |
| 7 | 篡改 SN 末位后重启 | 拒绝启动（校验位失败） |
| 8 | 用他机 SN 的 token 访问 | 鉴权失败（`aud` 不匹配） |
| 9 | 用他机 SN 的证书启动 | 拒绝启动（证书身份不一致） |
| 10 | 镜像内 `gateway.json` | `robot_id` 为 `env:` 或 `file:` 引用 |

自动化验证：

```bash
cargo test -p gw-domain -p gw-bin                             # SN 算法与配置解析单测
python tests/verify_sn.py --bin target/release/ros-gateway    # 端到端 20 项
```

---

## 8. 已知缺口与处置

| # | 缺口 | 影响 | 处置 |
| --- | --- | --- | --- |
| G1 | 平台 Registry 的号段发号 API 与审计未在本仓库实现 | 产线需依赖平台交付 | 接口语义已固化为 [平台 Registry OpenAPI 草案](../integration/openapi/platform-registry-openapi.yaml)；本文 §3 为规则基线 |
| G2 | 设备证书的 `otherName` OID 未支持 | 若 CA 用私有 OID 承载 SN，校验会失败 | 用 `CN`/`URI`/`DNS`；或扩展 `crates/gw-net/src/identity.rs` |
| G3 | 无"首次登录自动激活"回调 | 平台需自行在 `tunnel_login_ack` 前完成注册校验 | 在平台的 `tunnel_hello` 处理里实现 |
| G4 | 无 SN 黑名单本地缓存 | 平台不可达时无法本地拒黑名单设备 | 依赖隧道在线；必要时后续加本地缓存 |
| G5 | 无 SN 变更工单流程 | 人工改绑缺审计 | 平台侧实现，网关只做格式与身份校验 |
| G6 | 无独立发号 CLI | 产线需自备"正文 → 完整 SN"生成器 | 用本文 §2.2 参考实现，或 `gw-domain` 的 `sn::compose` |

---

## 9. 验证样例

以下值由 `crates/gw-domain/src/sn.rs` 的单测与 `tests/verify_sn.py` 固定，可直接用于产线工具自检：

| SN（机器形式） | 展示形式 | 校验 |
| --- | --- | --- |
| `XSR3126470000168` | `XS-R31-2647-00001-68` | 通过 |
| `XSR3126479999983` | `XS-R31-2647-99999-83` | 通过（同型号同周流水号上界） |
| `XSR3226470000107` | `XS-R32-2647-00001-07` | 通过（代次 2） |
| `XSQ5126010000112` | `XS-Q51-2601-00001-12` | 通过（四足） |
| `XSA2126010000193` | `XS-A21-2601-00001-93` | 通过（AGV） |
| `XSH1126010000136` | `XS-H11-2601-00001-36` | 通过（人形） |
| `XSM7326010000148` | `XS-M73-2601-00001-48` | 通过（机械臂） |
| `XSDEV26010000124` | `XS-DEV-2601-00001-24` | 通过（开发段，仅 `dev_mock=true`） |
| `XSR3126470000169` | — | 失败（校验位错） |
| `XSR3126470001068` | — | 失败（相邻易位） |
| `XSR3126540000148` | — | 失败（`WW=54` 超范围） |
| `XSU3126470000168` | — | 失败（`U` 不在字符集） |
| `ZZR3126470000107` | — | 失败（品牌段未登记） |
| `XSR0126470000107` | — | 失败（载荷级 `0` 越界） |
| `XSX3126470000188` | — | 失败（形态族 `X` 保留） |
| `xsr3126470000168` | — | 归一化后通过（小写） |
| `XS-R31-2647-00001-68` | — | 归一化后通过（去分隔符） |
| `XSR31O2647OOOO1O8` | — | 归一化后通过（`O`→`0`） |
