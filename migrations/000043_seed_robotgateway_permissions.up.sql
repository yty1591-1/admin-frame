-- 000043 (up): 机器人网关（ros-gateway）权限点种子。
--
-- 两类权限点，端别刻意不同：
--   1. 17 条 scope 授权码（channel=biz）：机器人由商户操作员实际操作，
--      平台侧不应默认持有；B 端主体授予后才可能拿到对应 token scope。
--   2. 4 条设备 / 公钥治理码（channel=admin）：属于平台运维职责。
--
-- 只把 admin 侧治理码授予已存在的 system_admin；scope 授权码不自动授予任何
-- 角色，避免「上线即放行」——需求文档明确禁止以默认角色代替 token scope 授权。
-- 权限逐项授予、不写通配符（iam.security.allow_wildcard=false）。
-- 不种菜单：机器人管理页尚未交付，先种菜单会产生点不开的死入口。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('robot:state:read', '读取机器人状态', 'biz', 0, 425, 'active', @now, @now),
    ('robot:state:subscribe', '订阅机器人状态', 'biz', 0, 435, 'active', @now, @now),
    ('robot:motion:acquire', '申领机器人运动租约', 'biz', 0, 445, 'active', @now, @now),
    ('robot:motion:command', '下发机器人运动指令', 'biz', 0, 455, 'active', @now, @now),
    ('robot:motion:speed', '调整机器人速度档位', 'biz', 0, 465, 'active', @now, @now),
    ('robot:control:mode', '切换机器人控制模式', 'biz', 0, 475, 'active', @now, @now),
    ('robot:network:cellular', '配置机器人蜂窝网络', 'biz', 0, 485, 'active', @now, @now),
    ('robot:network:wifi', '配置机器人 Wi-Fi', 'biz', 0, 495, 'active', @now, @now),
    ('robot:auth:revoke', '吊销机器人侧凭证', 'biz', 0, 505, 'active', @now, @now),
    ('robot:body:connect', '连接机器人机体通道', 'biz', 0, 515, 'active', @now, @now),
    ('robot:body:stand', '机器人起身', 'biz', 0, 525, 'active', @now, @now),
    ('robot:body:lie', '机器人卧倒', 'biz', 0, 535, 'active', @now, @now),
    ('robot:body:skill', '机器人特技动作', 'biz', 0, 545, 'active', @now, @now),
    ('robot:navigation:mission', '机器人导航任务', 'biz', 0, 555, 'active', @now, @now),
    ('robot:navigation:charge', '机器人充电控制', 'biz', 0, 565, 'active', @now, @now),
    ('robot:voice:control', '机器人语音控制', 'biz', 0, 575, 'active', @now, @now),
    ('robot:hmi:alarm', '机器人告警控制', 'biz', 0, 585, 'active', @now, @now),
    ('robot:device:read', '查看机器人网关设备', 'admin', 0, 595, 'active', @now, @now),
    ('robot:device:write', '管理机器人网关设备', 'admin', 0, 605, 'active', @now, @now),
    ('robot:keys:read', '查看机器人验签公钥', 'admin', 0, 615, 'active', @now, @now),
    ('robot:keys:write', '管理机器人验签公钥', 'admin', 0, 625, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;

-- 只把平台侧治理码授予已存在的 system_admin（000005 建立）。
-- scope 授权码一律不自动授予：需求文档 §2 禁止用默认角色代替 token scope 授权。
SET @role_id := (SELECT id FROM iam_role
                 WHERE channel = 'admin' AND merchant_id = '' AND code = 'system_admin' LIMIT 1);

INSERT INTO iam_role_permission (role_id, permission_code, granted_by, created_at)
SELECT @role_id, p.code, 'migration-robotgateway-domain', @now
FROM iam_permission p
WHERE p.code IN (
        'robot:device:read',
        'robot:device:write',
        'robot:keys:read',
        'robot:keys:write'
    )
  AND @role_id IS NOT NULL
ON DUPLICATE KEY UPDATE granted_by = VALUES(granted_by);
