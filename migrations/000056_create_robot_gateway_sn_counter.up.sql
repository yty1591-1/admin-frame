-- 000056 (up): 型号段 × ISO 年周流水计数器，支撑 sn-provisioning 发号。

CREATE TABLE IF NOT EXISTS robot_gateway_sn_counter (
    model_code  CHAR(3)        NOT NULL COMMENT '型号段，如 R31',
    year_week   CHAR(4)        NOT NULL COMMENT 'ISO 年周 YYWW',
    last_serial INT UNSIGNED   NOT NULL COMMENT '已分配的最大流水号（1..99999）',
    updated_at  DATETIME(3)    NOT NULL COMMENT '最近分配时间 UTC',
    PRIMARY KEY (model_code, year_week)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人 SN 流水计数；与 robot_gateway_device.robot_id 唯一约束共同防撞号';
