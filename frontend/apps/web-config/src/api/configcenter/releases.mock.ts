import type {
  ConfigEnv,
  ConfigRelease,
  ConfigReleaseCancelPayload,
  ConfigReleaseCreatePayload,
  ConfigReleaseListData,
  ConfigReleaseRollbackPayload,
  ConfigReleaseStatus,
  PageQuery,
} from './types';

import {
  allocateReleaseIds,
  appendAudit,
  filterByEnvNamespace,
  isoNow,
  items,
  mockDelay,
  releases,
  valueHash,
} from './mock-store';

export interface ConfigReleaseListParams extends PageQuery {
  env?: ConfigEnv;
  keyword?: string;
  namespace?: string;
  status?: ConfigReleaseStatus;
}

export async function listConfigReleasesApi(
  params: ConfigReleaseListParams,
): Promise<ConfigReleaseListData> {
  await mockDelay();
  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  let rows = filterByEnvNamespace(releases, params.env, params.namespace);
  if (params.status) {
    rows = rows.filter((row) => row.status === params.status);
  }
  if (params.keyword?.trim()) {
    const kw = params.keyword.trim().toLowerCase();
    rows = rows.filter(
      (row) =>
        row.name.toLowerCase().includes(kw) ||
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

export async function getConfigReleaseApi(id: string): Promise<ConfigRelease> {
  await mockDelay();
  const row = releases.find((item) => item.id === id);
  if (!row) throw new Error('发布单不存在');
  return { ...row, items: row.items ? [...row.items] : [] };
}

export async function createConfigReleaseApi(
  payload: ConfigReleaseCreatePayload,
): Promise<ConfigRelease> {
  await mockDelay();
  if (payload.entries.length === 0) throw new Error('请至少勾选一个配置键版本');
  const { id, release_no } = allocateReleaseIds();
  const releaseItems = payload.entries.map((entry) => {
    const item = items.find((row) => row.id === entry.item_id);
    return {
      config_key: item?.key ?? `item:${entry.item_id}`,
      item_id: entry.item_id,
      item_version: entry.item_version,
      value_hash: item?.value_hash ?? valueHash(String(entry.item_version)),
    };
  });
  const release: ConfigRelease = {
    created_at: isoNow(),
    created_by: 'config-ops',
    description: payload.description ?? '',
    env: payload.env,
    id,
    item_count: releaseItems.length,
    items: releaseItems,
    name: payload.name,
    namespace: payload.namespace,
    release_no,
    snapshot_hash: `sha256:r${id}`,
    snapshot_size: 512 * releaseItems.length,
    status: 'draft',
    strategy: payload.strategy ?? 'all',
    updated_at: isoNow(),
  };
  releases.unshift(release);
  appendAudit({
    action: 'config.release.create',
    actor: 'config-ops',
    result: 'success',
    summary: `创建发布单 ${release.name}`,
    target: `${release.env}/${release.namespace}/R-${release.release_no}`,
    trace_id: `tr-rel-${release.id}`,
  });
  return release;
}

export async function cancelConfigReleaseApi(
  id: string,
  payload: ConfigReleaseCancelPayload,
): Promise<ConfigRelease> {
  await mockDelay();
  if (!payload.reason.trim()) throw new Error('请填写取消原因');
  const release = releases.find((row) => row.id === id);
  if (!release) throw new Error('发布单不存在');
  if (release.status !== 'draft') throw new Error('只有草稿发布单可以取消');
  release.status = 'cancelled';
  release.updated_at = isoNow();
  appendAudit({
    action: 'config.change',
    actor: 'config-ops',
    result: 'success',
    summary: `取消发布单 ${release.name}：${payload.reason.trim()}`,
    target: `${release.env}/${release.namespace}/R-${release.release_no}`,
    trace_id: `tr-cancel-${release.id}`,
  });
  return { ...release };
}

export async function publishConfigReleaseApi(
  id: string,
): Promise<ConfigRelease> {
  await mockDelay();
  const release = releases.find((row) => row.id === id);
  if (!release) throw new Error('发布单不存在');
  if (release.status !== 'draft') {
    throw new Error('当前状态不可发布');
  }
  for (const row of releases) {
    if (
      row.id !== id &&
      row.env === release.env &&
      row.namespace === release.namespace &&
      row.status === 'active'
    ) {
      row.status = 'superseded';
      row.updated_at = isoNow();
    }
  }
  release.status = 'active';
  release.published_at = isoNow();
  release.updated_at = isoNow();
  appendAudit({
    action: 'config.release.publish',
    actor: 'config-ops',
    result: 'success',
    summary: `发布 ${release.name}`,
    target: `${release.env}/${release.namespace}/R-${release.release_no}`,
    trace_id: `tr-pub-${release.id}`,
  });
  return { ...release };
}

export async function rollbackConfigReleaseApi(
  id: string,
  payload: ConfigReleaseRollbackPayload,
): Promise<ConfigRelease> {
  await mockDelay();
  if (!payload.reason.trim()) throw new Error('请填写原因后再提交');
  const release = releases.find((row) => row.id === id);
  if (!release) throw new Error('发布单不存在');
  release.status = 'rolled_back';
  release.updated_at = isoNow();
  appendAudit({
    action: 'config.release.rollback',
    actor: 'config-ops',
    result: 'success',
    summary: `回滚 ${release.name}：${payload.reason}`,
    target: `${release.env}/${release.namespace}/R-${release.release_no}`,
    trace_id: `tr-rb-${release.id}`,
  });
  return { ...release };
}
