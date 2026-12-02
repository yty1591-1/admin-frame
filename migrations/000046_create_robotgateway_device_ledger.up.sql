-- 000046 (up): 设备版本台账（GA-10）。
--
-- 只保存每台设备「最近一次上报」的版本矩阵，用于灰度决策与跨重启追溯：
-- 设备每次登录上报 tunnel_hello 时覆盖写入，不保留历史（历史由日志承担）。
-- 不建外键：台账是观测数据，设备停用后仍保留最后状态供排障；删除设备时
-- 由管理面决定是否清理，避免级联删除抹掉审计线索。

CREATE TABLE IF NOT EXISTS robot_gateway_device_ledger (
    robot_id         VARCHAR(128) NOT NULL COMMENT '设备 SN，与 robot_gateway_device.robot_id 对应',
    firmware_version VARCHAR(64)  NOT NULL DEFAULT '' COMMENT '网关固件版本上报原文，未上报为空串',
    firmware_known   TINYINT(1)   NOT NULL DEFAULT 0 COMMENT '版本是否可解析为三段式，不参与鉴权判定',
    ros_profile      VARCHAR(64)  NOT NULL DEFAULT '' COMMENT 'spike / rk3588，未上报为空串',
    profile_known    TINYINT(1)   NOT NULL DEFAULT 0 COMMENT 'profile 是否属于已知集合',
    ros_distro       VARCHAR(32)  NOT NULL DEFAULT '' COMMENT 'humble / jazzy，未编译 ROS 后端时为空',
    distro_known     TINYINT(1)   NOT NULL DEFAULT 0 COMMENT '发行版是否属于已知集合',
    issues           TEXT         NULL COMMENT '契约偏差清单，分号分隔；NULL 表示无偏差',
    observed_at      DATETIME(3)  NOT NULL COMMENT '最近一次上报时间 UTC',
    PRIMARY KEY (robot_id),
    KEY idx_robot_gateway_ledger_profile (ros_profile, firmware_version),
    KEY idx_robot_gateway_ledger_observed (observed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人网关固件版本台账，每设备仅保留最新一次上报';
