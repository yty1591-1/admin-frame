-- 000068 (down): 撤销配置台准入权限种子。
DELETE FROM iam_role_permission WHERE permission_code = 'config:console:access';
DELETE FROM iam_permission WHERE code = 'config:console:access';
