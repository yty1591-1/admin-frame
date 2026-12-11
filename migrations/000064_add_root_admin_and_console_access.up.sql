-- 000064 (up): 根账号标记 + 配置台准入权限（配置台 §9.3 / 模块字段规划 M4）。
--
-- is_root：NULL=非根，1=根账号；唯一键允许多个 NULL，全库至多一个根。
-- 存量固定引导账号（1900000000000000002）若仍存在则回填为根。
-- config:console:access：配置台登录签发闸门权限，授予 system_admin。

SET @now = UTC_TIMESTAMP(3);

ALTER TABLE identity_account
    ADD COLUMN is_root TINYINT NULL DEFAULT NULL
        COMMENT '根账号标记：1=根账号；NULL=非根；全库至多一个'
        AFTER must_change_password,
    ADD UNIQUE KEY uk_identity_account_root (is_root)
        COMMENT '全库至多一个根账号；非根为 NULL 不冲突';

UPDATE identity_account
SET is_root = 1, updated_at = @now
WHERE id = 1900000000000000002
  AND deleted_at IS NULL
  AND is_root IS NULL;

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('config:console:access', '登录配置台', 'admin', 0, 365, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;

SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, 'config:console:access', 'migration-root-admin', @now
WHERE @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = VALUES(granted_by);
