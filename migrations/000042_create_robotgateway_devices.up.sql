-- 000042 (up): 注册 ros-gateway 设备身份及待下发验签公钥。
--
-- device 表只保存设备证书 DER 的 SHA-256 指纹，不保存设备私钥。
-- keyset 仅保存公开 JWKS，轮换新版本先预置；auth.keys 成功回执后再切为 active。

CREATE TABLE IF NOT EXISTS robot_gateway_device (
    id                       BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    robot_id                 VARCHAR(128) NOT NULL COMMENT '网关 robot_id，JWT audience 与设备证书绑定目标',
    tenant_id                VARCHAR(64)  NOT NULL COMMENT '所属租户，业务授权隔离边界',
    certificate_fingerprint CHAR(64)     NOT NULL COMMENT '设备证书 DER 编码 SHA-256 小写十六进制摘要',
    profile                  VARCHAR(64)  NOT NULL COMMENT '设备能力 profile 标识',
    status                   VARCHAR(16)  NOT NULL DEFAULT 'active' COMMENT '设备状态：active/disabled',
    created_at               DATETIME(3) NOT NULL COMMENT '创建时间 UTC',
    updated_at               DATETIME(3) NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_robot_gateway_device_robot (robot_id),
    UNIQUE KEY uk_robot_gateway_device_cert (certificate_fingerprint),
    KEY idx_robot_gateway_device_tenant (tenant_id, status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='ros-gateway 设备身份与租户归属注册表';

CREATE TABLE IF NOT EXISTS robot_gateway_keyset (
    id         BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    robot_id   VARCHAR(128) NOT NULL COMMENT '目标机器人标识',
    version    VARCHAR(64)  NOT NULL COMMENT '单机器人单调递增公钥集合版本',
    jwks       MEDIUMTEXT   NOT NULL COMMENT '只含公钥的 JWKS JSON',
    status     VARCHAR(16)  NOT NULL COMMENT 'provisioning/active/retired/revoked',
    created_at DATETIME(3) NOT NULL COMMENT '创建时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_robot_gateway_keyset_version (robot_id, version),
    KEY idx_robot_gateway_keyset_current (robot_id, status, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人网关 JWT 验签公钥版本，不得包含私钥材料';

CREATE TABLE IF NOT EXISTS robot_gateway_jti (
    robot_id   VARCHAR(128) NOT NULL COMMENT '目标机器人标识',
    jti        VARCHAR(128) NOT NULL COMMENT '一次性 token 标识',
    expires_at DATETIME(3) NOT NULL COMMENT '对应 token 失效时间',
    created_at DATETIME(3) NOT NULL COMMENT '首次使用时间 UTC',
    PRIMARY KEY (robot_id, jti),
    KEY idx_robot_gateway_jti_expiry (expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人访问令牌一次性使用记录，用于防重放';
