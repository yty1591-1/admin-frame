# Compose 依赖与应用矩阵

按**启动环境**选择入口文件；共享服务定义在 `services/`，入口决定「拉哪些能力」、端口/口令覆盖，以及是否拉起应用进程。

| 入口 | 能力 | 典型命令 |
|------|------|----------|
| [`local.yml`](./local.yml) | MySQL + Redis + 五进程 + 自动安装；`--profile object` 加 RustFS | `make local-up` / `make local-deps` |
| [`ci.yml`](./ci.yml) | MySQL + Redis + RustFS（全开，对齐集成测试） | `make ci-full` / `scripts/ci/run-integration-tests.sh` |
| [`prod-rehearsal.yml`](./prod-rehearsal.yml) | MySQL + Redis（鉴权）+ RustFS + Vault + 五进程（mTLS，不自动安装） | `make prod-up` |

应用镜像构建见 [`../docker/Dockerfile`](../docker/Dockerfile)（构建上下文为仓库根）。共享构建定义见 [`services/apps.yml`](./services/apps.yml)。

对象存储统一为 **RustFS** `rustfs/rustfs:1.0.7`（S3 兼容；RELS-01 禁止 `:latest`）。

本地 dotenv：

```bash
cp deploy/compose/local.env.example deploy/compose/local.env
cp deploy/compose/prod.env.example deploy/compose/prod.env
```

prod 演练辅助脚本在 [`prod/`](./prod/)：`gen-mtls-certs.sh`、`vault-init.sh`、`reset-config-secrets.sh`、`vault.hcl`。

首装导入 YAML 模板在 [`install/`](./install/)（按 `CONFIGCENTER_ENV` 选用；经 `/setup/install` 上传，不是运行时 `configs/`）。
