-- 000045 (down): 回滚文件中心权限点种子。
--
-- 只删本迁移引入的权限点与授权；system_admin 角色本身不属于本迁移，不动。

DELETE FROM iam_role_permission WHERE permission_code IN (
    'storage:object:read',
    'storage:object:write',
    'storage:object:delete',
    'storage:quota:read',
    'storage:quota:write'
);

DELETE FROM iam_permission WHERE code IN (
    'storage:object:read',
    'storage:object:write',
    'storage:object:delete',
    'storage:quota:read',
    'storage:quota:write'
);
