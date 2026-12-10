-- 000063 (down)：去掉展示名快照列。已写入的昵称不回迁。

ALTER TABLE audit_event DROP INDEX idx_audit_actor_name;
ALTER TABLE audit_event DROP COLUMN actor_name;
