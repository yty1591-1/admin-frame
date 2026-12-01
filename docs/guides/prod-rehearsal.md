# 本机 prod 演练

> **定位**：在本机以 `CONFIGCENTER_ENV=prod` 用 Docker Compose 拉起五进程，验证生产门禁（Vault KEK、mTLS、prod-like 播种）。
> **禁止**：把演练口令 / root token / 自签证书用于任何真实环境。
> **关联**：[local-development.md](./local-development.md)、[runbooks/config-center.md](../runbooks/config-center.md)、[runbooks/key-ceremony.md](../runbooks/key-ceremony.md)。

## 1. 与 local/dev 的差异

| 项 | local (`deploy/compose/local.yml`) | prod 演练 (`deploy/compose/prod-rehearsal.yml`) |
|----|-------------------------------------|-----------------------------------------------|
| `CONFIGCENTER_ENV` | `dev` | `prod` |
| KEK | LocalKEK（`CONFIGCENTER_LOCAL_KEK_HEX`） | Vault Transit（禁止 local） |
| config-api TLS | 明文 HTTP | mTLS `require` |
| 播种 | compose `install-runner` 自动 begin/apply/complete | 最小启动保持 `pending`；Admin `/setup/install` 手动完成 |
| Vault | 一般不需要 | **file 存储**（非 `-dev`）；`vault-init` 解封并把 root token 写入 `var/prod-vault/` |

> Vault 容器重启后须再跑 `make prod-vault-init` 解封（`make prod-start` / `prod-restart` 已自动依赖该目标）。Transit 密钥材料在 volume 中，**不要**在仍保留 MySQL 密文时重建该 volume。若已丢失 Vault 数据：先 `bash deploy/compose/prod/reset-config-secrets.sh`，再 init + 启动 config-api 重新播种。

## 2. 一键流程

```bash
make prod-up
```

等价拆步：

```bash
make prod-deps          # MySQL + Redis + RustFS + Vault（--wait）
make prod-env           # cp deploy/compose/prod.env.example deploy/compose/prod.env
make prod-certs         # var/prod-mtls/{ca,server,client-*}.*
make prod-vault-init    # transit/keys/configcenter
make prod-start         # 构建并拉起 migrate + 五进程（导出 VAULT_TOKEN）
make prod-status
# 浏览器打开 Admin /setup/install，填入 CONFIG_INSTALL_SETUP_TOKEN 完成播种
# 可上传 deploy/compose/install/prod-rehearsal.yaml 预填（RustFS + Redis）
```

> **禁止**：在 WSL 里用 `nohup` 拉 Windows `.exe`。应用与依赖一律走 Docker Compose。

## 3. 探测

```bash
curl -s -o /dev/null -w "%{http_code}\n" --cacert var/prod-mtls/ca.crt \
  --cert var/prod-mtls/client.crt --key var/prod-mtls/client.key \
  https://127.0.0.1:8085/readyz

curl -s -o /dev/null -w "%{http_code}\n" http://127.0.0.1:8081/readyz
```

> Git Bash 自带 curl 多为 Schannel，可能无法加载 PEM 客户端证书；可用 python ssl，或安装支持 OpenSSL 后端的 curl。

## 4. 关键变量（见 `deploy/compose/prod.env.example`）

最小启动必填：

- 基础设施：`ADMIN_FRAME_DB_*`（DSN 使用容器主机名 `mysql`，须加引号）
- 配置中心：`CONFIGCENTER_ENV=prod`、`CONFIGCENTER_KEK_DRIVER=vault`、`VAULT_ADDR=http://vault:8200`（`VAULT_TOKEN` 由 `make prod-start` 从 `var/prod-vault/root.token` 导出，**仅注入 config-api / admin-api**）
- 首次安装令牌：`CONFIG_INSTALL_SETUP_TOKEN`（ADR-0017；**仅**供 Admin `/setup/install`，compose 不自动安装）
- mTLS：证书挂载到 `/certs`，`CONFIG_API_MTLS=require`、`CONFIG_API_NAMESPACE_ALLOWLIST`（须覆盖注册表全部 namespace：`platform,identity,iam,audit,tenant,notification,filestore,robotgateway`；漏项会让业务进程拉全量快照时 403 退出）
- 密钥播种授权：`CONFIG_BOOTSTRAP_GRANT_IDENTITY`（prod 必填，CC-R-05）
- 每进程唯一 `ADMIN_FRAME_ID_NODE_ID`（compose 按角色覆盖 1～5）

> `prod-start` 仅强等 `config-api` 健康；业务进程未安装前 `/readyz` 503 属预期。`admin-api` 可进入 setup-only 以打开 `/setup/install`。

> **对象存储配置走配置中心**：不要在 `prod.env` 声明业务变量。`storage.*` 由安装向导填写；AK/SK 进 `config_secret`。

## 5. 停止

```bash
make prod-stop
docker compose -f deploy/compose/prod-rehearsal.yml down
```

## 6. 相关路径

| 路径 | 说明 |
|------|------|
| `deploy/compose/prod.env.example` | 可跟踪样例 |
| `deploy/compose/prod.env` | 本机 dotenv（gitignore） |
| `deploy/compose/install/prod-rehearsal.yaml` | 首装导入模板（RustFS；非运行时 configs） |
| `deploy/compose/prod-rehearsal.yml` | MySQL/Redis/RustFS/Vault + 应用栈（端口绑 `127.0.0.1`） |
| `deploy/compose/prod/vault.hcl` | Vault file 存储配置 |
| `deploy/compose/prod/gen-mtls-certs.sh` | 自签 CA / server / 各进程 client 证书 |
| `deploy/compose/prod/vault-init.sh` | Vault init / unseal / Transit |
| `deploy/compose/prod/reset-config-secrets.sh` | 清空 `config_secret*` 以便换 KEK 后重播 |
| `var/prod-mtls/` | 自签证书（gitignore via `/var/`）；`FORCE_REGEN=1` 后须重启应用栈 |
| `var/prod-vault/` | unseal key / root token（gitignore via `/var/`） |
