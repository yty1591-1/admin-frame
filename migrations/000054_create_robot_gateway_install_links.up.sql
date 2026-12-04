-- 000054 (up): 设备安装链接 + 证书指纹改为可延后绑定。
--
-- 目标态：注册不绑证；机端凭一次性 install token 兑换后写入指纹，
-- 方可正式 mTLS 登录（platform-api-surfaces §2.1.3）。

ALTER TABLE robot_gateway_device
    MODIFY COLUMN certificate_fingerprint CHAR(64) NULL
        COMMENT '设备证书 DER SHA-256 小写十六进制；NULL 表示尚未 redeem 绑证';

CREATE TABLE IF NOT EXISTS robot_gateway_install_link (
    id          BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    robot_id    VARCHAR(128) NOT NULL COMMENT '绑定目标设备 SN',
    token_hash  CHAR(64)     NOT NULL COMMENT '安装 token 的 SHA-256 小写十六进制',
    expires_at  DATETIME(3)  NOT NULL COMMENT '过期时间 UTC',
    redeemed_at DATETIME(3)  NULL COMMENT '兑换时间；非空表示已作废',
    created_at  DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_robot_gateway_install_token (token_hash),
    KEY idx_robot_gateway_install_robot (robot_id, expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人一次性安装链接；只存 token 哈希，不存明文';
