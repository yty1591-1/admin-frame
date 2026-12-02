-- 000049 (up): 地图域核心资产表（建图成果 / 点云文件 / 发布版本 / 机器人绑定）。
--
-- 设计要点：
--   1. 一次激光建图成果 = 一条 map_map + 多条 map_file。source 保存原始
--      *_all.pcd；full / overview 分别保存约 200 万 / 20 万点的 DMP1 降采样文件；
--      sparse 保留为旧类别兼容。派生文件的 source_file_id 指向原始 source 资产。
--   2. 点云正文只经 filestore 的两阶段直传落对象存储，业务表只持 file_id
--      （ULID，对外文件标识）；不复制 bucket / object_key（对象键）到本域，
--      避免与 file_object 形成第二真相。size_bytes / sha256 / 头字段是 complete
--      阶段回执的只读副本，用于列表展示与发布前完整性复核。
--   3. 地图主数据定义 frame_id（坐标系标识）与原点、分辨率、单位口径；
--      路网、目标点、禁行区的几何全部在此坐标系下解释：长度米、yaw 弧度。
--      DMP1 文件头的 frameId / unit 必须与地图一致；bounds 作为展示元数据留存。
--      列宽即 domain 层常量口径：map_id/file_id/release_id 32、tenant_id 64、
--      robot_id 128、状态 16、各类稳定键 64、名称 128。
--   4. 一个地图可有多个 map_bundle。点云资产属于地图并由套件共享；套件
--      各自维护草稿、校验结果与当前发布指针。发布版本是不可变快照，机器人
--      按 map_robot_binding.release_id 加载固定版本，不读「当前最新记录」；
--      source / full / overview 文件引用及摘要在 map_release 中固化；旧 sparse
--      兼容引用可空，后续重传不影响已发布版本。
--   5. 不建外键：map_file 跨 filestore 域、map_robot_binding 跨 robotgateway
--      域，且软删后仍需保留历史版本供回溯；引用闭合由 app 层事务校验。
--   6. 全表雪花 ID（禁止自增）、tenant_id 行级隔离、version 乐观锁、
--      deleted_at 软删、DATETIME(3) UTC；每列 / 每个索引 / 表均有中文 COMMENT，
--      状态机枚举直接写进列注释，白名单由 domain 包快照测试锁定。
--   7. 本迁移只建表。权限码、审计动作、菜单、OpenAPI 契约与配置键必须与
--      业务路由 / 页面同批交付：000043 与 000048 已确立先例——先种菜单会
--      产生点不开的死入口，先种权限会触发 IAM 覆盖门禁。
--   8. 本域不落 P1 / P2 个人信息：地图名称是场地业务命名，created_by /
--      published_by 只存操作者标识（与 feature_flag.created_by 同口径），
--      last_error 禁止写入凭证与签名 URL，故 data-inventory 无需新增 PII
--      条目；场地地图与路网属 P3 业务敏感，随租户生命周期处置。
--
-- 前置依赖（代码层，与本迁移同批交付）：
--   * filestore 的 Category 封闭枚举新增 pointcloud，并同步
--     config/defaults.go 与 configcenter/spec 的 allowed_categories 白名单；
--   * filestore/domain/policy.go 放行 .pcd、.bin 扩展名并登记对应 MIME 与文件格式校验；
--     PCD 头以文本 "# .PCD" 起始，DMP1 二进制头以 "DMP1" 起始；
--   * filestore.max_file_bytes 与 tenant_quota.storage.bytes 按原始点云与降采样文件
--     实测量级评估：超过 16 MiB 自动走分片，超过 1 GiB 须上调全局硬上限。
--   本迁移不修改已应用的 000044 表定义，避免破坏既有迁移的校验和。

