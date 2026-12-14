import type { ConfigAuditListParams } from './audit';
import type { ConfigAuditRecord, ConfigOverviewStats } from './types';

import { audits, getOverviewStats, mockDelay } from './mock-store';

export async function getConfigOverviewApi(): Promise<ConfigOverviewStats> {
  await mockDelay();
  return getOverviewStats();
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
  await mockDelay();
  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  const actions = [...new Set(audits.map((row) => row.action))].toSorted();
  let rows = [...audits];

  const fromMs = params.from ? Date.parse(params.from) : Number.NaN;
  const toMs = params.to ? Date.parse(params.to) : Number.NaN;
  if (!Number.isNaN(fromMs) || !Number.isNaN(toMs)) {
    rows = rows.filter((row) => {
      const ts = Date.parse(row.occurred_at);
      if (Number.isNaN(ts)) return false;
      if (!Number.isNaN(fromMs) && ts < fromMs) return false;
      if (!Number.isNaN(toMs) && ts > toMs) return false;
      return true;
    });
  }

  if (params.action?.trim()) {
    const action = params.action.trim();
    rows = rows.filter((row) => row.action === action);
  }
  if (params.actor?.trim()) {
    const actor = params.actor.trim().toLowerCase();
    rows = rows.filter((row) => {
      const name = (row.actor_name ?? row.actor).toLowerCase();
      return name.includes(actor);
    });
  }
  if (params.resource?.trim()) {
    const resource = params.resource.trim().toLowerCase();
    rows = rows.filter(
      (row) =>
        (row.resource_path ?? row.target).toLowerCase().includes(resource) ||
        row.target.toLowerCase().includes(resource) ||
        row.summary.toLowerCase().includes(resource),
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
