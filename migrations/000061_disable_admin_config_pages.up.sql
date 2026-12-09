-- 000061 (up)：停用 web-admin 配置中心页面菜单。
--
-- 配置项、编辑、版本、发布单、密钥改由 web-config 承载。
-- 「配置与发布」目录改为进入功能开关。

SET @now = UTC_TIMESTAMP(3);

UPDATE iam_menu
   SET status = 'disabled',
       hide_in_menu = 1,
       updated_by = 'migration-disable-admin-config-pages',
       updated_at = @now
 WHERE channel = 'admin'
   AND code IN (
     'system.config.items',
     'system.config.edit',
     'system.config.versions',
     'system.config.releases',
     'system.config.secrets'
   );

UPDATE iam_menu
   SET redirect = '/system/config/feature-flags',
       updated_by = 'migration-disable-admin-config-pages',
       updated_at = @now
 WHERE channel = 'admin' AND code = 'system.config';
