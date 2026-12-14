import type {
  ConfigAuditRecord,
  ConfigOverviewStats,
  PageQuery,
} from './types';

import { adminRequestClient, configRequestClient } from '#/api/request';

import { useConfigMock } from './mode';
import { toPageQuery } from './types';

async function mock() {
  return import('./audit.mock');
}

export async function getConfigOverviewApi(
  env = 'dev',
): Promise<ConfigOverviewStats> {
  if (useConfigMock()) {
    const api = await mock();
    return api.getConfigOverviewApi();
  }
  return configRequestClient.get('/overview', {
    params: { env },
  });
}

export interface ConfigAuditListParams extends PageQuery {
  action?: string;
  /** 操作者展示名（精确匹配）；对应查询参数 actor_name。 */
  actor?: string;
  /** 起始时间 RFC3339；缺省近 7 天。 */
  from?: string;
  resource?: string;
  /** 结束时间 RFC3339；缺省当前时刻。 */
  to?: string;
}

interface AuditEvent {
  action: string;
  actor_id: string;
  attrs?: Record<string, unknown> & { resource_path?: string };
  actor_name?: string;
  event_id: string;
  occurred_at: string;
  outcome: string;
  reason?: string;
  resource_id: string;
  resource_type: string;
  trace_id: string;
}

interface AuditEventListData {
  items: AuditEvent[];
  total: number;
}

const DEFAULT_ACTIONS = [
  'config.item.create',
  'config.item.update',
  'config.item.archive',
  'config.release.create',
  'config.release.publish',
  'config.release.rollback',
  'config.secret.rotate',
  'config.secret.grant',
  'config.secret.grant.revoke',
  'config.secret.revoke',
];

function daysAgoIso(days: number): string {
  const d = new Date();
  d.setUTCDate(d.getUTCDate() - days);
  return d.toISOString();
}

function mapEvent(row: AuditEvent): ConfigAuditRecord {
  const actorName = row.actor_name?.trim() ?? '';
  const resourcePath = row.attrs?.resource_path?.trim();
  const target =
    resourcePath ||
    (row.resource_type && row.resource_id
      ? `${row.resource_type}:${row.resource_id}`
      : row.resource_id || row.resource_type || '—');
  return {
    action: row.action,
    actor: actorName || row.actor_id,
    actor_id: row.actor_id,
    actor_name: actorName || undefined,
    id: row.event_id,
    occurred_at: row.occurred_at,
    result:
      row.outcome === 'success' || row.outcome === 'ok' ? 'success' : 'failed',
    summary: row.reason?.trim() || row.action,
    target,
    trace_id: row.trace_id,
  };
}

export async function listConfigAuditsApi(
  params: ConfigAuditListParams = {},
): Promise<{
  actions: string[];
  items: ConfigAuditRecord[];
  page: number;
  page_size: number;
  total: number;
}> {
  if (useConfigMock()) {
    const api = await mock();
    return api.listConfigAuditsApi(params);
  }

  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  const from = params.from?.trim() || daysAgoIso(7);
  const to = params.to?.trim() || new Date().toISOString();

  // 控制台面强制 action_prefix=config.；操作者按展示名 actor_name 过滤。
  const query: Record<string, unknown> = {
    ...toPageQuery({ page, pageSize }),
    from,
    to,
  };
  if (params.action?.trim()) {
    query.action = params.action.trim();
  }
  if (params.actor?.trim()) {
    query.actor_name = params.actor.trim();
  }
  if (params.resource?.trim()) {
    query.resource_keyword = params.resource.trim();
  }

  const data = await adminRequestClient.get<AuditEventListData>(
    '/audit/events',
    {
      params: query,
    },
  );

  return {
    actions: DEFAULT_ACTIONS,
    items: (data.items ?? []).map((row) => mapEvent(row)),
    page,
    page_size: pageSize,
    total: data.total ?? 0,
  };
}
