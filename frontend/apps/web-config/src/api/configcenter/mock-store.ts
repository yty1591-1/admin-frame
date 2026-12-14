/**
 * 配置中心内存 mock：键与命名空间参考 internal/configcenter/spec。
 * 仅用于 web-config 本地演示，不持久化。
 */

import type {
  ConfigAuditRecord,
  ConfigDeclaredKey,
  ConfigEnv,
  ConfigItem,
  ConfigItemVersion,
  ConfigOverviewStats,
  ConfigRelease,
  ConfigSecret,
  ConfigSecretAccess,
  ConfigSecretGrant,
  ConfigSecretVersion,
} from './types';

function nowOffset(minutes: number) {
  return new Date(Date.now() - minutes * 60_000).toISOString();
}

function hash(value: string) {
  let h = 0;
  for (let i = 0; i < value.length; i += 1) {
    h = (h * 31 + (value.codePointAt(i) ?? 0)) >>> 0;
  }
  return h.toString(16).padStart(8, '0');
}

/** 对任意 JSON 值做稳定字符串化后再哈希；字符串仍按原文哈希以兼容旧标量 mock。 */
function hashValue(value: unknown) {
  if (typeof value === 'string') return hash(value);
  return hash(JSON.stringify(value ?? null));
}

const MOCK_NAMESPACES = [
  { namespace: 'audit', title: '审计' },
  { namespace: 'filestore', title: '文件中心' },
  { namespace: 'iam', title: '权限与审批' },
  { namespace: 'identity', title: '身份与登录' },
  { namespace: 'notification', title: '通知通道' },
  { namespace: 'platform', title: '平台与基础设施' },
  { namespace: 'robotgateway', title: '机器人接入' },
  { namespace: 'tenant', title: '租户' },
] as const;

