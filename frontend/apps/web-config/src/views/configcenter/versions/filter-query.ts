import type { LocationQuery, LocationQueryValue } from 'vue-router';

import type { ConfigEnv } from '#/api';

/** 从路由 query 中取单个字符串参数。 */
export function queryText(
  query:
    | LocationQuery
    | Record<string, LocationQueryValue | LocationQueryValue[]>,
  key: string,
): string {
  const raw = query[key];
  if (typeof raw === 'string') return raw;
  if (Array.isArray(raw) && typeof raw[0] === 'string') return raw[0];
  return '';
}

/** 解析环境筛选；非法值回退为 defaultEnv。 */
export function resolveInitialEnv(
  query:
    | LocationQuery
    | Record<string, LocationQueryValue | LocationQueryValue[]>,
  envValues: ReadonlySet<string>,
  defaultEnv: ConfigEnv = 'dev',
): ConfigEnv {
  const value = queryText(query, 'env') as ConfigEnv;
  return envValues.has(value) ? value : defaultEnv;
}

/** 解析命名空间筛选；缺省回退为 defaultNamespace。 */
export function resolveInitialNamespace(
  query:
    | LocationQuery
    | Record<string, LocationQueryValue | LocationQueryValue[]>,
  defaultNamespace = 'platform',
): string {
  return queryText(query, 'namespace') || defaultNamespace;
}

/**
 * 若当前命名空间不在目录中，回退到目录首项或默认命名空间。
 */
export function resolveNamespaceOrFallback(
  current: string,
  namespaces: ReadonlyArray<{ namespace: string }>,
  defaultNamespace = 'platform',
): string {
  if (namespaces.some((item) => item.namespace === current)) {
    return current;
  }
  return namespaces[0]?.namespace ?? defaultNamespace;
}

/**
 * 组装版本页筛选 query：保留既有参数，同步 env / namespace / id。
 * 无配置项时移除 id，避免残留无效书签。
 */
export function buildVersionsFilterQuery(
  currentQuery:
    | LocationQuery
    | Record<string, LocationQueryValue | LocationQueryValue[]>,
  filters: {
    env: ConfigEnv;
    itemId?: string;
    namespace: string;
  },
): Record<string, LocationQueryValue | LocationQueryValue[]> {
  const next: Record<string, LocationQueryValue | LocationQueryValue[]> = {
    ...currentQuery,
    env: filters.env,
    namespace: filters.namespace,
  };
  if (filters.itemId) {
    next.id = filters.itemId;
  } else {
    delete next.id;
  }
  return next;
}

/** 判断筛选 query 是否已与当前状态一致，避免重复 replace。 */
export function isVersionsFilterQuerySame(
  query:
    | LocationQuery
    | Record<string, LocationQueryValue | LocationQueryValue[]>,
  filters: {
    env: ConfigEnv;
    itemId?: string;
    namespace: string;
  },
): boolean {
  return (
    queryText(query, 'env') === filters.env &&
    queryText(query, 'namespace') === filters.namespace &&
    queryText(query, 'id') === (filters.itemId ?? '')
  );
}

/**
 * 选择当前配置项：优先 URL 中仍存在的 id，否则保留当前选中，再否则取列表首项。
 */
export function pickItemId(
  queryId: string,
  itemIds: ReadonlyArray<string>,
  currentItemId?: string,
): string | undefined {
  if (queryId && itemIds.includes(queryId)) {
    return queryId;
  }
  if (currentItemId && itemIds.includes(currentItemId)) {
    return currentItemId;
  }
  return itemIds[0];
}
