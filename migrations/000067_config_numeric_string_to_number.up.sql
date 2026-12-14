-- 000067 (up)：将声明为数字语义、却以 JSON 字符串落库的 rate/sample 键转为 number。
--
-- 背景：原生 JSON BindValues 要求 float64 对应 JSON number；000066 对 string 类型
--       使用 JSON_QUOTE，导致 tracing.sample_ratio / *.rps 等键绑定失败。
-- 变更：更新 value_type=number，并把可解析的数字字符串 value_json 转为 JSON 数字。
-- 影响：须与声明侧 ValueTypeNumber 同窗口；value_hash 由快照组装按 ValueJSON 重算。
-- 回滚：见 down。

UPDATE config_item
SET value_type = 'number',
    updated_at = UTC_TIMESTAMP(3)
WHERE `key` IN (
    'tracing.sample_ratio',
    'rate_limit.rps',
    'identity.login_rate_limit.rps',
    'identity.login_rate_limit.ip_rps',
    'identity.refresh_rate_limit.rps',
    'identity.refresh_rate_limit.ip_rps',
    'identity.oauth.rate_limit.rps',
    'identity.oauth.rate_limit.ip_rps',
    'identity.saml.rate_limit.rps',
    'identity.saml.rate_limit.ip_rps',
    'identity.m2m.rate_limit.rps',
    'identity.m2m.rate_limit.ip_rps',
    'identity.scim.rate_limit.rps',
    'identity.scim.rate_limit.ip_rps'
);

UPDATE config_item_version AS v
INNER JOIN config_item AS i ON i.id = v.item_id
SET v.value_json = CAST(JSON_UNQUOTE(v.value_json) AS JSON)
WHERE i.`key` IN (
    'tracing.sample_ratio',
    'rate_limit.rps',
    'identity.login_rate_limit.rps',
    'identity.login_rate_limit.ip_rps',
    'identity.refresh_rate_limit.rps',
    'identity.refresh_rate_limit.ip_rps',
    'identity.oauth.rate_limit.rps',
    'identity.oauth.rate_limit.ip_rps',
    'identity.saml.rate_limit.rps',
    'identity.saml.rate_limit.ip_rps',
    'identity.m2m.rate_limit.rps',
    'identity.m2m.rate_limit.ip_rps',
    'identity.scim.rate_limit.rps',
    'identity.scim.rate_limit.ip_rps'
)
  AND JSON_TYPE(v.value_json) = 'STRING'
  AND JSON_UNQUOTE(v.value_json) REGEXP '^[0-9]+(\\.[0-9]+)?$';
