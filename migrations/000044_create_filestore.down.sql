-- 000044 (down): 回滚文件中心三张表。
--
-- 三张表为本域独占，无跨域外键，直接 DROP。
-- 顺序按依赖方向反序：先删除引用 file_id 的票据表，再删对象表，最后删用量表。
-- 本域对象存储中的正文不在此处理：回滚迁移只回滚库结构，
-- 桶内残留对象由运维按 docs/filestore.md §15「孤儿对象清理」核对后处理。

DROP TABLE IF EXISTS file_upload_ticket;
DROP TABLE IF EXISTS file_object;
DROP TABLE IF EXISTS file_tenant_usage;
