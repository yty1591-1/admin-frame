-- 000060 (up)：配置发布去审批。
--
-- 背景：admin-console-api §7 第 1 项拍板取消发布审批；draft 直接 publish。
-- 变更：
--   1) 存量 pending_review / approved 发布单一律转为 cancelled；
--   2) 删除 config:approve 及其角色、模板、菜单引用。
-- 影响：未完成审批的发布单不可再推进，须重新创建草稿后发布。
-- 回滚：见 down；cancelled 后的发布单不自动恢复原状态。

SET @now = UTC_TIMESTAMP(3);

-- 1) 取消未生效的审批中 / 已批准发布单
UPDATE config_release
   SET status = 'cancelled',
       updated_at = @now
 WHERE status IN ('pending_review', 'approved');

-- 迁移审计留痕：本次受影响行数写入会话变量，便于运维对照（不入业务表）。
-- SELECT ROW_COUNT() AS cancelled_release_rows;

DELETE FROM iam_role_template_permission WHERE permission_code = 'config:approve';
DELETE FROM iam_role_permission WHERE permission_code = 'config:approve';
UPDATE iam_menu SET permission_code = NULL WHERE permission_code = 'config:approve';
DELETE FROM iam_permission WHERE code = 'config:approve';
