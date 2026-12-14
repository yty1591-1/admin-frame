-- 000061 (down)：恢复 web-admin 配置中心页面菜单。
-- 页面文件已删除，恢复后这些菜单会落到前端 404。

SET @now = UTC_TIMESTAMP(3);

UPDATE iam_menu
   SET status = 'active',
       hide_in_menu = CASE code
         WHEN 'system.config.edit' THEN 1
         WHEN 'system.config.versions' THEN 1
         ELSE 0
       END,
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
   SET redirect = '/system/config/items',
       updated_by = 'migration-disable-admin-config-pages',
       updated_at = @now
 WHERE channel = 'admin' AND code = 'system.config';
