-- 000062 (up)：密钥去审批。
--
-- 背景：admin-console-api §7 第 2 项拍板取消密钥审批。
-- 变更：
--   1) 存量 pending_review / rejected 密钥转为 cancelled；
--   2) 未生效的轮换版本标为 destroyed，未生效授权标为吊销；
--   3) 清空 pending_action / pending_payload；
--   4) 删除 config:secret:approve 及其角色、模板、菜单引用。
-- 影响：未完成的密钥审批不再生效，须重新轮换或授权。
-- 回滚：见 down；cancelled 后的密钥不自动恢复原状态。

SET @now = UTC_TIMESTAMP(3);

UPDATE config_secret_version v
  INNER JOIN config_secret s ON s.id = v.secret_id
   SET v.status = 'destroyed',
       v.destroyed_at = @now
 WHERE s.pending_action = 'rotate'
   AND v.status = 'pending';

UPDATE config_secret_grant g
  INNER JOIN config_secret s ON s.id = g.secret_id
   SET g.revoked_at = @now
 WHERE s.pending_action = 'grant'
   AND g.permission = 'pending'
   AND g.revoked_at IS NULL;

UPDATE config_secret
   SET status = 'cancelled',
       pending_action = '',
       pending_payload = '',
       updated_at = @now
 WHERE status IN ('pending_review', 'rejected');

UPDATE config_secret
   SET pending_action = '',
       pending_payload = '',
       updated_at = @now
 WHERE pending_action <> '';

DELETE FROM iam_role_template_permission WHERE permission_code = 'config:secret:approve';
DELETE FROM iam_role_permission WHERE permission_code = 'config:secret:approve';
UPDATE iam_menu SET permission_code = NULL WHERE permission_code = 'config:secret:approve';
DELETE FROM iam_permission WHERE code = 'config:secret:approve';