export const declaredKeys: ConfigDeclaredKey[] = [
  {
    default: '30s',
    deprecated: false,
    description: '单请求 context deadline',
    group: 'http',
    hot_whitelist: false,
    key: 'http.timeout',
    owner: 'team-platform',
    reload_mode: 'startup',
    required: true,
    sensitive: false,
    value_type: 'duration',
  },
  {
    default: '3',
    deprecated: false,
    description: 'HTTP 客户端重试次数',
    group: 'http',
    hot_whitelist: false,
    key: 'http.retries',
    owner: 'team-platform',
    reload_mode: 'startup',
    required: false,
    sensitive: false,
    value_type: 'int',
  },
  {
    default: '15s',
    deprecated: false,
    description: '读超时',
    group: 'http',
    hot_whitelist: false,
    key: 'http.read_timeout',
    owner: 'team-platform',
    reload_mode: 'startup',
    required: true,
    sensitive: false,
    value_type: 'duration',
  },
  {
    default: 'true',
    deprecated: false,
    description: '通知回调总开关',
    group: 'notification',
    hot_whitelist: true,
    key: 'notification.enabled',
    owner: 'team-notification',
    related_keys: [
      'notification.channels.email.from',
      'notification.channels.email.smtp.host',
    ],
    reload_mode: 'hot',
    required: false,
    sensitive: false,
    value_type: 'bool',
  },
  {
    default: 'noreply@example.com',
    deprecated: false,
    description: '邮件发件人',
    group: 'notification',
    hot_whitelist: true,
    key: 'notification.channels.email.from',
    owner: 'team-notification',
    reload_mode: 'hot',
    required: false,
    sensitive: false,
    value_type: 'string',
  },
  {
    default: 'smtp.example.com',
    deprecated: false,
    description: 'SMTP 主机',
    group: 'notification',
    hot_whitelist: true,
    key: 'notification.channels.email.smtp.host',
    owner: 'team-notification',
    reload_mode: 'hot',
    required: false,
    sensitive: false,
    value_type: 'string',
  },
  {
    default: 'smtp',
    deprecated: false,
    description: '邮件驱动',
    enum: ['memory', 'smtp', 'disabled'],
    group: 'notification',
    hot_whitelist: true,
    key: 'notification.channels.email.driver',
    owner: 'team-notification',
    reload_mode: 'hot',
    required: true,
    sensitive: false,
    value_type: 'string',
  },
  {
    default: '{"max_attempts":3,"backoff":"2s"}',
    deprecated: false,
    description: '通知重试策略',
    group: 'notification',
    hot_whitelist: true,
    key: 'notification.retry_policy',
    owner: 'team-notification',
    reload_mode: 'hot',
    required: false,
    sensitive: false,
    value_type: 'json',
  },
  {
    default: 'false',
    deprecated: false,
    description: '身份域总开关',
    group: 'identity',
    hot_whitelist: false,
    key: 'identity.enabled',
    owner: 'team-identity',
    reload_mode: 'startup',
    required: true,
    sensitive: false,
    value_type: 'bool',
  },
  {
    default: '15m',
    deprecated: false,
    description: '访问令牌 TTL',
    group: 'identity',
    hot_whitelist: false,
    key: 'identity.access_ttl',
    owner: 'team-identity',
    reload_mode: 'startup',
    required: true,
    sensitive: false,
    value_type: 'duration',
  },
  {
    default: 'false',
    deprecated: false,
    description: '启用文件存储',
    group: 'filestore',
    hot_whitelist: false,
    key: 'filestore.enabled',
    owner: 'team-platform',
    reload_mode: 'startup',
    required: true,
    sensitive: false,
    value_type: 'bool',
  },
  {
    default: '15m',
    deprecated: false,
    description: '上传票据 TTL',
    group: 'filestore',
    hot_whitelist: true,
    key: 'filestore.ticket_ttl',
    owner: 'team-platform',
    reload_mode: 'hot',
    required: true,
    sensitive: false,
    value_type: 'duration',
  },
  {
    default: ['admin', 'biz', 'c', 'worker', 'internal'],
    deprecated: false,
    description: 'JWT 期望 audience 列表',
    element_type: 'string',
    group: 'auth.jwt',
    hot_whitelist: false,
    key: 'auth.jwt.audience',
    owner: 'team-platform',
    reload_mode: 'startup',
    required: true,
    sensitive: false,
    unique_items: true,
    value_type: 'array',
  },
  {
    default: [],
    deprecated: false,
    description: 'M2M 可授予的权限码白名单',
    element_type: 'string',
    group: 'identity.m2m',
    hot_whitelist: false,
    key: 'identity.m2m.allowed_scopes',
    owner: 'team-identity',
    reload_mode: 'startup',
    required: false,
    sensitive: false,
    unique_items: true,
    value_type: 'array',
  },
  {
    default: {},
    deprecated: false,
    description: 'SCIM 组显示名到 A 端角色 code 的映射',
    group: 'identity.scim',
    hot_whitelist: false,
    key: 'identity.scim.group_role_map',
    map_value_type: 'string',
    owner: 'team-identity',
    reload_mode: 'startup',
    required: false,
    sensitive: false,
    value_type: 'map',
  },
  {
    default: ['avatar', 'attachment', 'contract', 'receipt', 'export'],
    deprecated: false,
    description: '启用的文件类别白名单；不在列表内的类别上传即拒绝',
    element_type: 'string',
    group: 'filestore',
    hot_whitelist: false,
    key: 'filestore.allowed_categories',
    owner: 'team-platform',
    reload_mode: 'startup',
    required: false,
    sensitive: false,
    unique_items: true,
    value_type: 'array',
  },
  {
    default: { host: '127.0.0.1', port: 8080 },
    deprecated: false,
    description: '测试用 object 夹具（非生产键）',
    group: 'demo',
    hot_whitelist: false,
    key: 'demo.endpoint',
    object_fields: [
      { name: 'host', required: true, value_type: 'string' },
      { name: 'port', required: true, value_type: 'int' },
    ],
    owner: 'team-platform',
    reload_mode: 'startup',
    required: false,
    sensitive: false,
    value_type: 'object',
  },
];

let nextItemId = 200;
let nextVersionId = 1000;
let nextReleaseId = 20;
let nextReleaseNo = 5;
let nextSecretId = 50;
let nextGrantId = 10;
let nextAuditId = 80;

