-- 000052 (up): 注册 A 端命令式机器人控制权限。
--
-- 权限不会自动授予任何角色；系统管理员须按已批准的职责范围显式分配。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('robot:control:operate', '执行已批准的机器人控制动作', 'admin', 0, 645, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;
