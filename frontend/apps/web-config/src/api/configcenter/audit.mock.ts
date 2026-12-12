import type { ConfigAuditRecord, ConfigOverviewStats, PageQuery } from './types';

import { audits, getOverviewStats, mockDelay } from './mock-store';

export async function getConfigOverviewApi(): Promise<ConfigOverviewStats> {
  await mockDelay();
  return getOverviewStats();
}

export interface ConfigAuditListParams extends PageQuery {
  action?: string;
  actor?: string;
  resource?: string;
}

export async function listConfigAuditsApi(params: ConfigAuditListParams = {}): Promise<{
  actions: string[];
  items: ConfigAuditRecord[];
  page: number;
  page_size: number;
  total: number;
}> {
  await mockDelay();
  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  const actions = [...new Set(audits.map((row) => row.action))].sort();
  let rows = [...audits];

  if (params.action?.trim()) {
    const action = params.action.trim();
    rows = rows.filter((row) => row.action === action);
  }
  if (params.actor?.trim()) {
    const actor = params.actor.trim().toLowerCase();
    rows = rows.filter((row) => row.actor.toLowerCase().includes(actor));
  }
  if (params.resource?.trim()) {
    const resource = params.resource.trim().toLowerCase();
    rows = rows.filter(
      (row) =>
        row.target.toLowerCase().includes(resource) || row.summary.toLowerCase().includes(resource),
    );
  }

  const start = (page - 1) * pageSize;
  return {
    actions,
    items: rows.slice(start, start + pageSize),
    page,
    page_size: pageSize,
    total: rows.length,
  };
}