function seedItem(
  partial: Omit<ConfigItem, 'created_at' | 'updated_at' | 'value_hash'> & {
    value: unknown;
  },
): ConfigItem {
  return {
    ...partial,
    created_at: nowOffset(60 * 24),
    updated_at: nowOffset(30),
    value_hash: hashValue(partial.value),
  };
}

export const items: ConfigItem[] = [
  seedItem({
    created_by: 'alice',
    current_version: 2,
    description: '单请求 context deadline',
    env: 'dev',
    id: '101',
    key: 'http.timeout',
    namespace: 'platform',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'alice',
    value: '30s',
    value_type: 'duration',
    version: 2,
  }),
  seedItem({
    created_by: 'alice',
    current_version: 1,
    description: 'HTTP 客户端重试次数',
    env: 'dev',
    id: '102',
    key: 'http.retries',
    namespace: 'platform',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'alice',
    value: '3',
    value_type: 'int',
    version: 1,
  }),
  seedItem({
    created_by: 'bob',
    current_version: 1,
    description: '读超时',
    env: 'dev',
    id: '103',
    key: 'http.read_timeout',
    namespace: 'platform',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'bob',
    value: '15s',
    value_type: 'duration',
    version: 1,
  }),
  seedItem({
    created_by: 'ops',
    current_version: 4,
    description: '通知回调总开关',
    env: 'dev',
    id: '201',
    key: 'notification.enabled',
    namespace: 'notification',
    owner: 'team-notification',
    sensitive: false,
    status: 'active',
    updated_by: 'ops',
    value: 'true',
    value_type: 'bool',
    version: 4,
  }),
  seedItem({
    created_by: 'ops',
    current_version: 1,
    description: '邮件发件人',
    env: 'dev',
    id: '202',
    key: 'notification.channels.email.from',
    namespace: 'notification',
    owner: 'team-notification',
    sensitive: false,
    status: 'active',
    updated_by: 'ops',
    value: 'noreply@example.com',
    value_type: 'string',
    version: 1,
  }),
  seedItem({
    created_by: 'ops',
    current_version: 1,
    description: 'SMTP 主机',
    env: 'dev',
    id: '203',
    key: 'notification.channels.email.smtp.host',
    namespace: 'notification',
    owner: 'team-notification',
    sensitive: false,
    status: 'active',
    updated_by: 'ops',
    value: 'smtp.example.com',
    value_type: 'string',
    version: 1,
  }),
  seedItem({
    created_by: 'ops',
    current_version: 2,
    description: '邮件驱动',
    env: 'dev',
    id: '204',
    key: 'notification.channels.email.driver',
    namespace: 'notification',
    owner: 'team-notification',
    sensitive: false,
    status: 'active',
    updated_by: 'ops',
    value: 'smtp',
    value_type: 'string',
    version: 2,
  }),
  seedItem({
    created_by: 'ops',
    current_version: 1,
    description: '通知重试策略',
    env: 'dev',
    id: '205',
    key: 'notification.retry_policy',
    namespace: 'notification',
    owner: 'team-notification',
    sensitive: false,
    status: 'active',
    updated_by: 'ops',
    value: '{"max_attempts":3,"backoff":"2s"}',
    value_type: 'json',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: '身份域总开关',
    env: 'dev',
    id: '301',
    key: 'identity.enabled',
    namespace: 'identity',
    owner: 'team-identity',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: 'true',
    value_type: 'bool',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: '访问令牌 TTL',
    env: 'dev',
    id: '302',
    key: 'identity.access_ttl',
    namespace: 'identity',
    owner: 'team-identity',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: '15m',
    value_type: 'duration',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: '启用文件存储',
    env: 'dev',
    id: '401',
    key: 'filestore.enabled',
    namespace: 'filestore',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: 'false',
    value_type: 'bool',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: '上传票据 TTL',
    env: 'dev',
    id: '402',
    key: 'filestore.ticket_ttl',
    namespace: 'filestore',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: '15m',
    value_type: 'duration',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: 'JWT 期望 audience 列表',
    env: 'dev',
    id: '501',
    key: 'auth.jwt.audience',
    namespace: 'platform',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: ['admin', 'biz', 'c', 'worker', 'internal'],
    value_type: 'array',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: 'M2M 可授予的权限码白名单',
    env: 'dev',
    id: '502',
    key: 'identity.m2m.allowed_scopes',
    namespace: 'identity',
    owner: 'team-identity',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: ['config.read', 'config.write'],
    value_type: 'array',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: 'SCIM 组显示名到 A 端角色 code 的映射',
    env: 'dev',
    id: '503',
    key: 'identity.scim.group_role_map',
    namespace: 'identity',
    owner: 'team-identity',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: { Admins: 'role.admin', Viewers: 'role.viewer' },
    value_type: 'map',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: '启用的文件类别白名单；不在列表内的类别上传即拒绝',
    env: 'dev',
    id: '504',
    key: 'filestore.allowed_categories',
    namespace: 'filestore',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: ['avatar', 'attachment', 'contract', 'receipt', 'export'],
    value_type: 'array',
    version: 1,
  }),
  seedItem({
    created_by: 'system',
    current_version: 1,
    description: '测试用 object 夹具（非生产键）',
    env: 'dev',
    id: '505',
    key: 'demo.endpoint',
    namespace: 'platform',
    owner: 'team-platform',
    sensitive: false,
    status: 'active',
    updated_by: 'system',
    value: { host: '127.0.0.1', port: 8080 },
    value_type: 'object',
    version: 1,
  }),
];

