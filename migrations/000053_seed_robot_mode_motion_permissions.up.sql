-- 000053 (up): 登记独立机体模式 scope 授权码与 A 端运动流权限。
--
-- body.general_mode / body.stair_enter 与 body.stand 分离；
-- robot:control:motion 用于 A 端 control/stream，默认不授予任何角色。

SET @now = UTC_TIMESTAMP(3);

INSERT INTO iam_permission
    (code, name, channel, data_bearing, sort, status, created_at, updated_at)
VALUES
    ('robot:body:general_mode', '机器人平地模式', 'biz', 0, 548, 'active', @now, @now),
    ('robot:body:stair_enter', '机器人楼梯模式', 'biz', 0, 549, 'active', @now, @now),
    ('robot:control:motion', '机器人运动租约与速度流', 'admin', 0, 705, 'active', @now, @now)
ON DUPLICATE KEY UPDATE
    name = VALUES(name),
    channel = VALUES(channel),
    sort = VALUES(sort),
    status = 'active',
    updated_at = @now;
