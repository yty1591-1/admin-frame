# Compose 依赖矩阵

按**启动环境**选择入口文件；共享服务定义在 `services/`，入口只决定「拉哪些能力」与端口/口令覆盖。

| 入口 | 能力 | 典型命令 |
|------|------|----------|
| [`local.yml`](./local.yml) | MySQL + Redis；`--profile object` 加 RustFS | `make local-deps` / `make local-deps-object` |
| [`ci.yml`](./ci.yml) | MySQL + Redis + RustFS（全开，对齐集成测试） | `make ci-full` / `scripts/ci/run-integration-tests.sh` |
| [`prod-rehearsal.yml`](./prod-rehearsal.yml) | MySQL + Redis（鉴权）+ RustFS + Vault | `make prod-deps` |

应用镜像构建见 [`../docker/Dockerfile`](../docker/Dockerfile)（构建上下文仍为仓库根）。

对象存储统一为 **RustFS** `rustfs/rustfs:1.0.7`（S3 兼容；RELS-01 禁止 `:latest`）。
