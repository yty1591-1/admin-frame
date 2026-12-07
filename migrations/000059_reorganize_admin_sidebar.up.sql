-- 000059 (up): 按管理员日常任务重组 A 端侧栏。
-- 保留现有菜单 code、权限码与组件；目录迁移时使用绝对路径以维持原 URL。

SET @now = UTC_TIMESTAMP(3);
SET @actor = 'migration-admin-sidebar-reorg';

-- 1) 机器人管理：沿用 robot 目录与现有页面路由。
UPDATE iam_menu
SET title = '机器人管理',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot';

UPDATE iam_menu
SET title = '设备版本分布',
    sort = 20,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'robot.versions';

-- 2) 租户列表提升为一级入口，避免只有一个子项的空目录层级。
UPDATE iam_menu
SET parent_code = NULL,
    route_path = '/tenant/list',
    title = '租户管理',
    sort = 20,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'tenant.list';

UPDATE iam_menu
SET status = 'disabled',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'tenant';

-- 3) 合并身份管理与访问控制，保留既有 code 和 URL。
UPDATE iam_menu
SET title = '身份与权限',
    redirect = '/system/role',
    sort = 30,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'identity';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/system/role',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.role';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/iam/binding',
    sort = 20,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.binding';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/iam/template',
    sort = 30,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.template';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/iam/permission',
    sort = 40,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.permission';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/iam/check',
    sort = 50,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.check';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/identity/m2m',
    sort = 60,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'identity.m2m';

UPDATE iam_menu
SET parent_code = 'identity',
    route_path = '/identity/scim',
    sort = 70,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'identity.scim';

UPDATE iam_menu
SET status = 'disabled',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam';

-- 4) 治理与运营分类排序及文案。
UPDATE iam_menu
SET sort = 40,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'governance';

UPDATE iam_menu
SET title = '授权变更审批',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.change';

UPDATE iam_menu
SET sort = 20,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'iam.certification';

UPDATE iam_menu
SET title = '配置项',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.config.items';

UPDATE iam_menu
SET title = '发布与回滚',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.config.releases';

UPDATE iam_menu
SET sort = 50,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.config';

UPDATE iam_menu
SET title = '通知管理',
    sort = 60,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'messaging';

UPDATE iam_menu
SET title = '通知记录',
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'messaging.notifications';

UPDATE iam_menu
SET title = '审计中心',
    sort = 70,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'audit';

-- 5) 系统管理置于末尾，并统一菜单管理文案。
UPDATE iam_menu
SET title = '系统管理',
    sort = 90,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system';

UPDATE iam_menu
SET title = '菜单管理',
    sort = 10,
    updated_by = @actor,
    updated_at = @now
WHERE channel = 'admin' AND code = 'system.menu';
