-- 000068 (up): 配置台准入权限种子（与 000064 幂等对齐目录门禁）。
--
-- 000064 已插入同码；本种子供 catalog 一致性测试与新环境幂等补齐。
-- 只授予平台级 system_admin：配置台是平台治理入口。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('config:console:access', '登录配置台', 'admin', 0, 370, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;

SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, 'config:console:access', 'migration-config-console-access', @now
WHERE @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = VALUES(granted_by);
