-- 000066 (down)：config_item_version.value_json → value_text。
--
-- 标量（STRING/NUMBER/INTEGER/BOOLEAN/…）用 JSON_UNQUOTE 还原为迁移前文本；
-- 复合（OBJECT/ARRAY）写回 compact JSON 文本（CAST AS CHAR）。
-- 回滚后须同步回退读写 value_text 的二进制。

ALTER TABLE config_item_version
    ADD COLUMN value_text MEDIUMTEXT NULL
        COMMENT '非密钥配置值（原文）；sensitive=1 的值禁止写入本列，必须走 config_secret'
        AFTER version;

UPDATE config_item_version
SET value_text = CASE
    WHEN JSON_TYPE(value_json) IN ('OBJECT', 'ARRAY') THEN CAST(value_json AS CHAR CHARACTER SET utf8mb4)
    ELSE JSON_UNQUOTE(value_json)
END;

ALTER TABLE config_item_version
    MODIFY COLUMN value_text MEDIUMTEXT NOT NULL
        COMMENT '非密钥配置值（原文）；sensitive=1 的值禁止写入本列，必须走 config_secret',
    MODIFY COLUMN value_hash CHAR(64) NOT NULL
        COMMENT '值摘要：SHA-256(value_text) 小写十六进制；发布快照与客户端校验一致性';

ALTER TABLE config_item_version
    DROP COLUMN value_json;
