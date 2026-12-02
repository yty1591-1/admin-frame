-- 000049 (down): 回滚地图域核心资产表。
--
-- 五张表为本域独占、无跨域外键，按依赖方向反序直接 DROP：
-- 先解绑机器人，再删发布版本与套件，再删点云资产，最后删地图主记录。
-- 只删本迁移创建的表：不触碰 filestore 的 file_object / file_upload_ticket、
-- robot_gateway_device、iam_* 等既有资产。
-- 对象存储中的 .pcd 正文不在此处理：回滚迁移只回滚库结构，桶内残留对象
-- 由运维按 docs/design/filestore/filestore.md §15「孤儿对象清理」核对后处置。
-- 000050 的套件表须先于本迁移回滚（发布流水线按版本号倒序执行 down）。

DROP TABLE IF EXISTS map_robot_binding;
DROP TABLE IF EXISTS map_release;
DROP TABLE IF EXISTS map_bundle;
DROP TABLE IF EXISTS map_file;
DROP TABLE IF EXISTS map_map;
