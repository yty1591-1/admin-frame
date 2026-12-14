# admin-frame Helm Chart（ENT-05）

部署 `admin-api` / `biz-api` / `c-api` / `worker` 与迁移 Job，包含探针、资源、HPA、PDB、
NetworkPolicy、ServiceMonitor 与安全上下文。

## 1. 结构

```text
deploy/helm/admin-frame/
├── Chart.yaml
├── values.yaml            # 默认值（开发基线）
├── values-dev.yaml        # 内存依赖，本地预览
├── values-kind.yaml       # kind 验证基线（可重复跑部署/冒烟/回滚）
├── values-staging.yaml    # 真实依赖，2 副本
├── values-prod.yaml       # 3 副本 + HPA + PDB + 网络策略
└── templates/
    ├── _helpers.tpl       # 名称/标签/镜像/配置渲染
    ├── _workload.tpl      # Deployment 或 StatefulSet 共享模板
    ├── deployment-{admin,biz,c,worker}.yaml
    ├── configmap.yaml     # 每个 workload 一份应用配置
    ├── service.yaml / service-headless.yaml
    ├── ingress.yaml / hpa.yaml / pdb.yaml
    ├── networkpolicy.yaml / servicemonitor.yaml
    ├── serviceaccount.yaml     # pre-hook（weight -20）
    ├── migrate-config.yaml     # pre-hook（weight -10），迁移专用配置
    ├── migrate-job.yaml        # pre-install/pre-upgrade Hook（weight 0）
    ├── cronjob-certification-sweep.yaml  # 访问复核超期扫描（默认关闭，生产开启）
    └── NOTES.txt
```

**Hook 顺序是发布正确性的前提**：`ServiceAccount(-20) → migrate-config(-10) →
migrate Job(0) → 其余资源 → Deployment`。迁移必须先于 API 完成，否则新代码会在
旧 schema 上运行；迁移失败时整次发布中断、API 不被替换。
`make check-deploy` 用断言锁住这个顺序，不要改回 `post-*`。

## 2. 安装

```bash
# 渲染检查（不连集群）
helm lint deploy/helm/admin-frame
helm template admin-frame deploy/helm/admin-frame -f deploy/helm/admin-frame/values-staging.yaml > /tmp/render.yaml

# 预发
helm upgrade --install admin-frame deploy/helm/admin-frame \
  -n admin-frame --create-namespace \
  -f deploy/helm/admin-frame/values-staging.yaml \
  --set image.tag=sha-abcdef1 \
  --atomic --wait --timeout 10m

# 生产（镜像必须固定 digest，见 values-prod.yaml）
helm upgrade --install admin-frame deploy/helm/admin-frame \
  -n admin-frame --create-namespace \
  -f deploy/helm/admin-frame/values-prod.yaml \
  --atomic --wait --timeout 15m
```

`--atomic --wait` 是必需项：迁移 Job 失败会回滚到上一 revision（AC-ENT-05-2）。

## 3. 关键约定

| 项 | 说明 |
|---|---|
| 镜像 | `<registry>/<namespace>/<admin-api|biz-api|c-api|worker|migrate>:<tag>`；`tag` 空则回退 `Chart.AppVersion`；禁止 `latest`；`digest` 优先 |
| 配置 | 每个 workload 一份 ConfigMap（`config.yaml`），挂载到 `/etc/admin-frame`；`service`/`channel`/`addr`/`id` 由 Chart 注入 |
| 密钥 | 全部通过 `env` 的 `secretKeyRef`（见 `values-prod.yaml`）；Chart 不渲染任何明文密钥 |
| 探针 | API：`startup/live=/healthz`、`readiness=/readyz`；worker 提供健康/指标端点，默认 `probes.enabled=false`，生产覆盖值开启 |
| 多副本 ID | `statefulset.enabled=true` 时 `id.node_id_source=statefulset`（HOSTNAME ordinal）；Deployment 模式使用 `nodeID` 固定值，仅适合单副本 |
| 迁移 | `migrate.enabled=true` 时由 Hook Job 执行 `migrate -action up`，镜像内含 `/app/migrations` |
| 监控 | `serviceMonitor.enabled=true` 需要 Prometheus Operator CRD；规则见 `deploy/observability/prometheus` |
| 网络 | `networkPolicy.enabled=true` 默认拒绝，放行 Ingress→API:8080 与 DNS/DB/Redis/OTel 出站 |
| 配置生效 | Pod 模板带 `checksum/config` 注解，值为该 workload 渲染配置的 SHA-256；ConfigMap 内容变化会改变校验和并触发滚动重启。K8s 不会因为挂载的 ConfigMap 更新而自行重建 Pod，只看 `helm upgrade` 的 `deployed` 状态不足以确认进程已读到新配置（2026-11-05 实测） |
| OIDC 端点 | `env=staging/prod` 启动期强制 `auth_url` / `token_url` / `redirect_uri` / `issuer` / `jwks_url` 全部为 HTTPS，无回环地址例外。本地演练用自签 CA + `SSL_CERT_FILE` 让容器信任 IdP，并用固定 hostname（如 `KC_HOSTNAME`）保证 id_token 的 `iss` 与 `issuer` 完全一致 |

## 4. 需要预先创建的 Secret

