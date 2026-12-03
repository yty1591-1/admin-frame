-- 000052 (down): 删除 A 端命令式机器人控制权限。

DELETE FROM iam_role_permission WHERE permission_code = 'robot:control:operate';
DELETE FROM iam_permission WHERE code = 'robot:control:operate' AND channel = 'admin';
