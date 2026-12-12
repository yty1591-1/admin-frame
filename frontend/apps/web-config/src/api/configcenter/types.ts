/** 配置中心契约类型（对齐 OpenAPI / web-admin api/configcenter）。 */

export type ConfigEnv = 'dev' | 'local' | 'prod' | 'staging' | 'test';

export type ConfigItemStatus = 'active' | 'archived' | 'deprecated' | 'draft';

export type ConfigValueType =
  | 'array'
  | 'bool'
  | 'duration'
  | 'int'
  | 'json'
  | 'map'
  | 'number'
  | 'object'
  | 'string';

/** array 元素 / map 值 / object 子字段可用的标量类型。 */
export type ConfigScalarValueType =
  | 'bool'
  | 'duration'
  | 'int'
  | 'number'
  | 'string';

export type ConfigReleaseStatus =
  | 'active'
  | 'cancelled'
  | 'draft'
  | 'rolled_back'
  | 'superseded';

export type ConfigReleaseStrategy = 'all';

export interface PageQuery {
  page?: number;
  pageSize?: number;
}

export function toPageQuery<T extends PageQuery>(query: T): Record<string, unknown> {
  const { page = 1, pageSize = 20 } = query;
  const rest: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(query)) {
    if (key !== 'page' && key !== 'pageSize') {
      rest[key] = value;
    }
  }
  return {
    ...rest,
    page,
    page_size: Math.min(Math.max(pageSize, 1), 100),
  };
}

export interface ConfigNamespace {
  key_count: number;
  namespace: string;
  title: string;
}

/** object 类型的子字段声明（不嵌套 array/map/object）。 */
export interface ConfigObjectField {
  enum?: string[];
  max_int?: number;
  max_number?: number;
  min_int?: number;
  min_number?: number;
  name: string;
  pattern?: string;
  required?: boolean;
  value_type: ConfigScalarValueType;
}

export interface ConfigDeclaredKey {
  default?: unknown;
  deprecated: boolean;
  description: string;
  element_type?: ConfigScalarValueType;
  enum?: string[];
  group: string;
  hot_whitelist: boolean;
  key: string;
  map_value_type?: ConfigScalarValueType;
  max_items?: number;
  max_keys?: number;
  min_items?: number;
  min_keys?: number;
  object_fields?: ConfigObjectField[];
  owner: string;
  related_keys?: string[];
  reload_mode: 'hot' | 'startup';
  required: boolean;
  sensitive: boolean;
  unique_items?: boolean;
  value_type: ConfigValueType;
}

export interface ConfigItem {
  created_at: string;
  created_by: string;
  current_version: number;
  description: string;
  env: ConfigEnv;
  expires_at?: null | string;
  id: string;
  key: string;
  namespace: string;
  owner: string;
  sensitive: boolean;
  status: ConfigItemStatus;
  updated_at: string;
  updated_by: string;
  value?: null | unknown;
  value_hash?: string;
  value_type: ConfigValueType;
  version: number;
}

export interface ConfigItemListData {
  items: ConfigItem[];
  page: number;
  page_size: number;
  total: number;
}

export interface ConfigItemCreatePayload {
  change_summary?: string;
  description?: string;
  env: ConfigEnv;
  key: string;
  namespace: string;
  owner?: string;
  value?: null | unknown;
}

export interface ConfigItemUpdatePayload {
  change_summary?: string;
  expected_version?: number;
  value: unknown;
}

export interface ConfigItemVersion {
  change_summary: string;
  created_at: string;
  created_by: string;
  id: string;
  item_id: string;
  value?: null | unknown;
  value_hash: string;
  version: number;
}

export interface ConfigItemVersionListData {
  items: ConfigItemVersion[];
  page: number;
  page_size: number;
  total: number;
}

export interface ConfigReleaseItem {
  config_key: string;
  item_id: string;
  item_version: number;
  value_hash: string;
}

