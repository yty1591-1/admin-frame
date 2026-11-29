-- 000045 (up): 文件中心（filestore）权限点种子。
--
-- 5 条权限点，端别按「谁能实际承担该动作的风险」划分：
--   1. storage:object:read / write / delete（channel=both, data_bearing=1）：
--      A/B/C 三端都要读写自己的文件，且必须受 tenant 与数据范围收缩。
--   2. storage:quota:read / write（channel=admin）：容量报表与上限调整属于
--      平台运营职责，商户不得自行提额。
--
-- 不复用已弃用的 file:read / file:write：那两个是演示域遗留码，语义为
-- 「任意文件读写」，没有租户维度；复用会让历史授权意外获得新域能力。
--
-- 自动授予范围刻意最小：
--   * system_admin 只拿 quota:read / quota:write（平台运维确实需要）；
--   * object:read / write / delete 一律不自动授予任何角色，由商户在 B 端
--     按业务需要授权，避免「上线即放行」。
-- 权限逐项授予、不写通配符（iam.security.allow_wildcard=false）。
-- 不种菜单：文件中心前端的菜单项随页面交付再种，先种会产生点不开的死入口。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('storage:object:read', '查看文件与签发下载地址', 'both', 1, 635, 'active', @now, @now),
    ('storage:object:write', '上传文件', 'both', 1, 645, 'active', @now, @now),
    ('storage:object:delete', '删除与恢复文件', 'both', 1, 655, 'active', @now, @now),
    ('storage:quota:read', '查看存储容量报表', 'admin', 0, 665, 'active', @now, @now),
    ('storage:quota:write', '调整存储配额', 'admin', 0, 675, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    data_bearing = VALUES(data_bearing),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;

-- 只把平台侧配额治理码授予已存在的 system_admin（000005 建立）。
-- 对象读写码不自动授予：由商户按业务在 B 端显式授权。
SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, p.code, 'migration-filestore-domain', @now
FROM iam_permission p
WHERE p.code IN (
        'storage:quota:read',
        'storage:quota:write'
    )
  AND @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = VALUES(granted_by);