CREATE TABLE IF NOT EXISTS map_map (
    id                 BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    map_id             VARCHAR(32)   NOT NULL COMMENT '对外地图标识（ULID），不可枚举；与 file_id 同级',
    tenant_id          VARCHAR(64)   NOT NULL COMMENT '归属租户；A 端平台级为 platform',
    name               VARCHAR(128)  NOT NULL COMMENT '地图名称（站点 / 楼层 / 区域的业务命名）',
    frame_id           VARCHAR(64)   NOT NULL COMMENT '点云与全部几何共享的坐标系标识，如 map',
    origin_x           DECIMAL(12,4) NOT NULL DEFAULT 0.0000 COMMENT '地图原点 X（米），与 frame_id 共同定义几何基准',
    origin_y           DECIMAL(12,4) NOT NULL DEFAULT 0.0000 COMMENT '地图原点 Y（米）',
    origin_yaw         DECIMAL(9,6)  NOT NULL DEFAULT 0.000000 COMMENT '地图原点航向角（弧度）',
    resolution         DECIMAL(9,6)  NOT NULL DEFAULT 0.050000 COMMENT '栅格分辨率（米/格）；仅用于展示换算，点云本体不栅格化',
    point_cloud_kind   VARCHAR(16)   NOT NULL DEFAULT 'pcd' COMMENT '点云格式：pcd（当前唯一取值）',
    status             VARCHAR(16)   NOT NULL DEFAULT 'draft' COMMENT '地图状态：draft=草稿 / active=使用中 / archived=已归档；发布状态按套件管理',
    version            BIGINT        NOT NULL DEFAULT 1 COMMENT '乐观锁版本；更新须 WHERE version=?',
    created_by         VARCHAR(64)   NOT NULL COMMENT '创建主体（操作者或系统标识）',
    deleted_at         DATETIME(3)   NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at         DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at         DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_map_map_id (map_id)
        COMMENT '对外地图标识全局唯一，避免可枚举 ID 暴露地图数量',
    UNIQUE KEY uk_map_map_tenant_name (tenant_id, name)
        COMMENT '租户内地图名称唯一；软删后仍占用，防止同名地图的历史版本被误引用',
    KEY idx_map_map_tenant_status (tenant_id, status, created_at)
        COMMENT '按租户 + 状态列地图（管理面列表与待发布筛选）'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='地图主记录：坐标系基准与共享点云资产';

CREATE TABLE IF NOT EXISTS map_bundle (
    id                 BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    tenant_id          VARCHAR(64)   NOT NULL COMMENT '归属租户；与所属地图一致',
    map_id             BIGINT        NOT NULL COMMENT '所属地图内部 ID（map_map.id）；同一地图可有多套件',
    bundle_key         VARCHAR(64)   NOT NULL COMMENT '地图内套件稳定键；导入默认套件可用 default',
    name               VARCHAR(128)  NOT NULL COMMENT '套件名称（业务可读）',
    status             VARCHAR(16)   NOT NULL DEFAULT 'draft' COMMENT '状态：draft=草稿 / validating=校验中 / published=已发布 / archived=已归档',
    current_release_id BIGINT        NULL COMMENT '本套件当前发布版本 ID（map_release.id）；未发布为 NULL',
    validation_json    JSON          NULL COMMENT '本套件最近一次校验结果；NULL=未校验',
    version            BIGINT        NOT NULL DEFAULT 1 COMMENT '乐观锁版本；发布或编辑更新时校验版本',
    created_by         VARCHAR(64)   NOT NULL COMMENT '创建主体（操作者或系统标识）',
    deleted_at         DATETIME(3)   NULL COMMENT '软删时间（UTC）；NULL=未删除',
    created_at         DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at         DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_bundle_key (map_id, bundle_key) COMMENT '地图内套件键唯一；软删后仍占用',
    KEY idx_map_bundle_tenant_map (tenant_id, map_id, deleted_at, id) COMMENT '按租户与地图列出套件'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='地图套件：共享所属地图点云，独立维护导航配置与发布版本';

CREATE TABLE IF NOT EXISTS map_file (
    id             BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    map_id         BIGINT        NOT NULL COMMENT '所属地图内部 ID（map_map.id）',
    tenant_id      VARCHAR(64)   NOT NULL COMMENT '归属租户；与 map_map.tenant_id 一致，列表 / 更新 SQL 必带此条件',
    kind           VARCHAR(16)   NOT NULL COMMENT '点云类别：source=原始 *_all.pcd / full=约 200 万点 DMP1 / overview=约 20 万点 DMP1 / sparse=旧类别兼容',
    file_id        VARCHAR(32)   NOT NULL COMMENT 'filestore 对外文件标识（ULID），指向 file_object.file_id，category=pointcloud',
    source_file_id VARCHAR(32)   NOT NULL DEFAULT '' COMMENT '派生来源 file_id；source 为空，full / overview / sparse 指向原始 source 资产',
    filename       VARCHAR(255)  NOT NULL COMMENT '消毒后的原始文件名，仅展示；source 文件名须以 _all.pcd 结尾',
    format         VARCHAR(16)   NOT NULL COMMENT '载荷格式：pcd=PCD 点云 / dmp1=DMP1 封装二进制点云',
    format_version SMALLINT UNSIGNED NULL COMMENT '封装格式版本；DMP1 取自头部 v，PCD 为 NULL',
    size_bytes     BIGINT        NOT NULL COMMENT 'complete 阶段 Stat 复核的字节数；与 file_object.size_bytes 对齐',
    sha256         CHAR(64)      NOT NULL COMMENT '内容摘要小写十六进制；与 file_object.sha256 对齐，发布前复核',
    point_count    BIGINT        NOT NULL DEFAULT 0 COMMENT '点云实际点数；0=未解析',
    source_point_count BIGINT    NULL     COMMENT '派生前原始点数；NULL=未提供，DMP1 头 sourcePoints 可填此列',
    pcd_fields     VARCHAR(128)  NULL     COMMENT 'PCD 头 FIELDS 原文，如 x y z intensity；DMP1 不适用时为 NULL',
    compression    VARCHAR(16)   NOT NULL DEFAULT '' COMMENT 'PCD DATA 编码：ascii / binary / binary_compressed；非 PCD 或未解析为空串',
    bounds_json    JSON          NULL     COMMENT '点云空间边界 JSON，如 DMP1 头 bounds.min / bounds.max；NULL=未提供',
    voxel_size     DECIMAL(9,4)  NULL     COMMENT '降采样体素边长（米）；未知或非体素降采样时为 NULL',
    status         VARCHAR(16)   NOT NULL DEFAULT 'active' COMMENT '状态：active=可用 / purged=对象存储正文已清理',
    version        BIGINT        NOT NULL DEFAULT 1 COMMENT '乐观锁版本；重传替换走 CAS',
    deleted_at     DATETIME(3)   NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at     DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at     DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_file_file_id (file_id)
        COMMENT '同一文件对象只归属一条点云资产，防止两套地图引用同一份正文',
    UNIQUE KEY uk_map_file_map_kind (map_id, kind)
        COMMENT '每张地图每类点云仅一条当前记录；重传走 UPDATE 替换 file_id，历史由发布版本与审计承担',
    KEY idx_map_file_tenant_map (tenant_id, map_id, kind)
        COMMENT '按租户与地图加载各类点云资产'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='点云文件资产：原始、降采样及兼容类别的 filestore 引用与格式元数据';

CREATE TABLE IF NOT EXISTS map_release (
    id             BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    map_id         BIGINT       NOT NULL COMMENT '所属地图内部 ID（冗余，用于租户范围校验）',
    bundle_id      BIGINT       NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）；发布后不可变',
    tenant_id      VARCHAR(64)  NOT NULL COMMENT '归属租户',
    release_no     INT          NOT NULL COMMENT '套件内单调递增版本号，从 1 起',
    release_id     VARCHAR(32)  NOT NULL COMMENT '对外发布版本标识（ULID），机器人下发时引用',
    source_file_id   VARCHAR(32) NOT NULL COMMENT '发布时锁定的原始 *_all.pcd file_id 快照',
    full_file_id     VARCHAR(32) NOT NULL COMMENT '发布时锁定的约 200 万点降采样 file_id 快照',
    overview_file_id VARCHAR(32) NOT NULL COMMENT '发布时锁定的约 20 万点概览 file_id 快照',
    sparse_file_id   VARCHAR(32) NULL COMMENT '旧 sparse 类别 file_id 快照；兼容发布时填写，新发布可为 NULL',
    source_sha256    CHAR(64)    NOT NULL COMMENT '发布时原始点云摘要快照',
    full_sha256      CHAR(64)    NOT NULL COMMENT '发布时约 200 万点降采样摘要快照',
    overview_sha256  CHAR(64)    NOT NULL COMMENT '发布时约 20 万点概览摘要快照',
    sparse_sha256    CHAR(64)    NULL COMMENT '旧 sparse 类别摘要快照；无 sparse 兼容资产时为 NULL',
    bundle_digest  CHAR(64)     NOT NULL COMMENT '四张套件表内容的有序摘要（SHA-256），校验发布快照未被改动',
    bundle_snapshot_json JSON    NOT NULL COMMENT '发布时固化的路网、目标点、禁行区、循环任务及全局配置快照；发布后不可变',
    status         VARCHAR(16)  NOT NULL DEFAULT 'published' COMMENT '状态：published=已发布 / archived=已归档',
    published_by   VARCHAR(64)  NOT NULL COMMENT '发布主体（操作者或系统标识）',
    published_at   DATETIME(3)  NOT NULL COMMENT '发布时间 UTC',
    version        BIGINT       NOT NULL DEFAULT 1 COMMENT '乐观锁版本；仅状态迁移使用，快照内容不可变',
    deleted_at     DATETIME(3)  NULL     COMMENT '软删时间（UTC）；NULL=未删除；误发布撤销用，归档走 status',
    created_at     DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    updated_at     DATETIME(3)  NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_release_id (release_id)
        COMMENT '对外发布版本标识全局唯一，可用于机器人侧幂等下发',
    UNIQUE KEY uk_map_release_bundle_no (bundle_id, release_no)
        COMMENT '套件内版本号单调不重复，不同套件独立编号',
    KEY idx_map_release_tenant_bundle (tenant_id, bundle_id, release_no)
        COMMENT '按租户与套件读取发布历史',
    KEY idx_map_release_tenant_status (tenant_id, status, published_at)
        COMMENT '按租户 + 状态列发布版本（归档与回溯）'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='地图发布版本：点云引用与套件摘要的只读快照，发布后内容不可变更';

CREATE TABLE IF NOT EXISTS map_robot_binding (
    id            BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    tenant_id     VARCHAR(64)  NOT NULL COMMENT '归属租户',
    robot_id      VARCHAR(128) NOT NULL COMMENT '机器人 SN，与 robot_gateway_device.robot_id 对应',
    map_id        BIGINT       NOT NULL COMMENT '当前装载的地图内部 ID',
    release_id    BIGINT       NOT NULL COMMENT '当前装载的发布版本 ID（map_release.id），不读最新记录',
    deploy_status VARCHAR(16)  NOT NULL DEFAULT 'pending' COMMENT '下发状态：pending=待下发 / deploying=下发中 / active=已生效 / failed=失败 / rolled_back=已回退',
    deployed_at   DATETIME(3)  NULL     COMMENT '最近一次下发成功时间 UTC；NULL=尚未生效',
    last_error    VARCHAR(255) NOT NULL DEFAULT '' COMMENT '最近一次下发失败原因（不含凭证与签名 URL）；成功时为空串',
    version       BIGINT       NOT NULL DEFAULT 1 COMMENT '乐观锁版本；并发切换版本时 CAS',
    deleted_at    DATETIME(3)  NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at    DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    updated_at    DATETIME(3)  NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_robot_binding_robot (tenant_id, robot_id)
        COMMENT '每台机器人同一时刻只绑定一个发布版本；重新绑定走 UPDATE 复用本行，软删后仍占用防止双绑定',
    KEY idx_map_robot_binding_tenant (tenant_id, deploy_status, updated_at)
        COMMENT '按租户 + 下发状态盘点装载情况',
    KEY idx_map_robot_binding_release (release_id)
        COMMENT '按发布版本反查已装载机器人，归档前判定影响面'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='机器人与地图发布版本绑定；切换版本只改 release_id，不打断在跑任务';
