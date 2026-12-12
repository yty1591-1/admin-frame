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

import { configRequestClient } from '#/api/request';

import { useConfigMock } from './mode';
import { toPageQuery } from './types';

export interface ConfigItemListParams extends PageQuery {
  /** 忽略分页，一次返回命名空间全部记录（上限 5000）。 */
  all?: boolean;
  env?: ConfigEnv;
  /** 为 true 时非敏感项返回当前 value。 */
  include_value?: boolean;
  keyword?: string;
  namespace?: string;
  status?: ConfigItemStatus;
}

async function mock() {
  return import('./items.mock');
}

export async function listConfigNamespacesApi(): Promise<{
  items: ConfigNamespace[];
  total: number;
}> {
  if (useConfigMock()) {
    return (await mock()).listConfigNamespacesApi();
  }
  return configRequestClient.get('/namespaces');
}

export async function listConfigDeclaredKeysApi(
  namespace: string,
): Promise<{ items: ConfigDeclaredKey[]; total: number }> {
  if (useConfigMock()) {
    return (await mock()).listConfigDeclaredKeysApi(namespace);
  }
  return configRequestClient.get(`/namespaces/${encodeURIComponent(namespace)}/keys`);
}

export async function listConfigItemsApi(
  params: ConfigItemListParams,
): Promise<ConfigItemListData> {
  if (useConfigMock()) {
    return (await mock()).listConfigItemsApi(params);
  }
  const { all, include_value, ...pageParams } = params;
  return configRequestClient.get('/items', {
    params: {
      ...toPageQuery(pageParams),
      ...(all ? { all: true } : {}),
      ...(include_value ? { include_value: true } : {}),
    },
  });
}

export async function getConfigItemApi(id: string): Promise<ConfigItem> {
  if (useConfigMock()) {
    return (await mock()).getConfigItemApi(id);
  }
  return configRequestClient.get(`/items/${encodeURIComponent(id)}`);
}

export async function createConfigItemApi(
  payload: ConfigItemCreatePayload,
): Promise<ConfigItem> {
  if (useConfigMock()) {
    return (await mock()).createConfigItemApi(payload);
  }
  return configRequestClient.post('/items', payload);
}

export async function updateConfigItemValueApi(
  id: string,
  payload: ConfigItemUpdatePayload,
): Promise<ConfigItem> {
  if (useConfigMock()) {
    return (await mock()).updateConfigItemValueApi(id, payload);
  }
  return configRequestClient.put(`/items/${encodeURIComponent(id)}`, payload);
}

export async function listConfigItemVersionsApi(
  id: string,
  params: PageQuery = {},
): Promise<ConfigItemVersionListData> {
  if (useConfigMock()) {
    return (await mock()).listConfigItemVersionsApi(id, params);
  }
  return configRequestClient.get(`/items/${encodeURIComponent(id)}/versions`, {
    params: toPageQuery(params),
  });
}

export async function archiveConfigItemApi(
  id: string,
  reason: string,
): Promise<ConfigItem> {
  if (useConfigMock()) {
    return (await mock()).archiveConfigItemApi(id, reason);
  }
  return configRequestClient.post(`/items/${encodeURIComponent(id)}/transition`, {
    reason,
    to: 'archived',
  });
}
