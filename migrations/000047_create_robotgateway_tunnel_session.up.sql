-- 000047 (up): 隧道会话位置注册表（ADR-0023 / GA-12）。
--
-- 记录「设备当前连在哪个 pod」：平台调用是短连接 HTTP，经 Service 随机落副本，
-- 落错副本就调不到持有会话的进程。注册表只解决这一件事，不存会话内容。
--
-- 刻意不存 keys_ready / 能力位 / 订阅表：这些随会话消失，且 ADR-0021 决策 8
-- 禁止用数据库旁路会话状态（一旦旁路，内存与库分叉，设备只认内存状态）。
--
-- generation 是连接令牌（随机 63 位），不是自增代数：删除只需相等比较，
-- 自增需要在 ON DUPLICATE KEY UPDATE 后回读，且跨副本自增会撞号。
-- 过期记录不主动清理，读路径按 expires_at 判定，worker 的周期任务批量删除。

CREATE TABLE IF NOT EXISTS robot_gateway_tunnel_session (
    robot_id   VARCHAR(128) NOT NULL COMMENT '设备 SN',
    pod_name   VARCHAR(253) NOT NULL COMMENT 'StatefulSet pod 名，ordinal 稳定',
    pod_ip     VARCHAR(64)  NOT NULL DEFAULT '' COMMENT 'DNS 解析失败时的直连兜底，空表示未采集',
    generation BIGINT       NOT NULL COMMENT '连接令牌（随机 63 位），仅用于相等比较',
    expires_at DATETIME(3)  NOT NULL COMMENT '最近一次心跳续期后的过期时刻',
    updated_at DATETIME(3)  NOT NULL COMMENT '最后写入时刻',
    PRIMARY KEY (robot_id),
    KEY idx_robot_gateway_tunnel_session_expires (expires_at),
    KEY idx_robot_gateway_tunnel_session_pod (pod_name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='隧道会话位置注册表，每设备一行；过期记录由清理任务删除';
