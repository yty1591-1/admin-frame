-- 000065 (up)：删除配置中心审批遗留列与审批表。
--
-- 背景：admin-console-api §7 去审批后，domain 已不再承载送审/审批字段；
--       列与 review 表仅残留，徒增读写噪声。
-- 变更：
--   1) 删除 config_release.submitted_by / approved_by / approved_at；
--   2) 删除 config_secret.submitted_by / pending_action / pending_payload；
--   3) 删除空载审批表 config_release_review / config_secret_review。
-- 影响：无运行时字段依赖；须先部署不再读写这些列的代码再执行本迁移。
-- 回滚：见 down（仅恢复空列/空表结构，不恢复历史审批数据）。

DROP TABLE IF EXISTS config_release_review;
DROP TABLE IF EXISTS config_secret_review;

ALTER TABLE config_release
  DROP COLUMN submitted_by,
  DROP COLUMN approved_by,
  DROP COLUMN approved_at;

ALTER TABLE config_secret
  DROP COLUMN submitted_by,
  DROP COLUMN pending_action,
  DROP COLUMN pending_payload;
