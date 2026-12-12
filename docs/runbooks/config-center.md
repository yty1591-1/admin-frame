# 配置中心告警处置（Config Center）

> 适用：`config.client_stale`、`config.publish_failure`、`config.fetch_error`、
> `config.pending_approval`、`config.db_latency`、`config.rollback`、
> `config.snapshot_corrupt`、`config.cold_start_degraded`。
> 关联规范：`docs/standards/config-standards.md`（CFG-01～12）、[ADR-0016](../adr/0016-config-service-pull-model.md)、模块字段规划 M4。
> 原则：业务进程经 **config-api 拉取**；远端失败读本地缓存；二者皆无则启动失败。
> 首次就绪：config-api 启动自举补齐并推进 ready；根账号用 `CONFIG_BOOTSTRAP_ADMIN_*`；安装向导与 SETUP_TOKEN 已下线。

## 症状与告警

| 告警 | 典型症状 | 首要判断 |
|------|----------|----------|
| `config.client_stale` | 快照年龄持续增长，管理面改配置不生效 | 长轮询失败还是 config-api 不可用 |
| `config.publish_failure` | 发布返回 5xx / 409，指针未前移 | 数据库、CAS 冲突 |
| `config.fetch_error` | 客户端拉取失败率上升 | config-api / 网络 / 身份 |
| `config.snapshot_corrupt` | 本地缓存完整性校验失败 | 缓存文件被篡改 |
| `config.cold_start_degraded` | 冷启动无可用缓存（历史指标；现多为 fail-fast） | 首次部署未先起 config-api |
| `config.pending_approval` | 发布单长期停在待审批 | 审批人缺席或流程阻塞 |
| `config.db_latency` | 管理面 P99 升高 | 慢查询、连接池、锁竞争 |
| `config.rollback` | 出现回滚审计事件 | 回滚原因与影响面 |

## 影响与范围

- 运行期：config-api 短暂不可用时，进程继续使用内存中上一份配置；本地缓存仅服务重启灾备。
- 管理面故障影响发布、回滚、审批，不影响已装载配置。
- 缓存完整性失败属于可信性事件：拒绝装载该文件，依赖远端或 fail-fast。
- 首次部署无缓存时，config-api 是启动强依赖，须多副本。

## 排查步骤

1. **确认范围**：`max by (namespace) (config_client_snapshot_age_seconds)`。
2. **看客户端日志**：检索 `configboot` / `configcenter refresh`，区分拉取、缓存、长轮询。
3. **看 config-api**：`/readyz`、NetworkPolicy、服务身份头、mTLS（`CONFIG_API_MTLS`）。
4. **看管理面**：`rate(config_admin_request_total{result="fail"}[5m])` 与延迟直方图。
5. **看数据库**：仅 config-api / admin-api 读写配置表；业务库账号可收回配置表读权限。
6. **核对发布单**：`config_release_pending_approval` 与指针 CAS。
7. **核对回滚**：审计事件 `config.release.rollback`。

## 缓解与恢复

### 客户端拉取失败 / 过期

- 保留本地缓存目录（`CONFIGCENTER_CACHE_DIR`，默认 `var/configcenter-cache`），权限 0600。
- 确认 `CONFIG_API_URL`、`CONFIG_SERVICE_IDENTITY`、TLS 后等待长轮询唤醒（约 1s）或重启拉取。

### 缓存损坏

- 删除损坏的 namespace 缓存文件，依赖 config-api 重新拉取；首次无远端则进程退出。
- 不要手工改写缓存 JSON。

### 首次部署 / 启动自举

1. 先起 `config-api`：`CONFIGCENTER_ENV` 与 `ADMIN_FRAME_DB_*` 必填；无根账号时还须 `CONFIG_BOOTSTRAP_ADMIN_SUBJECT` / `CONFIG_BOOTSTRAP_ADMIN_PASSWORD`。启动即按声明补齐并 `MarkStartupReady`（CFG-09 / M4）。
2. 起 `admin-api` 与其它业务进程；缺键或 config-api 未就绪时 **fail-fast**，在配置台或部署变量修复后重启。
3. 业务进程设置：
   - `CONFIG_API_URL`
   - `CONFIG_SERVICE_IDENTITY`
   - `CONFIGCENTER_ENV`（必须在 Validate 前注入进程身份证；禁止 Load 后再补写）
   - 可选 `CONFIGCENTER_NAMESPACES` / `CONFIGCENTER_CACHE_DIR`
