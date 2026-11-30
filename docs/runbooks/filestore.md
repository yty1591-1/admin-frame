# 文件中心（filestore）

| 字段 | 内容 |
|------|------|
| 告警 ID | `filestore.upload.error_rate_high` / `filestore.quota.reject_rate_high` / `filestore.pending.backlog` |
| 级别 | P1（桶不可用）/ P2（上传失败率、配额拒、pending 堆积、sweep 停滞） |
| 服务 / 端 | admin-api / biz-api / c-api / worker；依赖对象存储 |
| 最后更新 | 2026-11-29（FS-R08 骨架） |

> 设计说明：[filestore.md](../design/filestore/filestore.md) §13；完善计划：[filestore-remediation-plan.md](../plans/filestore/filestore-remediation-plan.md)。

## 症状

- `/readyz` 中 `storage:*` 失败，或上传接口大面积 5xx / 50300。
- `filestore_upload_total{result="error"}` 比例升高；`filestore_quota_rejected_total` 突增。
- `filestore_pending_tickets` 持续升高；worker 长时间无 `filestore sweep done` 日志。

## 影响

- 影响端：启用 `filestore.enabled=true` 的三端上传 / 下载；未启用时路由本不存在（404）。
- 数据正确性：配额误判会导致误拒或超卖；孤儿对象占桶空间但不进元数据。

## 排查

1. 确认配置：`filestore.enabled`、`filestore.bucket` 是否在 `storage.buckets` 内；驱动是否支持 PostPolicy / PartPresign（装配期应 fail-fast）。
2. 查指标：`filestore_upload_total`、`filestore_quota_rejected_total`、`filestore_pending_tickets`、`filestore_sweep_deleted_total`。
3. 查日志（禁止打 filename / URL）：`service=*-api` / `worker`，关键字 `filestore`。
4. 对象存储侧：桶可达性、凭证、生命周期规则（未完成 multipart 清理）。

## 缓解与恢复

### 1. 桶不可用

1. 确认对象存储控制台 / 网络；必要时切只读公告，**不要**把 `filestore.enabled` 临时改 true 却指向坏桶。
2. 凭证轮换见下方「AK/SK 轮换」。
3. 恢复后 `/readyz` 绿、抽样 CreateTicket → Complete 冒烟。

### 2. AK/SK 轮换

1. 配置中心写入新密钥版本（`config_secret`），保留旧版本至 ≥ `filestore.ticket_ttl` 与 `download_ttl` 的较长者。
2. 热更或滚动重启消费新密钥；先新后旧。
3. 验证：新签票成功，旧票据在 TTL 内仍可 complete。

### 3. 孤儿对象清理

1. 只读比对：桶前缀 `List` vs `file_object`（按 tenant/category）；**禁止**脚本自动删。
2. 人工确认后删除桶内无元数据对象；补审计说明。
3. 长期应对：依赖 sweep + 桶 lifecycle abort incomplete multipart。

### 4. 误删恢复

1. 回收站内：`POST .../files/{id}/restore`（权限 `storage:object:write`）。
2. 已 `purged`：仅当桶开启版本化 / 跨区副本时可运维恢复；否则不可逆，走业务补传。

### 5. 配额误判

1. 对比 `file_tenant_usage.used_bytes` 与桶侧汇总（抽样租户）。
2. 偏差大时：**停写**该租户上传 → 对账脚本（挂账：`scripts/ops/filestore-reconcile.sh` 尚未落地）→ 人工校准并写 `file.usage_reconciled` 审计。
3. 临时 `filestore.quota_enforced=false` 仅用于排障，必须限时并留变更单。

### 6. sweep 停滞

1. 确认 `worker` 存活且装配了 `EnableSweep`；查 `filestore sweep failed` 日志。
2. 检查 DB 锁与 `file_upload_ticket` / `file_object` 过期行是否堆积。
3. 恢复后观察 `filestore_sweep_deleted_total` 与 `filestore_pending_tickets` 回落。

## 升级

- P1：15 分钟内桶仍不可用或上传全线失败 → L2 Owner → 必要时 L3 SRE。
- P2：60 分钟无收敛升级。

## 相关链接

- 告警目录：[ALERTS.md](./ALERTS.md)
- 设计：[../filestore.md](../design/filestore/filestore.md)
- 启用步骤：配置中心打开 `filestore.enabled`，桶与驱动能力满足装配断言；Helm values 开关本迭代挂账（避免与 robot-tunnel 冲突）
