-- 000058 (up): 对齐 Figma v3 侧栏文案（设备台账 / 版本灰度）。
-- title_key 不变，仍走 page.robot.menu.*；同步更新 title 兜底。

SET @now = UTC_TIMESTAMP(3);

UPDATE iam_menu
SET title = '设备台账',
    updated_by = 'migration-robot-menu-v3',
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot.device';

UPDATE iam_menu
SET title = '版本灰度',
    updated_by = 'migration-robot-menu-v3',
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot.versions';
