-- 000062 (down)：恢复 config:secret:approve。
-- 已转为 cancelled 的密钥、已销毁的待审版本、已吊销的待审授权不回写。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('config:secret:approve', '审批密钥操作', 'admin', 0, 415, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    status = 'active',
    updated_at = @now;

SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, 'config:secret:approve', 'migration-configcenter-domain', @now
WHERE @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = 'migration-configcenter-domain';
