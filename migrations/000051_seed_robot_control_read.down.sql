-- 000051 (down): 删除 A 端机器人只读控制台权限与入口。

DELETE FROM iam_role_permission WHERE permission_code = 'robot:control:read';
DELETE FROM iam_menu WHERE channel = 'admin' AND code = 'robot.control';
DELETE FROM iam_permission WHERE code = 'robot:control:read' AND channel = 'admin';