4. **config-api（staging/prod）额外强制（CC-R-04）**：
   - `CONFIG_API_MTLS=require`
   - `CONFIG_API_TLS_CERT` / `CONFIG_API_TLS_KEY` / `CONFIG_API_TLS_CLIENT_CA`
   - `CONFIG_API_NAMESPACE_ALLOWLIST`（例：`admin-api:platform,identity;biz-api:platform,identity;*:platform`）
5. 确认拉取成功后再挂流量；配置台首登强制改密。
6. staging/prod 禁止业务密钥裸 env；须走 secretclient（CC-R-03/05）。
7. 根账号口令 / MFA 丢失：不提供在线找回，按 [root-admin-recover.md](./root-admin-recover.md) 执行离线恢复。

### 缺键阻塞启动

- 症状：业务进程启动失败，日志含 `missing required config keys` 或 `config-api not ready`；不再进入 setup-only。
- 降级态的暴露面：只有 `/healthz`、`/readyz`、`/version` 与 `/admin/v1/install/*`；`/metrics` 与全部业务路由 404，别拿降级态的 404 当成网关故障。
- 退出方式：安装完成后 admin-api **自动退出（退出码 0）**，由编排重启为正常进程；无编排环境把它当成长驻服务时，设 `ADMIN_FRAME_SETUP_ONLY_AUTO_EXIT=false`，修复后手工重启。`/readyz` 恢复 200 才可挂流量。
- 定位：`GET /admin/v1/install/status` 看 `gaps` 与 `blocking_count`；`GET /admin/v1/install/schema` 看这些键的类型/默认值/校验规则。
- 修复：`POST /admin/v1/install/begin` 带 `reason:"repair"`（服务端把阻塞键冻结成 `repair_keys` 白名单）→ 向导只渲染阻塞键 → `apply` → 响应 `remaining_gaps` 为空 → `complete`。
- `complete` 时仍有阻塞键返回 `40000`，状态保持 `installing`（租约 15 分钟）：可继续 `apply`，不必重新 `begin`。
- 白名单外的键一律 400：repair 不是日常配置渠道，非阻塞变更仍走管理面 `create draft → publish`。
- 「键存在但取值非法」的两级处置：① 先看 admin-api 启动日志有没有 `resetting invalid values to declared defaults: platform/db.driver`——有则说明进程已调 `POST /internal/v1/configs/repair/reset-defaults` 自动把值退回声明默认值并重载，重启后应恢复；② 若日志是 `config still invalid after reset` 或 `reset invalid values failed`，说明默认值也不满足校验或 config-api 拒绝（敏感键/无默认值/未声明），此时按 `config: invalid config: config validation failed: ...` 定位键，走管理面 `create draft → publish` 修正。
- 自愈通道的边界：只有「注册表声明过、有默认值、非敏感」的键会被重置；调用方（admin-api）只声明 `namespace/key`，不能指定取值；每次重置生成 `install-reset-defaults` 发布，审计 `config.release.publish` 带 `mode=reset-defaults`，可据此回溯。
- 注意覆盖口径：`gaps` 只统计 key spec 的 `Required` 键。`auth.jwt.secret` 缺失、KEK/mTLS 证书错误这类「非快照」故障默认仍是 crash-loop，不会进降级态——按 §密钥与证书排障。
- 若诊断不出缺值（`config validation failed` 但填占位值也不通过）：进程会继续 crash-loop，此时用 `declared_keys` 打开 repair——`POST /admin/v1/install/begin {"reason":"repair","declared_keys":["platform/auth.jwt.secret"]}`。键必须已在注册表声明、非敏感、且尚未在生效快照有值，否则 400；上限 64。被声明的键同样计入 `remaining_gaps` 与 `complete` 门禁。
- 反过来，如果启动日志出现 `missing values block startup, entering setup-only mode: ...`，说明是「缺值」而非「值非法」，直接开向导按 schema 填即可，不需要 `declared_keys`。

### 回滚

- 管理面回滚到历史 Release 须填写 `reason`（可回滚到任意曾发布快照；无审批、无需 break_glass）。
- 审计事件 `config.release.rollback` 含破玻璃标记；**24h 内**由第二人补审并留痕。
- 观察长轮询 1s 量级唤醒与 `config_hot_view_version`。

### Helm 引导

- `configCenter.enabled`、`apiURL`（空则推导 Release 内 config Service）、`env`、`namespaces`、`cacheDir`、`cacheVolume`（emptyDir）。
- 业务 workload 注入 `CONFIG_API_*` / `CONFIGCENTER_*`；`config` workload 自身不注入拉取变量。

