-- 000055 (up): 登记已签发的机器人访问令牌 jti，供 Biz 吊销与网关防重放对齐。

CREATE TABLE IF NOT EXISTS robot_gateway_issued_token (
    jti        VARCHAR(128) NOT NULL COMMENT 'JWT ID，签发时写入',
    robot_id   VARCHAR(128) NOT NULL COMMENT '目标机器人标识',
    tenant_id  VARCHAR(64)  NOT NULL COMMENT '签发时的租户',
    subject    VARCHAR(128) NOT NULL COMMENT '签发主体（用户 ID）',
    expires_at DATETIME(3)  NOT NULL COMMENT 'token 过期时间 UTC',
    revoked_at DATETIME(3)  NULL COMMENT '吊销时间；非空表示已吊销',
    created_at DATETIME(3)  NOT NULL COMMENT '签发登记时间 UTC',
    PRIMARY KEY (jti),
    KEY idx_robot_gateway_issued_token_robot (robot_id, expires_at),
    KEY idx_robot_gateway_issued_token_tenant (tenant_id, created_at),
    KEY idx_robot_gateway_issued_token_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人访问令牌签发台账；吊销时同步写入 robot_gateway_jti';
