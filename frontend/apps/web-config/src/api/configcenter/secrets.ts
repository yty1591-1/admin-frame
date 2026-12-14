import type {
  ConfigSecret,
  ConfigSecretAccess,
  ConfigSecretGrant,
  ConfigSecretVersion,
  PageQuery,
} from './types';

import { configRequestClient } from '#/api/request';

import { useConfigMock } from './mode';
import { toPageQuery } from './types';

export type {
  ConfigSecret,
  ConfigSecretAccess,
  ConfigSecretGrant,
  ConfigSecretVersion,
} from './types';

export interface ConfigSecretListResult {
  items: ConfigSecret[];
  total: number;
}

export interface ConfigSecretRotatePayload {
  /** 文件轮换时附带的 File；有 file 时走 multipart。 */
  file?: File;
  plaintext?: string;
  reason: string;
  /** generate | plaintext；文件轮换固定 source=file。 */
  source?: 'generate' | 'plaintext';
}

async function mock() {
  return import('./secrets.mock');
}

export async function listConfigSecretsApi(params: {
  all?: boolean;
  env?: string;
  namespace?: string;
  page?: number;
  pageSize?: number;
}): Promise<ConfigSecretListResult> {
  if (useConfigMock()) {
    const api = await mock();
    return api.listConfigSecretsApi(params);
  }
  const { all, ...pageParams } = params;
  return configRequestClient.get('/secrets', {
    params: {
      ...toPageQuery(pageParams),
      ...(all ? { all: true } : {}),
    },
  });
}

export async function getConfigSecretApi(id: string): Promise<ConfigSecret> {
  if (useConfigMock()) {
    const api = await mock();
    return api.getConfigSecretApi(id);
  }
  return configRequestClient.get(`/secrets/${encodeURIComponent(id)}`);
}

export async function listConfigSecretVersionsApi(
  id: string,
): Promise<ConfigSecretVersion[]> {
  if (useConfigMock()) {
    const api = await mock();
    return api.listConfigSecretVersionsApi(id);
  }
  const data = await configRequestClient.get<{
    items: ConfigSecretVersion[];
    total: number;
  }>(`/secrets/${encodeURIComponent(id)}/versions`);
  return data.items;
}

export async function listConfigSecretGrantsApi(
  id: string,
): Promise<ConfigSecretGrant[]> {
  if (useConfigMock()) {
    const api = await mock();
    return api.listConfigSecretGrantsApi(id);
  }
  const data = await configRequestClient.get<{
    items: ConfigSecretGrant[];
    total: number;
  }>(`/secrets/${encodeURIComponent(id)}/grants`);
  return data.items;
}

export async function listConfigSecretAccessesApi(
  id: string,
  params: PageQuery = {},
): Promise<ConfigSecretAccess[]> {
  if (useConfigMock()) {
    const api = await mock();
    return api.listConfigSecretAccessesApi(id, params);
  }
  const data = await configRequestClient.get<{
    items: ConfigSecretAccess[];
    total: number;
  }>(`/secrets/${encodeURIComponent(id)}/accesses`, {
    params: toPageQuery(params),
  });
  return data.items;
}

export async function rotateConfigSecretApi(
  id: string,
  payload: ConfigSecretRotatePayload,
): Promise<ConfigSecret> {
  if (useConfigMock()) {
    const api = await mock();
    return api.rotateConfigSecretApi(id, { reason: payload.reason });
  }
  const path = `/secrets/${encodeURIComponent(id)}/rotate`;
  if (payload.file) {
    return configRequestClient.upload(path, {
      file: payload.file,
      reason: payload.reason,
      source: 'file',
    });
  }
  return configRequestClient.post(path, {
    plaintext: payload.plaintext,
    reason: payload.reason,
    source: payload.source ?? 'generate',
  });
}

export async function createConfigSecretGrantApi(
  id: string,
  payload: { reason: string; service_identity: string },
): Promise<ConfigSecretGrant> {
  if (useConfigMock()) {
    const api = await mock();
    return api.createConfigSecretGrantApi(id, payload);
  }
  return configRequestClient.post(
    `/secrets/${encodeURIComponent(id)}/grants`,
    payload,
  );
}

export async function revokeConfigSecretGrantApi(
  secretId: string,
  grantId: string,
  payload?: { reason: string },
): Promise<void> {
  const body = payload ?? { reason: 'revoke grant' };
  if (useConfigMock()) {
    const api = await mock();
    return api.revokeConfigSecretGrantApi(secretId, grantId);
  }
  await configRequestClient.post(
    `/secrets/${encodeURIComponent(secretId)}/grants/${encodeURIComponent(grantId)}/revoke`,
    body,
  );
}
