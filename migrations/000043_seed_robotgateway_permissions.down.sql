-- 000043 (down): 回滚机器人网关权限点种子。
--
-- 只删本迁移引入的权限点与授权；system_admin 角色本身不属于本迁移，不动。

DELETE FROM iam_role_permission WHERE permission_code IN (
    'robot:state:read',
    'robot:state:subscribe',
    'robot:motion:acquire',
    'robot:motion:command',
    'robot:motion:speed',
    'robot:control:mode',
    'robot:network:cellular',
    'robot:network:wifi',
    'robot:auth:revoke',
    'robot:body:connect',
    'robot:body:stand',
    'robot:body:lie',
    'robot:body:skill',
    'robot:navigation:mission',
    'robot:navigation:charge',
    'robot:voice:control',
    'robot:hmi:alarm',
    'robot:device:read',
    'robot:device:write',
    'robot:keys:read',
    'robot:keys:write'
);

DELETE FROM iam_permission WHERE code IN (
    'robot:state:read',
    'robot:state:subscribe',
    'robot:motion:acquire',
    'robot:motion:command',
    'robot:motion:speed',
    'robot:control:mode',
    'robot:network:cellular',
    'robot:network:wifi',
    'robot:auth:revoke',
    'robot:body:connect',
    'robot:body:stand',
    'robot:body:lie',
    'robot:body:skill',
    'robot:navigation:mission',
    'robot:navigation:charge',
    'robot:voice:control',
    'robot:hmi:alarm',
    'robot:device:read',
    'robot:device:write',
    'robot:keys:read',
    'robot:keys:write'
);