| Secret | Key | 用途 |
|---|---|---|
| `admin-frame-db` | `dsn` | `ADMIN_FRAME_DB_DSN` |
| `admin-frame-redis` | `password` | `ADMIN_FRAME_REDIS_PASSWORD` |
| `admin-frame-jwt` | `public.pem` | RS256 公钥，挂载到 `/etc/admin-frame/jwt` |
| `admin-frame-storage` | `access_key` / `secret_key` | 对象存储凭证 |
| `admin-frame-identity` | `hash_key` / `mfa_secret_key` | 身份域主密钥（各 32 字节）；`identitySecrets.enabled=true` 时注入 |
| `admin-frame-notification` | `callback_secret` / `blacklist_salt` | c-api 回调验签（≥32 字节）与 worker 黑名单 HMAC 盐；两者缺失会在装配期直接拒绝启动 |
| `admin-frame-oauth` | `client_secret` | C 端 OAuth provider 的客户端密钥，由 `provider.client_secret_env` 指定的环境变量读取 |

密钥由 External Secrets / Vault / 云 Secrets Manager 同步，禁止 `--set` 明文传入。

## 5. 校验与门禁

```bash
bash scripts/ci/check-deploy.sh   # 结构 + helm template（可用时）+ 明文密钥/digest 断言
```

CI 使用 `azure/setup-helm` 安装 Helm 后执行 `helm template` 与 `kubeconform`；
生产发布必须使用 `--atomic --wait`。

## 机器人隧道多副本（GA-12 / GA-13）

默认 tunnel 关闭；启用后默认1副本且不启用PDB。多副本须设置
`robotTunnelAffinity.mode="on"`、共享MySQL与StatefulSet；headless Service随StatefulSet创建，
admin自动注入headless域名和HTTP容器端口，两端注入同一个亲和开关及downward API Pod身份。
禁止tunnel HPA；非法组合会令渲染失败。`helm template`只展示期望副本数，不产生真实Pod或DNS。

```bash
bash scripts/ops/robot-tunnel-drill.sh --offline
helm template drill deploy/helm/admin-frame \
  --set workloads.tunnel.enabled=true --set workloads.tunnel.replicas=2 \
  --set config.db.driver=mysql --set-string robotTunnelAffinity.mode=on \
  --set robotSessionSweep.enabled=true
```

`robotSessionSweep`默认关闭。开启后CronJob复用worker镜像/配置/密钥，采用Forbid并发策略与Job截止时间，
每次执行 `-robot-session-sweep`，默认500行×10批、1分钟超时后退出，不运行Relay；该模式实际删除过期记录，没有dry-run。
PDB不保证StatefulSet滚动或scale安全；扩容不会自动均衡存量连接。
真实演练要求显式目标和执行开关，设备与延迟数据须实际采集，详见
[机器人隧道扩缩容runbook](../../../docs/runbooks/robot-tunnel-scaling.md)。

## 6. 回滚

```bash
helm history admin-frame -n admin-frame
helm rollback admin-frame <revision> -n admin-frame --wait
```

已执行迁移的回滚需配套 down 迁移与数据库备份，见
[`docs/runbooks/release-rollback.md`](../../../docs/runbooks/release-rollback.md) 与
[`docs/runbooks/backup-restore.md`](../../../docs/runbooks/backup-restore.md)。

## 前端静态站（FE-B-04）

`frontend.webAdmin` / `frontend.webBiz` / `frontend.webConfig` 各自渲染 Deployment + Service + Ingress，
镜像来自 `image.yml`（`web-admin` / `web-biz` / `web-config`，tag 为 `sha-<short>` 或 semver，禁止 latest）：

```bash
# A 端（默认开启）
helm upgrade admin-frame deploy/helm/admin-frame \
  --set frontend.webAdmin.image.digest=sha256:<digest> \
  --set frontend.webAdmin.ingress.host=admin.example.com

# B 端（生产入口确定后开启）
helm upgrade admin-frame deploy/helm/admin-frame \
  --set frontend.webBiz.enabled=true \
  --set frontend.webBiz.ingress.enabled=true \
  --set frontend.webBiz.ingress.host=biz.example.com \
  --set frontend.webBiz.image.digest=sha256:<digest>

# 配置中心控制台（默认关闭，启用时覆盖 host）
helm upgrade admin-frame deploy/helm/admin-frame \
  --set frontend.webConfig.enabled=true \
  --set frontend.webConfig.ingress.enabled=true \
  --set frontend.webConfig.ingress.host=config.example.com \
  --set frontend.webConfig.image.digest=sha256:<digest>
```

- nginx.conf 来自 `files/nginx.conf`（源文件 `frontend/scripts/deploy/nginx.conf`，CI 断言逐字节一致），
  以 ConfigMap 下发到 `/etc/nginx/nginx.conf`；ConfigMap 变化触发 Pod 滚动（`checksum/nginx`）。
- 探针走 `/healthz`；容器以非 root + 只读根文件系统运行，`/var/cache/nginx`、`/run`、`/tmp` 用 emptyDir。
- kind 冒烟：`kubectl port-forward svc/<release>-web-admin 8080:80` 后访问 `http://127.0.0.1:8080`；
  kind 无 ingress controller，`values-kind.yaml` 已关闭 Ingress。
