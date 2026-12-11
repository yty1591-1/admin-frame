-- 000064 (down): 回滚根账号标记与配置台准入权限。

DELETE FROM iam_role_permission WHERE permission_code = 'config:console:access';
DELETE FROM iam_permission WHERE code = 'config:console:access';

ALTER TABLE identity_account
    DROP INDEX uk_identity_account_root,
    DROP COLUMN is_root;
