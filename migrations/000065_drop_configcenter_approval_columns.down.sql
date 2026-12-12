-- 000065 (down)：恢复审批遗留列与空审批表结构（不恢复历史审批数据）。

ALTER TABLE config_release
  ADD COLUMN submitted_by VARCHAR(64) NULL COMMENT '提交送审主体；遗留列，业务不再使用' AFTER created_by,
  ADD COLUMN approved_by VARCHAR(64) NULL COMMENT '审批通过主体；遗留列，业务不再使用' AFTER submitted_by,
  ADD COLUMN approved_at DATETIME(3) NULL COMMENT '审批通过时间；遗留列，业务不再使用' AFTER approved_by;

ALTER TABLE config_secret
  ADD COLUMN submitted_by VARCHAR(64) NOT NULL DEFAULT '' COMMENT '遗留列，业务不再使用' AFTER dual_version,
  ADD COLUMN pending_action VARCHAR(32) NOT NULL DEFAULT '' COMMENT '遗留列，业务不再使用' AFTER submitted_by,
  ADD COLUMN pending_payload VARCHAR(512) NOT NULL DEFAULT '' COMMENT '遗留列，业务不再使用' AFTER pending_action;

CREATE TABLE IF NOT EXISTS config_release_review (
    id         BIGINT       NOT NULL,
    release_id BIGINT       NOT NULL,
    reviewer   VARCHAR(64)  NOT NULL,
    decision   VARCHAR(16)  NOT NULL COMMENT 'approved/rejected',
    comment    VARCHAR(512) NOT NULL DEFAULT '',
    created_at DATETIME(3)  NOT NULL,
    PRIMARY KEY (id),
    KEY idx_config_review_release (release_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='遗留审批表；业务不再写入';

CREATE TABLE IF NOT EXISTS config_secret_review (
    id         BIGINT       NOT NULL,
    secret_id  BIGINT       NOT NULL,
    action     VARCHAR(16)  NOT NULL COMMENT 'create/rotate/revoke/grant/activate',
    reviewer   VARCHAR(64)  NOT NULL,
    decision   VARCHAR(16)  NOT NULL COMMENT 'approved/rejected',
    comment    VARCHAR(512) NOT NULL DEFAULT '',
    created_at DATETIME(3)  NOT NULL,
    PRIMARY KEY (id),
    KEY idx_config_secret_review (secret_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='遗留密钥审批表；业务不再写入';
