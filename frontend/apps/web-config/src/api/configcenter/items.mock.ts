import type {
  ConfigDeclaredKey,
  ConfigEnv,
  ConfigItem,
  ConfigItemCreatePayload,
  ConfigItemListData,
  ConfigItemStatus,
  ConfigItemUpdatePayload,
  ConfigItemVersionListData,
  ConfigNamespace,
  PageQuery,
} from './types';

import {
  allocateItemId,
  allocateVersionId,
  appendAudit,
  declaredKeys,
  filterByEnvNamespace,
  isoNow,
  items,
  itemVersions,
  listNamespaces,
  mockDelay,
  valueHash,
} from './mock-store';

export interface ConfigItemListParams extends PageQuery {
  env?: ConfigEnv;
  keyword?: string;
  namespace?: string;
  status?: ConfigItemStatus;
}

export async function listConfigNamespacesApi(): Promise<{
  items: ConfigNamespace[];
  total: number;
}> {
  await mockDelay();
  const rows = listNamespaces();
  return { items: rows, total: rows.length };
}

export async function listConfigDeclaredKeysApi(
  namespace: string,
): Promise<{ items: ConfigDeclaredKey[]; total: number }> {
  await mockDelay();
  const rows = declaredKeys.filter((key) => {
    if (namespace === 'platform') {
      return (
        key.key.startsWith('http.') ||
        key.key.startsWith('auth.') ||
        key.key.startsWith('demo.')
      );
    }
    if (namespace === 'notification') {
      return key.key.startsWith('notification.');
    }
    if (namespace === 'identity') {
      return key.key.startsWith('identity.');
    }
    if (namespace === 'filestore') {
      return key.key.startsWith('filestore.');
    }
    return false;
  });
  return { items: rows, total: rows.length };
}

export async function listConfigItemsApi(
  params: ConfigItemListParams,
): Promise<ConfigItemListData> {
  await mockDelay();
  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  let rows = filterByEnvNamespace(items, params.env, params.namespace);
  if (params.status) {
    rows = rows.filter((row) => row.status === params.status);
  }
  if (params.keyword?.trim()) {
    const kw = params.keyword.trim().toLowerCase();
    rows = rows.filter(
      (row) =>
        row.key.toLowerCase().includes(kw) ||
        row.description.toLowerCase().includes(kw),
    );
  }
  const start = (page - 1) * pageSize;
  return {
    items: rows.slice(start, start + pageSize),
    page,
    page_size: pageSize,
    total: rows.length,
  };
}

export async function getConfigItemApi(id: string): Promise<ConfigItem> {
  await mockDelay();
  const item = items.find((row) => row.id === id);
  if (!item) throw new Error('配置项不存在');
  return { ...item };
}

export async function createConfigItemApi(
  payload: ConfigItemCreatePayload,
): Promise<ConfigItem> {
  await mockDelay();
  if (payload.key.includes('password') || payload.key.includes('secret')) {
    throw new Error('敏感键请走密钥深度抽屉，不在此创建');
  }
  const exists = items.some(
    (row) =>
      row.env === payload.env &&
      row.namespace === payload.namespace &&
      row.key === payload.key,
  );
  if (exists) throw new Error('同环境命名空间下配置键已存在');
  const value = payload.value ?? '';
  const item: ConfigItem = {
    created_at: isoNow(),
    created_by: 'config-ops',
    current_version: 1,
    description: payload.description ?? '',
    env: payload.env,
    id: allocateItemId(),
    key: payload.key,
    namespace: payload.namespace,
    owner: payload.owner ?? 'team-platform',
    sensitive: false,
    status: 'active',
    updated_at: isoNow(),
    updated_by: 'config-ops',
    value,
    value_hash: valueHash(value),
    value_type:
      declaredKeys.find((k) => k.key === payload.key)?.value_type ?? 'string',
    version: 1,
  };
  items.unshift(item);
  itemVersions.unshift({
    change_summary: payload.change_summary ?? '首次登记',
    created_at: isoNow(),
    created_by: 'config-ops',
    id: allocateVersionId(),
    item_id: item.id,
    value,
    value_hash: item.value_hash ?? valueHash(value),
    version: 1,
  });
  appendAudit({
    action: 'config.item.create',
    actor: 'config-ops',
    result: 'success',
    summary: `创建 ${item.key}`,
    target: `${item.env}/${item.namespace}/${item.key}`,
    trace_id: `tr-create-${item.id}`,
  });
  return item;
}

export async function updateConfigItemValueApi(
  id: string,
  payload: ConfigItemUpdatePayload,
): Promise<ConfigItem> {
  await mockDelay();
  const item = items.find((row) => row.id === id);
  if (!item) throw new Error('配置项不存在');
  if (
    payload.expected_version !== undefined &&
    payload.expected_version !== item.version
  ) {
    const err = new Error('配置已被他人更新') as Error & { code?: string };
    err.code = 'conflict';
    throw err;
  }
  const nextVersion = item.current_version + 1;
  item.value = payload.value;
  item.value_hash = valueHash(payload.value);
  item.current_version = nextVersion;
  item.version += 1;
  item.updated_at = isoNow();
  item.updated_by = 'config-ops';
  itemVersions.unshift({
    change_summary: payload.change_summary ?? '更新配置值',
    created_at: isoNow(),
    created_by: 'config-ops',
    id: allocateVersionId(),
    item_id: item.id,
    value: payload.value,
    value_hash: item.value_hash,
    version: nextVersion,
  });
  appendAudit({
    action: 'config.item.update',
    actor: 'config-ops',
    result: 'success',
    summary: `更新 ${item.key}`,
    target: `${item.env}/${item.namespace}/${item.key}`,
    trace_id: `tr-upd-${item.id}`,
  });
  return { ...item };
}

export async function listConfigItemVersionsApi(
  id: string,
  params: PageQuery = {},
): Promise<ConfigItemVersionListData> {
  await mockDelay();
  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  const rows = itemVersions.filter((row) => row.item_id === id);
  const start = (page - 1) * pageSize;
  return {
    items: rows.slice(start, start + pageSize),
    page,
    page_size: pageSize,
    total: rows.length,
  };
}

export async function archiveConfigItemApi(
  id: string,
  reason: string,
): Promise<ConfigItem> {
  await mockDelay();
  if (!reason.trim()) throw new Error('请填写原因后再提交');
  const item = items.find((row) => row.id === id);
  if (!item) throw new Error('配置项不存在');
  item.status = 'archived';
  item.updated_at = isoNow();
  item.updated_by = 'config-ops';
  item.version += 1;
  appendAudit({
    action: 'config.item.archive',
    actor: 'config-ops',
    result: 'success',
    summary: `归档 ${item.key}：${reason}`,
    target: `${item.env}/${item.namespace}/${item.key}`,
    trace_id: `tr-arch-${item.id}`,
  });
  return { ...item };
}
