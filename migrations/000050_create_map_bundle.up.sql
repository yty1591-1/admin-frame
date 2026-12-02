-- 000050 (up): 地图套件数据表（路网 / 目标点 / 禁行区 / 循环任务）。
--
-- 设计要点：
--   1. 四组数据不是附件，而是结构化几何，必须落关系表：路网拆为节点 +
--      边，目标点带位姿，禁行区带几何与生效时段，循环任务拆为定义 +
--      有序步骤。它们与点云共享 map_map.frame_id 坐标系，长度单位米、
--      yaw 单位弧度。
--   2. 一个地图可有多个 map_bundle。路网、目标点、禁行区和循环任务均归属
--      一个套件；稳定键仅在套件内唯一，跨引用仍使用 *_key，避免整图导入时
--      ID 全量重映射。点云仍属于地图并由其下所有套件共享。
--   3. 复杂几何与动作参数用 JSON 列（沿用 feature_flag.rules_json 先例），
--      不引入 MySQL GIS 类型：坐标用 DECIMAL 数值列便于索引与计算，
--      geometry_json 的闭合性、自交、顶点数上限由 domain 层纯函数校验。
--   4. 发布前引用闭合校验限定在同一套件：每条边两端节点存在、每个步骤的
--      goal_key 存在、禁行区 edge_keys_json 内的边键存在、任务至少一步且 seq
--      连续。校验结果写 map_bundle.validation_json，摘要写 map_release.bundle_digest。
--   5. 循环任务只建「定义 + 有序步骤」；执行实例与运行日志属于机器人执行域，
--      不并入配置表，避免高频写入污染主数据与发布快照。
--   6. 不建外键、全表雪花 ID、tenant_id 隔离、version 乐观锁、deleted_at
--      软删、DATETIME(3) UTC；每列 / 每个索引 / 表均有中文 COMMENT。
--   7. 禁行区全局配置与区域分开保存：即使 zones 为空，也要保留
--      keepout.json 的 enabled、revision、resolution 等配置语义；每个套件独立一份。