export const itemVersions: ConfigItemVersion[] = [
  {
    change_summary: '放宽超时',
    created_at: nowOffset(40),
    created_by: 'alice',
    id: '901',
    item_id: '101',
    value: '30s',
    value_hash: hash('30s'),
    version: 2,
  },
  {
    change_summary: '初始登记',
    created_at: nowOffset(60 * 24),
    created_by: 'alice',
    id: '900',
    item_id: '101',
    value: '20s',
    value_hash: hash('20s'),
    version: 1,
  },
  {
    change_summary: '开启通知',
    created_at: nowOffset(120),
    created_by: 'ops',
    id: '910',
    item_id: '201',
    value: 'true',
    value_hash: hash('true'),
    version: 4,
  },
];

export const secrets: ConfigSecret[] = [
  {
    active_version: 3,
    algorithm: 'random-bytes',
    created_at: nowOffset(60 * 40),
    created_by: 'ops',
    description: 'SMTP 投递密码',
    dual_version: false,
    env: 'dev',
    fingerprint: 'a1f3c97e22',
    id: '11',
    name: 'notification.smtp.password',
    namespace: 'notification',
    owner: 'team-notification',
    rotate_interval_days: 90,
    status: 'active',
    updated_at: nowOffset(60 * 10),
    updated_by: 'ops',
    version: 3,
  },
  {
    active_version: 1,
    algorithm: 'rsa-pem',
    created_at: nowOffset(60 * 80),
    created_by: 'system',
    description: 'SAML 签名私钥',
    dual_version: true,
    env: 'dev',
    fingerprint: '88bc01ef',
    id: '12',
    name: 'identity.saml.private_key',
    namespace: 'identity',
    owner: 'team-identity',
    rotate_interval_days: 180,
    status: 'active',
    updated_at: nowOffset(60 * 80),
    updated_by: 'system',
    version: 1,
  },
  {
    active_version: 2,
    algorithm: 'fcm-sa-json',
    created_at: nowOffset(60 * 20),
    created_by: 'ops',
    description: 'FCM 服务账号凭据',
    dual_version: false,
    env: 'dev',
    fingerprint: 'fcm9a1b2',
    id: '13',
    name: 'notification.push.fcm.credentials_json',
    namespace: 'notification',
    owner: 'team-notification',
    rotate_interval_days: 365,
    status: 'active',
    updated_at: nowOffset(60 * 5),
    updated_by: 'ops',
    version: 2,
  },
];

