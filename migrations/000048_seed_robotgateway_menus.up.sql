-- 000048 (up): 机器人网关 A 端管理菜单。
--
-- 后端管理面（设备注册表 / 验签公钥 / 版本台账）在此前只有接口没有入口，
-- 前端也没有对应页面。本迁移把三个页面挂到「机器人网关」目录下：
--   device（设备列表）、versions（版本台账）进侧边栏；
--   deviceDetail 设 hide_in_menu：它需要 robot_id 参数，从列表进，
--   直接暴露成侧边栏入口会是一个无 id 的死链接。
--
-- 权限：三页都只需 robot:device:read（版本台账与设备属性同权，公钥读写
-- 由页面内按钮的 v-access 与服务端 perm 兜底，不在菜单层重复表达）。
-- 幂等：按 (channel, code) 更新展示字段；固定主键放保留段，避免与雪花 ID 冲突。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_menu
    (id, channel, code, parent_code, node_type, route_name, route_path, component, redirect,
        title, title_key, icon, permission_code, sort, hide_in_menu, keep_alive, external_url,
        status, updated_by, created_at, updated_at)
VALUES
    (1910000000000000120, 'admin', 'robot', NULL, 'catalog',
        'RobotGateway', '/robot', '', '/robot/device',
        '机器人网关', 'page.robot.title', 'lucide:bot', NULL, 50, 0, 0, '',
        'active', 'migration-robotgateway-menus', @now, @now),
    (1910000000000000121, 'admin', 'robot.device', 'robot', 'menu',
        'RobotDevice', 'device', '/robot/device/index.vue', '',
        '设备管理', 'page.robot.menu.device', 'lucide:cpu', 'robot:device:read', 10, 0, 0, '',
        'active', 'migration-robotgateway-menus', @now, @now),
    (1910000000000000122, 'admin', 'robot.deviceDetail', 'robot', 'menu',
        'RobotDeviceDetail', 'device/:robot_id', '/robot/device-detail/index.vue', '',
        '设备详情', 'page.robot.menu.deviceDetail', 'lucide:file-text', 'robot:device:read', 20, 1, 0, '',
        'active', 'migration-robotgateway-menus', @now, @now),
    (1910000000000000123, 'admin', 'robot.versions', 'robot', 'menu',
        'RobotVersions', 'versions', '/robot/versions/index.vue', '',
        '版本台账', 'page.robot.menu.versions', 'lucide:history', 'robot:device:read', 30, 0, 0, '',
        'active', 'migration-robotgateway-menus', @now, @now)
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
