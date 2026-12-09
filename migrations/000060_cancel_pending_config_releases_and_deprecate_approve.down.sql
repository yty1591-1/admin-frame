-- 000060 (down)：恢复 config:approve。
-- 已转为 cancelled 的发布单不回写 status。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('config:approve', '审批配置发布', 'admin', 0, 385, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    status = 'active',
    updated_at = @now;

SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, 'config:approve', 'migration-configcenter-domain', @now
WHERE @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = 'migration-configcenter-domain';