export const secretVersions: Record<string, ConfigSecretVersion[]> = {
  '11': [
    {
      algorithm: 'random-bytes',
      created_at: nowOffset(60 * 10),
      created_by: 'ops',
      fingerprint: 'a1f3c97e22',
      status: 'active',
      version: 3,
    },
    {
      algorithm: 'random-bytes',
      created_at: nowOffset(60 * 40),
      created_by: 'ops',
      fingerprint: '88bc01aa',
      status: 'grace',
      version: 2,
    },
    {
      algorithm: 'random-bytes',
      created_at: nowOffset(60 * 90),
      created_by: 'system',
      fingerprint: '01abef00',
      status: 'revoked',
      version: 1,
    },
  ],
  '12': [
    {
      algorithm: 'rsa-pem',
      created_at: nowOffset(60 * 80),
      created_by: 'system',
      fingerprint: '88bc01ef',
      status: 'active',
      version: 1,
    },
  ],
  '13': [
    {
      algorithm: 'fcm-sa-json',
      created_at: nowOffset(60 * 5),
      created_by: 'ops',
      fingerprint: 'fcm9a1b2',
      status: 'active',
      version: 2,
    },
    {
      algorithm: 'fcm-sa-json',
      created_at: nowOffset(60 * 20),
      created_by: 'ops',
      fingerprint: 'fcm0011',
      status: 'grace',
      version: 1,
    },
  ],
};

export const secretGrants: ConfigSecretGrant[] = [
  {
    created_at: '2026-11-01T08:00:00+08:00',
    created_by: 'ops',
    env: 'dev',
    id: '1',
    namespace: 'notification',
    permission: 'resolve',
    secret_id: '11',
    service_identity: 'notification-worker',
  },
  {
    created_at: '2026-10-20T08:00:00+08:00',
    created_by: 'ops',
    env: 'dev',
    id: '2',
    namespace: 'notification',
    permission: 'resolve',
    secret_id: '11',
    service_identity: 'mail-sender',
  },
];

export const secretAccesses: ConfigSecretAccess[] = [
  {
    occurred_at: nowOffset(20),
    result: 'ok',
    secret_name: 'notification.smtp.password',
    secret_version: 3,
    service_identity: 'notification-worker',
    trace_id: 'aa11bb22',
  },
  {
    occurred_at: nowOffset(40),
    result: 'ok',
    secret_name: 'notification.smtp.password',
    secret_version: 3,
    service_identity: 'mail-sender',
    trace_id: 'bb22cc33',
  },
  {
    occurred_at: nowOffset(60 * 20),
    result: 'ok',
    secret_name: 'notification.smtp.password',
    secret_version: 2,
    service_identity: 'mail-sender',
    trace_id: 'cc33dd44',
  },
];

export const releases: ConfigRelease[] = [
  {
    created_at: nowOffset(60 * 5),
    created_by: 'alice',
    description: '通知回调调优',
    env: 'dev',
    id: '6',
    item_count: 2,
    items: [
      {
        config_key: 'notification.enabled',
        item_id: '201',
        item_version: 4,
        value_hash: hash('true'),
      },
      {
        config_key: 'notification.retry_policy',
        item_id: '205',
        item_version: 1,
        value_hash: hash('{"max_attempts":3,"backoff":"2s"}'),
      },
    ],
    name: 'platform-dev-notify-hook',
    namespace: 'notification',
    published_at: nowOffset(60 * 4),
    release_no: 4,
    snapshot_hash: 'sha256:r4deadbeef',
    snapshot_size: 2048,
    status: 'active',
    strategy: 'all',
    updated_at: nowOffset(60 * 4),
  },
  {
    created_at: nowOffset(60 * 30),
    created_by: 'bob',
    description: 'HTTP 超时草案',
    env: 'dev',
    id: '5',
    item_count: 1,
    items: [
      {
        config_key: 'http.timeout',
        item_id: '101',
        item_version: 2,
        value_hash: hash('30s'),
      },
    ],
    name: 'platform-dev-http-tuning',
    namespace: 'platform',
    release_no: 3,
    snapshot_hash: 'sha256:r3cafebabe',
    snapshot_size: 1024,
    status: 'draft',
    strategy: 'all',
    updated_at: nowOffset(60 * 28),
  },
  {
    created_at: nowOffset(60 * 80),
    created_by: 'alice',
    description: '身份域基线',
    env: 'dev',
    id: '4',
    item_count: 1,
    items: [
      {
        config_key: 'identity.access_ttl',
        item_id: '302',
        item_version: 1,
        value_hash: hash('15m'),
      },
    ],
    name: 'identity-dev-baseline',
    namespace: 'identity',
    published_at: nowOffset(60 * 70),
    release_no: 2,
    snapshot_hash: 'sha256:r2abcdef',
    snapshot_size: 1536,
    status: 'rolled_back',
    strategy: 'all',
    updated_at: nowOffset(60 * 60),
  },
];

