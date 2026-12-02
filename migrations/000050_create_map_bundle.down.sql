-- 000050 (down): 回滚地图套件数据表。
--
-- 七张表为本域独占、无跨域外键，按依赖方向反序直接 DROP：
-- 先删引用其它键的步骤表，再删任务 / 禁行区 / 目标点，最后删边与节点。
-- 本迁移先于 000049 回滚（发布流水线按版本号倒序执行 down），因此回滚
-- 顺序完整：套件数据 → 机器人绑定 / 发布版本 / 套件元数据 → 点云资产 → 地图主记录。
-- 只删本迁移创建的表；对象存储中的点云正文不在回滚范围内。

DROP TABLE IF EXISTS map_loop_task_step;
DROP TABLE IF EXISTS map_loop_task;
DROP TABLE IF EXISTS map_keepout_config;
DROP TABLE IF EXISTS map_restricted_area;
DROP TABLE IF EXISTS map_goal;
DROP TABLE IF EXISTS map_route_edge;
DROP TABLE IF EXISTS map_route_node;
