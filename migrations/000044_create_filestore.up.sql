-- 000044 (up): 文件中心（filestore）三张表。
--
-- 只存元数据，正文在对象存储。三张表均带 tenant_id，租户是唯一隔离边界。
--
-- object_key 使用 CHARACTER SET ascii 是实测结论，不是风格选择：
--   * utf8mb4 下 VARCHAR(1024) 参与 (bucket, object_key) 唯一索引会直接
--     报 ERROR 1071（3072 字节上限），MySQL 8.0.46 实测失败；
--   * 退化为前缀索引 object_key(704) 虽能建表，但键格式为
--     {env}/{category}/{tenant}/{yyyy}/{mm}/{file_id}.{ext}，唯一性差异在
--     末尾的 ULID，前缀索引会把「前 704 字符相同的不同文件」判为重复
--     （实测 ERROR 1062），是正确性缺陷，不可接受；
--   * 键内容只含 a-z/0-9/-/_/./ 与 ULID，全为 ASCII，用 ascii 字符集
--     每字符 1 字节，1024 字符 = 1024 字节，加 bucket 的 256 字节余量充足，
--     且唯一性判定精确。
-- 若将来键允许非 ASCII（如引入原始文件名入键），必须先回到本注释评估索引方案。

CREATE TABLE IF NOT EXISTS file_object (
    id           BIGINT         NOT NULL COMMENT '主键：雪花 ID',
    file_id      VARCHAR(32)    NOT NULL COMMENT '对外文件标识（ULID），不可枚举',
    tenant_id    VARCHAR(64)    NOT NULL COMMENT '归属租户；A 端平台级为 platform',
    owner_id     VARCHAR(64)    NOT NULL COMMENT '上传主体标识',
    bucket       VARCHAR(64)    NOT NULL COMMENT '命名桶名或 default',
    object_key   VARCHAR(1024) CHARACTER SET ascii NOT NULL COMMENT '对象键（含租户前缀），仅内部使用；ASCII，见文件头说明',
    filename     VARCHAR(255)   NOT NULL COMMENT '消毒后的原始文件名，仅展示',
    content_type VARCHAR(128)   NOT NULL COMMENT '服务端判定后的 MIME',
    size_bytes   BIGINT         NOT NULL COMMENT '实际字节数（Stat 结果）',
    sha256       CHAR(64)       NOT NULL COMMENT '内容摘要小写十六进制',
    category     VARCHAR(32)    NOT NULL COMMENT 'avatar/attachment/contract/receipt/export',
    status       VARCHAR(16)    NOT NULL COMMENT 'pending/active/quarantined/rejected/deleted/purged/expired',
    ref_count    INT            NOT NULL DEFAULT 1 COMMENT '引用计数；M1 恒为 1',
    expires_at   DATETIME(3)    NULL     COMMENT '回收站 / 票据到期时间；active 为 NULL',
    deleted_at   DATETIME(3)    NULL     COMMENT '软删时间',
    created_at   DATETIME(3)    NOT NULL COMMENT '创建时间 UTC',
    updated_at   DATETIME(3)    NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_file_object_file_id (file_id),
    UNIQUE KEY uk_file_object_key (bucket, object_key),
    KEY idx_file_object_tenant (tenant_id, category, status, created_at),
    KEY idx_file_object_owner (tenant_id, owner_id, created_at),
    KEY idx_file_object_sweep (status, expires_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='文件对象元数据（不含正文）';

CREATE TABLE IF NOT EXISTS file_upload_ticket (
    id            BIGINT         NOT NULL COMMENT '主键：雪花 ID',
    ticket_id     VARCHAR(32)    NOT NULL COMMENT '票据标识（ULID）',
    file_id       VARCHAR(32)    NOT NULL COMMENT '预生成对象标识；complete 写入 file_object.file_id',
    tenant_id     VARCHAR(64)    NOT NULL COMMENT '归属租户',
    owner_id      VARCHAR(64)    NOT NULL COMMENT '上传主体标识',
    bucket        VARCHAR(64)    NOT NULL COMMENT '命名桶名或 default',
    object_key    VARCHAR(1024) CHARACTER SET ascii NOT NULL COMMENT '待写入对象键；ASCII，见文件头说明',
    filename      VARCHAR(255)   NOT NULL COMMENT '消毒后文件名',
    content_type  VARCHAR(128)   NOT NULL COMMENT '声明的 MIME',
    category      VARCHAR(32)    NOT NULL COMMENT 'avatar/attachment/contract/receipt/export',
    declared_size BIGINT         NOT NULL COMMENT '客户端声明大小，配额预占依据',
    mode          VARCHAR(16)    NOT NULL DEFAULT 'single' COMMENT 'single/multipart',
    upload_id     VARCHAR(256)   NULL     COMMENT '仅 multipart：分片会话 ID',
    part_count    INT            NULL     COMMENT '仅 multipart：预分配分片数',
    status        VARCHAR(16)    NOT NULL COMMENT 'pending/completed/expired/aborted',
    expires_at    DATETIME(3)    NOT NULL COMMENT '票据过期时间',
    created_at    DATETIME(3)    NOT NULL COMMENT '创建时间 UTC',
    updated_at    DATETIME(3)    NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_file_ticket_id (ticket_id),
    KEY idx_file_ticket_file_id (file_id),
    KEY idx_file_ticket_sweep (status, expires_at),
    KEY idx_file_ticket_multipart (status, mode, expires_at),
    KEY idx_file_ticket_tenant (tenant_id, created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='直传票据，短生命周期，由 sweep 清理';

CREATE TABLE IF NOT EXISTS file_tenant_usage (
    tenant_id  VARCHAR(64) NOT NULL COMMENT '租户标识',
    used_bytes BIGINT      NOT NULL DEFAULT 0 COMMENT '已占用字节（预占 + 实际，可为 0）',
    file_count BIGINT      NOT NULL DEFAULT 0 COMMENT '对象计数，仅用于报表',
    updated_at DATETIME(3) NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (tenant_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='租户存储用量；上限在 tenant_quota，本表只记用量';
