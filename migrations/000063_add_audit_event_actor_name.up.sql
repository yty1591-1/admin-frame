-- 审计事件增加展示名快照。只记账号昵称，不记登录主体、邮箱或手机号。
-- 历史行保持 NULL，查询侧回退 actor_id。

ALTER TABLE audit_event
    ADD COLUMN actor_name VARCHAR(64) NULL
        COMMENT '操作者展示名快照；NULL=未设置，查询回退 actor_id' AFTER actor_id,
    ADD KEY idx_audit_actor_name (actor_name, occurred_at)
        COMMENT '按展示名 + 时间检索';