### 热更生效验证

逐键验证「改了真的生效」，不要只看 `config_hot_key_applied_total` 递增。

| 键 | 验证动作 | 期望 |
|----|----------|------|
| `log.level` | 改为 `debug` 并发布 | 一个刷新周期内出现 debug 日志；`config_hot_view_version` +1 |
| `rate_limit.rps` / `burst` | 把 `burst` 调到明显偏小（如 2） | 持续压测在第 3 个请求开始返回 429；调回后恢复 |
| `async.outbox.poll_interval` | 调到 `5s` | worker 投递延迟升到 5s 量级 |

通用断言：

- **startup 键**：改 `server.addr` 并发布 → 不生效（需重启），`config_hot_ignored_total` 递增。
- **非法值**：`config_hot_reload_total{result="rejected"}` 递增，旧视图保留。

## 原生 JSON 值模型（schema_version=2）

适用：迁移 `000066`（`value_text` → `value_json`）与读写原生 JSON / 复合类型的 config-api、业务进程、web-config 同窗口上线。规格见 [配置值类型设计](../superpowers/specs/2026-12-12-config-value-types-array-map-object-design.md)。

### 部署顺序

1. **DB**：执行迁移至含 `000066`（干净库或存量均可；脏 bool / 非法 json 会使 up 失败，先在 staging 试跑）。
2. **config-api**：部署会按 `ValueJSON` 重算条目 `value_hash` / `snapshot_hash` 的版本（快照 Load、CreateRelease、bootstrap、reset-defaults、rollback）；启动补齐与发布路径写 `value_json`。
3. **对齐 / 重建生效快照（必做）**：迁移 **不** 重算历史 `item_version.value_hash`。对齐发生在 **快照组装与发布组装**（按 `ValueJSON` 现场重算），不是「空 republish 照抄旧哈希」。对每个受影响 env/namespace 重新发布一次（或走 bootstrap/reset 重建），把 release 行写入 canonical 哈希；仅靠旧二进制空 republish **无法** 愈合。
4. **业务进程与 web-config**：对齐完成后再滚动；旧客户端遇非字符串 JSON 或新客户端遇无 `schema_version` 的本地缓存均 fail-fast / 丢弃重拉。

### 冒烟（四键）

在配置台（或等价 API）对当前环境核对：

| 键 | 期望 `value_type` | 冒烟动作 |
|----|-------------------|----------|
| `auth.jwt.audience` | `array`（`element_type=string`） | 读值 → 改列表（增删一项）→ 保存 → 发布 → 业务侧 audience 生效 |
| `identity.m2m.allowed_scopes` | `array` | 同上；确认禁通配仍由业务侧拒绝 |
| `filestore.allowed_categories` | `array` | 同上 |
| `identity.scim.group_role_map` | `map` | 键值表增改一行 → 保存 → 发布 |

另：用 mock/领域测覆盖 `object` 全链路即可；本期无生产 `object` 键。

### 回滚

- **整包回退**：业务/web-config → config-api 镜像回退，再对迁移执行 `000066` down（标量去 JSON 引号、复合写回 compact 文本）。**不做**新旧协议混合运行。
- 元数据 `value_type`（四键升格）随旧二进制回退；必要时对声明不一致的键做一次受控订正发布。

## 升级

已移除：`CONFIGCENTER_SNAPSHOT_FILE(S)`、`CONFIGCENTER_SNAPSHOT_PUBLIC_KEYS`、
`CONFIGCENTER_SNAPSHOT_SIGNING_KEY*`、`CONFIGCENTER_ENABLED_NAMESPACES`、
`CONFIGCENTER_ALLOW_MISSING_CONFIG`。请改用上述拉取引导变量，并先起 config-api。

## 相关链接

- [ALERTS.md](./ALERTS.md)
- [secret-management.md](./secret-management.md)
- [CONFIG_STANDARDS.md](../standards/config-standards.md)
- [ADR-0016](../adr/0016-config-service-pull-model.md)
- [config-center-plan.md](../plans/configcenter/config-center-plan.md)
- [admin-console-api.md](../design/configcenter/admin-console-api.md)
- [module-config-field-plan.md](../plans/configcenter/module-config-field-plan.md)
- [配置值类型设计](../superpowers/specs/2026-12-12-config-value-types-array-map-object-design.md)