CREATE TABLE IF NOT EXISTS map_route_node (
    id         BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    bundle_id  BIGINT        NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）',
    tenant_id  VARCHAR(64)   NOT NULL COMMENT '归属租户；列表 / 更新 SQL 必带此条件',
    node_key   VARCHAR(64)   NOT NULL COMMENT '套件内节点稳定键，如 n_0001；跨表引用一律用此键',
    x          DECIMAL(12,4) NOT NULL COMMENT '节点 X（米），map_map.frame_id 坐标系',
    y          DECIMAL(12,4) NOT NULL COMMENT '节点 Y（米）',
    z          DECIMAL(12,4) NOT NULL DEFAULT 0.0000 COMMENT '节点 Z（米）；二维路网恒为 0',
    orientation_yaw DECIMAL(9,6) NOT NULL DEFAULT 0.000000 COMMENT '节点朝向（弧度）',
    node_type  VARCHAR(16)   NOT NULL DEFAULT 'waypoint' COMMENT '节点类型：waypoint=途经点 / junction=路口 / charger=充电桩 / dock=停靠点',
    label      VARCHAR(128)  NOT NULL DEFAULT '' COMMENT '节点展示名；空串=未命名',
    props_json JSON          NULL     COMMENT '节点附加属性（限速 / 停靠参数）；NULL=无附加属性',
    version    BIGINT        NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    deleted_at DATETIME(3)   NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_route_node_bundle_key (bundle_id, node_key)
        COMMENT '套件内节点键唯一；软删后仍占用，避免边引用错位',
    KEY idx_map_route_node_tenant_bundle (tenant_id, bundle_id, deleted_at)
        COMMENT '按租户与套件加载全部节点（导航图重建）'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='路网节点：地图坐标系下的可通行点';

CREATE TABLE IF NOT EXISTS map_route_edge (
    id            BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    bundle_id     BIGINT        NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）',
    tenant_id     VARCHAR(64)   NOT NULL COMMENT '归属租户',
    edge_key      VARCHAR(128)  NOT NULL COMMENT '套件内边稳定键，如 E1；禁行区与导入导出按此键引用',
    from_node_key VARCHAR(64)   NOT NULL COMMENT '起点节点键（map_route_node.node_key）',
    to_node_key   VARCHAR(64)   NOT NULL COMMENT '终点节点键（map_route_node.node_key）',
    direction     VARCHAR(16)   NOT NULL DEFAULT 'both' COMMENT '通行方向：both=双向 / forward=仅 from→to / backward=仅 to→from',
    length_m      DECIMAL(12,4) NOT NULL COMMENT '边长（米），由两端坐标计算并在应用层校验一致性',
    cost          DECIMAL(12,4) NOT NULL DEFAULT 0.0000 COMMENT '路径规划代价；0=按边长计算',
    max_speed     DECIMAL(9,4)  NOT NULL DEFAULT 0.0000 COMMENT '限速（米/秒）；0=不限速',
    enabled       TINYINT(1)    NOT NULL DEFAULT 1 COMMENT '是否可通行；0=临时封闭，禁行区校验同时读取本列',
    version       BIGINT        NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    deleted_at    DATETIME(3)   NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at    DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at    DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_route_edge_bundle_key (bundle_id, edge_key)
        COMMENT '套件内边键唯一，保证源 E1 等标识可往返导入导出',
    UNIQUE KEY uk_map_route_edge_bundle_pair (bundle_id, from_node_key, to_node_key, direction)
        COMMENT '同套件同向边唯一，防止重复导入放大路径搜索空间',
    KEY idx_map_route_edge_tenant_bundle (tenant_id, bundle_id, enabled)
        COMMENT '按租户与套件加载可通行边',
    KEY idx_map_route_edge_bundle_to (bundle_id, to_node_key)
        COMMENT '按套件与终点反查入边（图遍历与引用闭合校验）'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='路网边：有向可通行连接与规划代价';

CREATE TABLE IF NOT EXISTS map_goal (
    id          BIGINT        NOT NULL COMMENT '主键：雪花 ID',
    bundle_id   BIGINT        NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）',
    tenant_id   VARCHAR(64)   NOT NULL COMMENT '归属租户',
    goal_key    VARCHAR(64)   NOT NULL COMMENT '套件内目标点稳定键，如 g_0001；循环任务步骤按此键引用',
    name        VARCHAR(128)  NOT NULL COMMENT '目标点名称（业务可读）',
    description VARCHAR(255)  NOT NULL DEFAULT '' COMMENT '到达目标点时的播报/展示描述',
    x           DECIMAL(12,4) NOT NULL COMMENT '目标点 X（米）',
    y           DECIMAL(12,4) NOT NULL COMMENT '目标点 Y（米）',
    z           DECIMAL(12,4) NOT NULL DEFAULT 0.0000 COMMENT '目标点 Z（米）',
    yaw         DECIMAL(9,6)  NOT NULL COMMENT '到位航向角（弧度），源四元数在应用层转换',
    node_key    VARCHAR(64)   NOT NULL DEFAULT '' COMMENT '绑定的路网节点键；空串=独立目标点',
    goal_type   VARCHAR(16)   NOT NULL DEFAULT 'waypoint' COMMENT '目标点类型：waypoint=普通点 / charge=充电点 / station=工位 / load=装卸点',
    action_json JSON          NULL     COMMENT '到位动作参数（停留时长 / IO / 拍照）；NULL=仅导航到位',
    sort_order  INT           NOT NULL DEFAULT 0 COMMENT '源 location_order 顺序；0=未提供',
    keywords_json JSON        NULL     COMMENT '源 location_keywords 别名数组；NULL=未提供',
    version     BIGINT        NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    deleted_at  DATETIME(3)   NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at  DATETIME(3)   NOT NULL COMMENT '创建时间 UTC',
    updated_at  DATETIME(3)   NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_goal_bundle_key (bundle_id, goal_key)
        COMMENT '套件内目标点键唯一；软删后仍占用，防止任务步骤悬空',
    KEY idx_map_goal_tenant_bundle (tenant_id, bundle_id, goal_type)
        COMMENT '按租户、套件与类型列目标点'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='目标点：带位姿的可导航业务点，循环任务按 goal_key 引用';

CREATE TABLE IF NOT EXISTS map_restricted_area (
    id             BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    bundle_id      BIGINT       NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）',
    tenant_id      VARCHAR(64)  NOT NULL COMMENT '归属租户',
    area_key       VARCHAR(64)  NOT NULL COMMENT '套件内禁行区稳定键，如 r_0001',
    name           VARCHAR(128) NOT NULL COMMENT '禁行区名称',
    enabled        TINYINT(1)   NOT NULL DEFAULT 1 COMMENT '区域是否启用；0=保留但不下发',
    z_min          DECIMAL(12,4) NULL COMMENT '禁行高度下界（米）；NULL=不限制',
    z_max          DECIMAL(12,4) NULL COMMENT '禁行高度上界（米）；NULL=不限制',
    shape          VARCHAR(16)  NOT NULL DEFAULT 'polygon' COMMENT '几何形状：polygon=多边形 / rect=轴对齐矩形 / circle=圆形',
    geometry_json  JSON         NOT NULL COMMENT '顶点数组或圆心半径，坐标单位米、map_map.frame_id 坐标系；闭合与自交由 domain 层校验',
    edge_keys_json JSON         NULL     COMMENT '被本区约束的路网边键列表；NULL=按几何与边求交判定',
    effective_from DATETIME(3)  NULL     COMMENT '生效起始时间 UTC；NULL=长期生效',
    effective_to   DATETIME(3)  NULL     COMMENT '生效结束时间 UTC；NULL=长期生效',
    reason         VARCHAR(255) NOT NULL DEFAULT '' COMMENT '禁行原因（运营说明，不含个人信息）',
    version        BIGINT       NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    deleted_at     DATETIME(3)  NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at     DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    updated_at     DATETIME(3)  NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_restricted_area_bundle_key (bundle_id, area_key)
        COMMENT '套件内禁行区键唯一',
    KEY idx_map_restricted_area_tenant_bundle (tenant_id, bundle_id, effective_to)
        COMMENT '按租户与套件筛当前生效禁行区'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='禁行区：几何区域与生效时段，约束路网边或目标点可达性';

CREATE TABLE IF NOT EXISTS map_keepout_config (
    id              BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    bundle_id       BIGINT       NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）',
    tenant_id       VARCHAR(64)  NOT NULL COMMENT '归属租户',
    enabled         TINYINT(1)   NOT NULL DEFAULT 0 COMMENT '禁行区总开关；0=关闭',
    frame_id        VARCHAR(64)  NOT NULL COMMENT '禁行区坐标系标识，应与 map_map.frame_id 一致',
    resolution      DECIMAL(9,6) NOT NULL DEFAULT 0.100000 COMMENT '禁行栅格分辨率（米）',
    safety_margin   DECIMAL(9,6) NOT NULL DEFAULT 0.000000 COMMENT '安全边距（米）',
    vehicle_height  DECIMAL(9,6) NOT NULL DEFAULT 0.000000 COMMENT '车体高度（米）',
    max_points      INT          NOT NULL DEFAULT 3000 COMMENT '禁行区最大点数；协议范围 1-5000',
    checksum        CHAR(64)     NOT NULL DEFAULT '' COMMENT '源 keepout 校验和；空串=未提供',
    applied_at      DATETIME(3)  NULL COMMENT '源配置应用时间 UTC；NULL=未应用',
    version         BIGINT       NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    deleted_at      DATETIME(3)  NULL COMMENT '软删时间（UTC）；NULL=未删除',
    created_at      DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    updated_at      DATETIME(3)  NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_keepout_config_bundle (bundle_id) COMMENT '每个套件最多一份禁行区全局配置',
    KEY idx_map_keepout_config_tenant_bundle (tenant_id, bundle_id) COMMENT '按租户与套件读取禁行区全局配置'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='禁行区全局配置：开关、分辨率与车体参数';

CREATE TABLE IF NOT EXISTS map_loop_task (
    id           BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    bundle_id    BIGINT       NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）',
    tenant_id    VARCHAR(64)  NOT NULL COMMENT '归属租户',
    task_key     VARCHAR(64)  NOT NULL COMMENT '套件内任务稳定键，如 t_0001；下发按此键定位模板',
    name         VARCHAR(128) NOT NULL COMMENT '循环任务名称',
    loop_mode    VARCHAR(16)  NOT NULL DEFAULT 'infinite' COMMENT '循环模式：infinite=无限循环 / count=按次数 / window=按时段窗口',
    loop_count   INT          NOT NULL DEFAULT 0 COMMENT '循环次数；loop_mode=count 时须 >0，其余为 0',
    interval_sec INT          NOT NULL DEFAULT 0 COMMENT '两轮之间间隔（秒）；0=无间隔',
    window_start TIME(3)      NULL     COMMENT '每日允许启动时刻（UTC，日内时刻非时间戳）；NULL=不限',
    window_end   TIME(3)      NULL     COMMENT '每日允许结束时刻（UTC）；NULL=不限；跨日窗口由 domain 层判定',
    status       VARCHAR(16)  NOT NULL DEFAULT 'draft' COMMENT '状态：draft=草稿 / enabled=已启用 / disabled=已停用',
    version      BIGINT       NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    created_by   VARCHAR(64)  NOT NULL COMMENT '创建主体（操作者或系统标识）',
    deleted_at   DATETIME(3)  NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at   DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    updated_at   DATETIME(3)  NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_loop_task_bundle_key (bundle_id, task_key)
        COMMENT '套件内任务键唯一；下发按此键定位模板，软删后仍占用',
    KEY idx_map_loop_task_tenant_bundle (tenant_id, bundle_id, status)
        COMMENT '按租户、套件与状态列循环任务'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='循环任务定义：循环策略与时段窗口；不含执行实例与运行日志';

CREATE TABLE IF NOT EXISTS map_loop_task_step (
    id          BIGINT       NOT NULL COMMENT '主键：雪花 ID',
    bundle_id   BIGINT       NOT NULL COMMENT '所属地图套件 ID（map_bundle.id）；须与任务和目标点一致',
    tenant_id   VARCHAR(64)  NOT NULL COMMENT '归属租户',
    task_id     BIGINT       NOT NULL COMMENT '所属循环任务 ID（map_loop_task.id）',
    seq         INT          NOT NULL COMMENT '步骤序号，从 1 起单调递增；下发按此顺序执行',
    goal_key    VARCHAR(64)  NOT NULL COMMENT '目标点键（map_goal.goal_key）；发布前校验存在且未软删',
    dwell_sec   INT          NOT NULL DEFAULT 0 COMMENT '到位停留时长（秒）；0=不停留',
    action_json JSON         NULL     COMMENT '本步骤动作参数；NULL=沿用目标点 action_json',
    version     BIGINT       NOT NULL DEFAULT 1 COMMENT '乐观锁版本',
    deleted_at  DATETIME(3)  NULL     COMMENT '软删时间（UTC）；NULL=未删除',
    created_at  DATETIME(3)  NOT NULL COMMENT '创建时间 UTC',
    updated_at  DATETIME(3)  NOT NULL COMMENT '更新时间 UTC',
    PRIMARY KEY (id),
    UNIQUE KEY uk_map_loop_task_step_seq (task_id, seq)
        COMMENT '任务内步骤序号唯一，保证下发顺序确定；重排由 app 层在同一事务内整体替换本任务步骤',
    KEY idx_map_loop_task_step_tenant_bundle (tenant_id, bundle_id, task_id, seq)
        COMMENT '按租户、套件与任务加载有序步骤'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci
  COMMENT='循环任务有序步骤：按 seq 依次访问目标点';
