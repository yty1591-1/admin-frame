-- 000053 (down): 移除机体模式 scope 授权码与 A 端运动流权限。

DELETE FROM iam_role_permission
WHERE permission_code IN (
    'robot:body:general_mode',
    'robot:body:stair_enter',
    'robot:control:motion'
);

DELETE FROM iam_permission
WHERE code IN (
    'robot:body:general_mode',
    'robot:body:stair_enter',
    'robot:control:motion'
);
