-- 000047 (down): 移除隧道会话位置注册表。
--
-- 表里只有「设备连在哪个 pod」的运行态位置信息，可随时重建（设备重连即写入），
-- 因此回滚不需要数据迁移。
DROP TABLE IF EXISTS robot_gateway_tunnel_session;
