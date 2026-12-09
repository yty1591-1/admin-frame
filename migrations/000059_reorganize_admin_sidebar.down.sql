-- 000059 (down): 还原 A 端侧栏重组前的菜单归属与展示字段。

SET @now = UTC_TIMESTAMP(3);
SET @actor = 'migration-admin-sidebar-reorg-down';

-- 恢复租户目录及列表子项。
UPDATE iam_menu
SET parent_code = 'tenant',
    route_path = 'list',
    title = '租户管理',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'tenant.list';

UPDATE iam_menu
SET status = 'active',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'tenant';

-- 恢复身份目录及身份子项的原路径。
UPDATE iam_menu
SET title = '身份管理',
    redirect = '/identity/account',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'identity';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = 'm2m',
    sort = 20,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'identity.m2m';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = 'scim',
    sort = 30,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'identity.scim';

-- 恢复访问控制目录与角色、授权子项。
UPDATE iam_menu
SET title = '访问控制',
    redirect = '/system/role',
    sort = 20,
    status = 'active',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam';

UPDATE iam_menu
SET parent_code = 'iam',
    route_path = '/system/role',
    title = '角色管理',
    title_key = 'page.access.role',
    icon = 'lucide:shield',
    sort = 5,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.role';

UPDATE iam_menu
SET parent_code = 'iam',
    route_path = '/iam/binding',
    sort = 20,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.binding';

UPDATE iam_menu
SET parent_code = 'iam',
    route_path = '/iam/template',
    sort = 30,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.template';

UPDATE iam_menu
SET parent_code = 'iam',
    route_path = '/iam/permission',
    sort = 40,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.permission';

UPDATE iam_menu
SET parent_code = 'iam',
    route_path = '/iam/check',
    sort = 50,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.check';

-- 恢复本迁移调整的治理与运营展示字段。
UPDATE iam_menu
SET sort = 30,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'governance';

UPDATE iam_menu
SET title = '变更审批',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.change';

UPDATE iam_menu
SET sort = 40,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.certification';

UPDATE iam_menu
SET title = '配置列表',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.config.items';

UPDATE iam_menu
SET title = '发布单',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.config.releases';

UPDATE iam_menu
SET sort = 40,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.config';

UPDATE iam_menu
SET title = '消息运营',
    sort = 50,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'messaging';

UPDATE iam_menu
SET title = '通知单',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'messaging.notifications';

UPDATE iam_menu
SET title = '合规审计',
    sort = 60,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'audit';

UPDATE iam_menu
SET title = '系统管理',
    sort = 90,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system';

UPDATE iam_menu
SET title = '菜单资源',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.menu';

-- 恢复机器人菜单文案；000058 原有名称为「版本灰度」。
UPDATE iam_menu
SET title = '机器人网关',
    sort = 50,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot';

UPDATE iam_menu
SET title = '版本灰度',
    sort = 30,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot.versions';
