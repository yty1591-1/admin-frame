-- 000042 (down): 移除 ros-gateway 设备与公钥登记表。
DROP TABLE IF EXISTS robot_gateway_jti;
DROP TABLE IF EXISTS robot_gateway_keyset;
DROP TABLE IF EXISTS robot_gateway_device;
