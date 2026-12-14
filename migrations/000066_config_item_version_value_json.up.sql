-- 000066 (up)：config_item_version.value_text → value_json（原生 JSON 值模型）。
--
-- CONTRACT: 代码路径已改读写 value_json（persistence/DTO 不再依赖 value_text）；
-- 须与读写 value_json 的 config-api 同窗口上线后再删列。
-- 背景：配置值改为 typed JSON 存储；string/duration 存 JSON 字符串，
--       int/number 存 JSON 数字，bool 存 JSON 布尔，json 存解析后的文档。
-- 变更：
--   1) 扩展 value_json（可空），按 config_item.value_type 转写存量；
--   2) 非法 bool（非 true/false）或非法 json/数字文本使转写失败或留下 NULL，
--      随后 MODIFY NOT NULL 使迁移整体失败回滚；
--   3) 收紧 NOT NULL 后删除 value_text。
-- 影响：部署前必须执行。
-- 回滚：见 down（标量去引号，复合写回 compact JSON 文本）。

ALTER TABLE config_item_version
    ADD COLUMN value_json JSON NULL
        COMMENT '非密钥配置值（JSON 文档）；sensitive=1 的值禁止写入本列，必须走 config_secret'
        AFTER version;

-- 按配置键 value_type 转写；未知类型或非法 bool 保持 NULL，由后续 NOT NULL 门禁拦截。
UPDATE config_item_version AS v
INNER JOIN config_item AS i ON i.id = v.item_id
SET v.value_json = CASE i.value_type
    WHEN 'string' THEN CAST(JSON_QUOTE(v.value_text) AS JSON)
    WHEN 'duration' THEN CAST(JSON_QUOTE(v.value_text) AS JSON)
    WHEN 'json' THEN CAST(v.value_text AS JSON)
    WHEN 'int' THEN CAST(v.value_text AS JSON)
    WHEN 'number' THEN CAST(v.value_text AS JSON)
    WHEN 'bool' THEN
        CASE
            WHEN v.value_text IN ('true', 'false') THEN CAST(v.value_text AS JSON)
            ELSE NULL
        END
    ELSE NULL
END;

ALTER TABLE config_item_version
    MODIFY COLUMN value_json JSON NOT NULL
        COMMENT '非密钥配置值（JSON 文档）；sensitive=1 的值禁止写入本列，必须走 config_secret',
    MODIFY COLUMN value_hash CHAR(64) NOT NULL
        COMMENT '值摘要：SHA-256(canonical value_json) 小写十六进制；发布快照与客户端校验一致性';

ALTER TABLE config_item_version
    DROP COLUMN value_text;
