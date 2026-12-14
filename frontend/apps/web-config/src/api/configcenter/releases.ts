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

import { configRequestClient } from '#/api/request';

import { useConfigMock } from './mode';
import { toPageQuery } from './types';

export interface ConfigReleaseListParams extends PageQuery {
  env?: ConfigEnv;
  keyword?: string;
  namespace?: string;
  status?: ConfigReleaseStatus;
}

async function mock() {
  return import('./releases.mock');
}

export async function listConfigReleasesApi(
  params: ConfigReleaseListParams,
): Promise<ConfigReleaseListData> {
  if (useConfigMock()) {
    return (await mock()).listConfigReleasesApi(params);
  }
  return configRequestClient.get('/releases', {
    params: toPageQuery(params),
  });
}

export async function getConfigReleaseApi(id: string): Promise<ConfigRelease> {
  if (useConfigMock()) {
    return (await mock()).getConfigReleaseApi(id);
  }
  return configRequestClient.get(`/releases/${encodeURIComponent(id)}`);
}

export async function createConfigReleaseApi(
  payload: ConfigReleaseCreatePayload,
): Promise<ConfigRelease> {
  if (useConfigMock()) {
    return (await mock()).createConfigReleaseApi(payload);
  }
  return configRequestClient.post('/releases', payload);
}

export async function cancelConfigReleaseApi(
  id: string,
  payload: ConfigReleaseCancelPayload,
): Promise<ConfigRelease> {
  if (useConfigMock()) {
    return (await mock()).cancelConfigReleaseApi(id, payload);
  }
  return configRequestClient.post(
    `/releases/${encodeURIComponent(id)}/cancel`,
    payload,
  );
}

export async function publishConfigReleaseApi(id: string): Promise<ConfigRelease> {
  if (useConfigMock()) {
    return (await mock()).publishConfigReleaseApi(id);
  }
  return configRequestClient.post(`/releases/${encodeURIComponent(id)}/publish`, {});
}

export async function rollbackConfigReleaseApi(
  id: string,
  payload: ConfigReleaseRollbackPayload,
): Promise<ConfigRelease> {
  if (useConfigMock()) {
    return (await mock()).rollbackConfigReleaseApi(id, payload);
  }
  return configRequestClient.post(
    `/releases/${encodeURIComponent(id)}/rollback`,
    payload,
  );
}