export const audits: ConfigAuditRecord[] = [
  {
    action: 'config.release.publish',
    actor: 'alice',
    resource_path: 'dev/platform/R-1024',
    id: '1',
    occurred_at: nowOffset(60 * 4),
    result: 'success',
    summary: '发布 platform-dev-notify-hook',
    target: 'dev/platform/R-1024',
    trace_id: '7f3a9c2e',
  },
  {
    action: 'config.item.update',
    actor: 'alice',
    id: '2',
    occurred_at: nowOffset(40),
    result: 'success',
    summary: '更新 http.timeout → 10s',
    target: 'dev/platform/http.timeout',
    trace_id: '99ee00ff',
  },
  {
    action: 'config.secret.rotate',
    actor: 'ops',
    id: '3',
    occurred_at: nowOffset(60 * 10),
    result: 'success',
    summary: '轮换 notification.smtp.password',
    target: 'dev/notification/smtp.password',
    trace_id: 'a1b2c3d4',
  },
  {
    action: 'config.release.rollback',
    actor: 'bob',
    id: '4',
    occurred_at: nowOffset(60 * 60),
    result: 'success',
    summary: '回滚 identity-dev-baseline',
    target: 'dev/identity/R-1008',
    trace_id: '11aa22bb',
  },
];

export function listNamespaces() {
  const counts = new Map<string, number>();
  for (const { namespace } of MOCK_NAMESPACES) {
    counts.set(namespace, 0);
  }
  for (const item of items) {
    counts.set(item.namespace, (counts.get(item.namespace) ?? 0) + 1);
  }
  for (const secret of secrets) {
    counts.set(secret.namespace, (counts.get(secret.namespace) ?? 0) + 1);
  }
  return [...counts.entries()].map(([namespace, key_count]) => ({
    key_count,
    namespace,
    title:
      MOCK_NAMESPACES.find((item) => item.namespace === namespace)?.title ??
      namespace,
  }));
}

export function getOverviewStats(): ConfigOverviewStats {
  return {
    active_secrets: secrets.filter((s) => s.status === 'active').length,
    item_total: items.length,
    namespaces: listNamespaces().length,
    pending_releases: releases.filter((r) => r.status === 'draft').length,
  };
}

export function appendAudit(
  partial: Omit<ConfigAuditRecord, 'id' | 'occurred_at'>,
) {
  nextAuditId += 1;
  audits.unshift({
    ...partial,
    id: String(nextAuditId),
    occurred_at: new Date().toISOString(),
  });
}

export function allocateItemId() {
  nextItemId += 1;
  return String(nextItemId);
}

export function allocateVersionId() {
  nextVersionId += 1;
  return String(nextVersionId);
}

export function allocateReleaseIds() {
  nextReleaseId += 1;
  nextReleaseNo += 1;
  return { id: String(nextReleaseId), release_no: nextReleaseNo };
}

export function allocateSecretId() {
  nextSecretId += 1;
  return String(nextSecretId);
}

export function allocateGrantId() {
  nextGrantId += 1;
  return String(nextGrantId);
}

export function valueHash(value: unknown) {
  return hashValue(value);
}

export function isoNow() {
  return new Date().toISOString();
}

export function filterByEnvNamespace<
  T extends { env: string; namespace: string },
>(rows: T[], env?: ConfigEnv | string, namespace?: string) {
  return rows.filter((row) => {
    if (env && row.env !== env) return false;
    if (namespace && row.namespace !== namespace) return false;
    return true;
  });
}

export async function mockDelay(ms = 160) {
  await new Promise((resolve) => setTimeout(resolve, ms));
}
