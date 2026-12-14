# 根账号离线恢复

| 字段 | 内容 |
|------|------|
| 告警 ID | 无自动告警；由根账号口令 / MFA 丢失触发（人工事故） |
| 级别 | P1（平台超级管理员不可登录，等同控制面失控） |
| 服务 / 端 | config-api 控制台、admin-api；共享 `identity_*` 表 |
| 最后更新 | 2026-12-11 |

## 症状

- 触发条件（满足任一）：
  - 根账号口令丢失或怀疑泄露，且无法经在线自助改密；
  - 根账号 MFA 设备丢失，且在线「重置 MFA」不可用（§9.4 禁止他人重置根账号）；
  - 根账号因脏数据处于 `disabled` / 长期锁定，在线处置被不可变约束拦截。
- 用户可见表现：配置台 / 管理台无法以根账号登录；其它管理员仍可登录，但无法解除根账号约束。

## 影响

- 影响端与范围：仅根账号登录与其会话；业务租户流量不受影响。
- 数据正确性风险：无。恢复会撤销根账号全部会话并清除 MFA，属预期破坏性止血。
- 安全面：持有数据库写权限即可执行本命令；按破玻璃流程双人复核，事后轮换库账号凭据（如适用）。

## 排查

1. 确认库中存在未软删根账号：
   `SELECT id, status, must_change_password, locked_until FROM identity_account WHERE is_root = 1 AND deleted_at IS NULL;`
2. 确认无根账号时，本命令**不会建号**；应先按 [config-center.md](./config-center.md) 用 `CONFIG_BOOTSTRAP_ADMIN_*` 启动引导。
3. 确认执行环境可写业务库（与 `cmd/migrate` 同级权限）；本命令**不需要**主体加密密钥（只改口令哈希与会话 / MFA 行）。
4. 固定证据：记录工单号、执行人、执行时间，供审计 `attrs.operator` 对照。

## 缓解与恢复

1. 构建二进制：`make build-root-admin-recover`（产物 `bin/root-admin-recover`）。
2. 在跳板机 / 运维 Pod 注入 `ADMIN_FRAME_DB_DRIVER`、`ADMIN_FRAME_DB_DSN`（或 `-config` / `-driver` / `-dsn`）。
3. 执行（必须显式确认）：

```bash
./bin/root-admin-recover -confirm=YES -operator=INC-12345
# 可选：指定临时口令（须满足 ≥12 且三类字符）
# ROOT_ADMIN_RECOVER_PASSWORD='...' ./bin/root-admin-recover -confirm=YES -operator=INC-12345
```

4. 命令行为（单事务）：
   - 重置口令为临时口令（stdout 打印一次，stderr 为元信息）；
   - `must_change_password=1`，`token_version` 递增；
   - 强制 `status=active` 并清空 `locked_until`；
   - 删除 `identity_mfa`；
   - 撤销该账号全部 active / rotated 会话与设备族；
   - 写入 `async_outbox` 审计 `auth.password.reset`（`attrs.offline_recovery=true`）。
5. 将 stdout 口令经安全渠道交付值班，**禁止**贴进工单、聊天群或日志采集。
6. 用根账号登录配置台 → 强制改密 → 按需重新绑定 MFA。
7. 验证：改密成功后可签发令牌；审计可查到本次 `offline_recovery` 事件；旧会话访问返回 401。

## 升级

- 无根账号或软删根账号：升级 L2 identity Owner，禁止手工改 `is_root` 列碰运气。
- 执行后仍无法登录：查 identity 登录告警 runbook [identity-auth-failure.md](./identity-auth-failure.md)，并核对配置台 audience / 准入权限。
- P1：15 分钟内无收敛 → L2 Owner → 必要时 L3 SRE。
- 升级联系：见 [README.md](./README.md) 值班入口。

## 相关链接

- 设计：[`docs/design/configcenter/admin-console-api.md`](../design/configcenter/admin-console-api.md) §9.4 / §7 第 16 项
- 配置台启动与引导：[config-center.md](./config-center.md)
- 实现：`internal/identity/bootstrap.RecoverRoot`、`cmd/root-admin-recover`
