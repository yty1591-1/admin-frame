-- 000067 (down)：将 rate/sample 键从 number 恢复为 string（JSON 字符串字面量）。

UPDATE config_item_version AS v
INNER JOIN config_item AS i ON i.id = v.item_id
SET v.value_json = CAST(JSON_QUOTE(CAST(v.value_json AS CHAR)) AS JSON)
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
  AND JSON_TYPE(v.value_json) IN ('INTEGER', 'DOUBLE', 'DECIMAL');

UPDATE config_item
SET value_type = 'string',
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
