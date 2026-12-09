-- 000058 (down): 还原菜单 title。

SET @now = UTC_TIMESTAMP(3);

UPDATE iam_menu
SET title = '设备管理',
    updated_by = 'migration-robot-menu-v3-down',
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot.device';

UPDATE iam_menu
SET title = '版本台账',
    updated_by = 'migration-robot-menu-v3-down',
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot.versions';
