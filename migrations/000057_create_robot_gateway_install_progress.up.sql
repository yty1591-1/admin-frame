-- 000057 (up): 安装引导进度回传（IB-05）。
--
-- 只存 robot_id / link_id / 阶段，不存安装 token 原文。

CREATE TABLE IF NOT EXISTS robot_gateway_install_progress (
    id          BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    robot_id    VARCHAR(128) NOT NULL COMMENT '目标设备 SN',
    link_id     BIGINT       NOT NULL COMMENT '关联 install_link.id',
    stage       VARCHAR(32)  NOT NULL COMMENT 'preflight|probe|fetch|write|reach|redeem|failed',
    status      VARCHAR(16)  NOT NULL COMMENT 'started|succeeded|failed',
    detail      VARCHAR(512) NULL COMMENT '短文本；禁止密钥/token',
    reported_at DATETIME(3)  NOT NULL COMMENT '机端上报时间 UTC',
    created_at  DATETIME(3)  NOT NULL COMMENT '入库时间 UTC',
    PRIMARY KEY (id),
    KEY idx_robot_gateway_install_progress_robot (robot_id, reported_at),
    KEY idx_robot_gateway_install_progress_link (link_id, reported_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人安装引导进度；审计与查询用，不含 token 明文';