export interface ConfigRelease {
  created_at: string;
  created_by: string;
  description: string;
  env: ConfigEnv;
  id: string;
  /** 快照成员条数；列表用本字段，详情另有 items。 */
  item_count: number;
  items?: ConfigReleaseItem[];
  name: string;
  namespace: string;
  published_at?: null | string;
  release_no: number;
  snapshot_hash: string;
  snapshot_size: number;
  status: ConfigReleaseStatus;
  strategy: string;
  updated_at: string;
}

export interface ConfigReleaseListData {
  items: ConfigRelease[];
  page: number;
  page_size: number;
  total: number;
}

export interface ConfigReleaseCreatePayload {
  description?: string;
  entries: { item_id: string; item_version: number }[];
  env: ConfigEnv;
  name: string;
  namespace: string;
  strategy?: ConfigReleaseStrategy;
}

export interface ConfigReleaseRollbackPayload {
  reason: string;
}

export type ConfigSecretStatus =
  | 'active'
  | 'cancelled'
  | 'destroyed'
  | 'draft'
  | 'revoked';

export interface ConfigSecret {
  active_version?: null | number;
  algorithm: string;
  created_at: string;
  created_by: string;
  description: string;
  dual_version: boolean;
  env: string;
  fingerprint: string;
  id: string;
  name: string;
  namespace: string;
  owner: string;
  rotate_interval_days: number;
  status: ConfigSecretStatus;
  updated_at: string;
  updated_by: string;
  version: number;
}

export interface ConfigSecretVersion {
  algorithm: string;
  created_at: string;
  created_by: string;
  fingerprint: string;
  status: 'active' | 'destroyed' | 'grace' | 'revoked';
  version: number;
}

export interface ConfigSecretGrant {
  created_at: string;
  created_by: string;
  env: string;
  id: string;
  namespace: string;
  permission: string;
  revoked_at?: null | string;
  secret_id: string;
  service_identity: string;
}

export interface ConfigSecretAccess {
  occurred_at: string;
  result: string;
  secret_name: string;
  secret_version: number;
  service_identity: string;
  trace_id: string;
}

export interface ConfigAuditRecord {
  action: string;
  /** 展示用操作者：优先 actor_name，缺失时回退 actor_id。 */
  actor: string;
  actor_id?: string;
  actor_name?: string;
  id: string;
  occurred_at: string;
  result: 'failed' | 'success';
  summary: string;
  target: string;
  trace_id: string;
}

export interface ConfigOverviewStats {
  active_secrets: number;
  item_total: number;
  namespaces: number;
  pending_releases: number;
}

export const CONFIG_ENV_OPTIONS: { label: string; value: ConfigEnv }[] = [
  { label: 'local', value: 'local' },
  { label: 'dev', value: 'dev' },
  { label: 'test', value: 'test' },
  { label: 'staging', value: 'staging' },
  { label: 'prod', value: 'prod' },
];

export const CONFIG_ITEM_STATUS_OPTIONS: {
  label: string;
  value: ConfigItemStatus;
}[] = [
  { label: '草稿', value: 'draft' },
  { label: '生效', value: 'active' },
  { label: '废弃', value: 'deprecated' },
  { label: '归档', value: 'archived' },
];

export const CONFIG_RELEASE_STATUS_OPTIONS: {
  label: string;
  value: ConfigReleaseStatus;
}[] = [
  { label: '草稿', value: 'draft' },
  { label: '已生效', value: 'active' },
  { label: '已取代', value: 'superseded' },
  { label: '已回滚', value: 'rolled_back' },
  { label: '已取消', value: 'cancelled' },
];

export const NAMESPACE_OPTIONS: {
  label: string;
  value: string;
}[] = [
  { label: 'platform', value: 'platform' },
  { label: 'identity', value: 'identity' },
  { label: 'notification', value: 'notification' },
  { label: 'filestore', value: 'filestore' },
];
