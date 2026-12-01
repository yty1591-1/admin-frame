# 安装导入配置模板

供 **首次安装**（`POST /install/import` 或 Admin `/setup/install` 上传）使用的 YAML 样例。  
**不是**运行时配置来源（CFG-01：禁止 `configs/` 静态配置）。

| 文件 | 适用 `CONFIGCENTER_ENV` | 场景 |
|------|-------------------------|------|
| [`local.yaml`](./local.yaml) | `local` | 本机无 Docker 依赖的轻量联调（memory / demo） |
| [`dev.yaml`](./dev.yaml) | `dev` | `make local-up` 对齐：MySQL + Redis + JWT |
| [`test.yaml`](./test.yaml) | `test` | CI / 集成测试基线 |
| [`staging.yaml`](./staging.yaml) | `staging` | 预发：prod-like 约束，对象存储需改真实桶 |
| [`prod.yaml`](./prod.yaml) | `prod` | 生产基线模板（须替换桶/地址；禁止样例凭据上线） |
| [`prod-rehearsal.yaml`](./prod-rehearsal.yaml) | `prod` | `make prod-up` 演练：RustFS + Redis |

## 用法

1. 打开 Admin `/setup/install`，填入 `CONFIG_INSTALL_SETUP_TOKEN`。
2. 选择与当前 `CONFIGCENTER_ENV` 对应的文件上传；服务端按环境校验后预填草稿。
3. 按拒绝项修正（或改文件后重传），再 `begin → apply → complete`。

命令行 dry-run（config-api 已起、setup token 可用时）：

```bash
# 示例：对本机明文 config-api
TOKEN=... # CONFIG_INSTALL_SETUP_TOKEN
curl -sS -X POST "http://127.0.0.1:8085/internal/v1/install/import" \
  -H "Content-Type: application/json" \
  -H "X-Config-Install-Token: ${TOKEN}" \
  --data-binary @<(python -c 'import json,sys; print(json.dumps({"content":open(sys.argv[1],encoding="utf-8").read()}))' deploy/compose/install/dev.yaml)
```

## 刻意不写的键

以下键导入会被拒绝或应由进程注入，模板中均不出现：

- 部署身份：`env` / `service` / `channel` / `addr`
- 基础设施口令：`db.dsn`（仅 `ADMIN_FRAME_DB_*`）
- 端别互斥：`auth.expected_channel` / `iam.mode` / `identity.enabled` 等

敏感项：仅在演练模板中写入 **公开演练值**（如 RustFS `rustfsadmin`）；真实环境请在向导密钥步填写或安装后轮换。
