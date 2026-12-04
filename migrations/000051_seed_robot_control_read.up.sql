-- 000051 (up): A 端机器人只读控制台权限与入口。
--
-- 只授予 system_admin 会话/能力状态读取权限；任何机器人控制动作权限另行评审，
-- 不由本迁移隐式授予。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('robot:control:read', '查看机器人监控状态与遥测', 'admin', 0, 685, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;

SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, 'robot:control:read', 'migration-robot-control-read', @now
WHERE @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = VALUES(granted_by);

INSERT INTO iam_menu
    (id, channel, code, parent_code, node_type, route_name, route_path, component, redirect,
        title, title_key, icon, permission_code, sort, hide_in_menu, keep_alive, external_url,
        status, updated_by, created_at, updated_at)
VALUES
    (1910000000000000124, 'admin', 'robot.control', 'robot', 'menu',
        'RobotControl', 'control/:robot_id', '/robot/control/index.vue', '',
        '机器人监控', 'page.robot.menu.control', 'lucide:activity', 'robot:control:read', 25, 1, 0, '',
        'active', 'migration-robot-control-read', @now, @now)
ON DUPLICATE KEY UPDATE
    parent_code = VALUES(parent_code),
    node_type = VALUES(node_type),
    route_name = VALUES(route_name),
    route_path = VALUES(route_path),
    component = VALUES(component),
    redirect = VALUES(redirect),
    title = VALUES(title),
    title_key = VALUES(title_key),
    icon = VALUES(icon),
    permission_code = VALUES(permission_code),
    sort = VALUES(sort),
    hide_in_menu = VALUES(hide_in_menu),
    status = 'active',
    updated_by = VALUES(updated_by),
    updated_at = @now;
