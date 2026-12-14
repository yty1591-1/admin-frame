import type {
  ConfigSecret,
  ConfigSecretAccess,
  ConfigSecretGrant,
  ConfigSecretVersion,
  PageQuery,
} from './types';

import {
  allocateGrantId,
  appendAudit,
  filterByEnvNamespace,
  isoNow,
  mockDelay,
  secretAccesses,
  secretGrants,
  secrets,
  secretVersions,
} from './mock-store';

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

export async function listConfigSecretsApi(params: {
  all?: boolean;
  env?: string;
  namespace?: string;
  page?: number;
  pageSize?: number;
}): Promise<ConfigSecretListResult> {
  await mockDelay();
  const rows = filterByEnvNamespace(secrets, params.env, params.namespace);
  if (params.all) return { items: rows, total: rows.length };
  const page = params.page ?? 1;
  const pageSize = Math.min(Math.max(params.pageSize ?? 20, 1), 100);
  const offset = (page - 1) * pageSize;
  return { items: rows.slice(offset, offset + pageSize), total: rows.length };
}

export async function getConfigSecretApi(id: string): Promise<ConfigSecret> {
  await mockDelay();
  const secret = secrets.find((row) => row.id === id);
  if (!secret) throw new Error('密钥不存在');
  return { ...secret };
}

export async function listConfigSecretVersionsApi(
  id: string,
): Promise<ConfigSecretVersion[]> {
  await mockDelay();
  return [...(secretVersions[id] ?? [])];
}

export async function listConfigSecretGrantsApi(
  id: string,
): Promise<ConfigSecretGrant[]> {
  await mockDelay();
  return secretGrants.filter((row) => row.secret_id === id && !row.revoked_at);
}

export async function listConfigSecretAccessesApi(
  id: string,
  _params: PageQuery = {},
): Promise<ConfigSecretAccess[]> {
  await mockDelay();
  const secret = secrets.find((row) => row.id === id);
  if (!secret) return [];
  return secretAccesses.filter((row) => row.secret_name === secret.name);
}

export async function rotateConfigSecretApi(
  id: string,
  payload: { reason: string },
): Promise<ConfigSecret> {
  await mockDelay();
  if (!payload.reason.trim()) throw new Error('请填写原因后再提交');
  const secret = secrets.find((row) => row.id === id);
  if (!secret) throw new Error('密钥不存在');
  const next = (secret.active_version ?? secret.version) + 1;
  const fingerprint = Math.random().toString(16).slice(2, 10);
  const versions = secretVersions[id] ?? (secretVersions[id] = []);
  for (const row of versions) {
    if (row.status === 'active') row.status = 'grace';
  }
  versions.unshift({
    algorithm: secret.algorithm,
    created_at: isoNow(),
    created_by: 'config-ops',
    fingerprint,
    status: 'active',
    version: next,
  });
  secret.active_version = next;
  secret.version += 1;
  secret.fingerprint = fingerprint;
  secret.updated_at = isoNow();
  secret.updated_by = 'config-ops';
  appendAudit({
    action: 'config.secret.rotate',
    actor: 'config-ops',
    result: 'success',
    summary: `轮换 ${secret.name}：${payload.reason}`,
    target: `${secret.env}/${secret.namespace}/${secret.name}`,
    trace_id: `tr-rot-${secret.id}`,
  });
  return { ...secret };
}

export async function createConfigSecretGrantApi(
  id: string,
  payload: { reason: string; service_identity: string },
): Promise<ConfigSecretGrant> {
  await mockDelay();
  if (!payload.service_identity.trim()) throw new Error('请填写服务身份');
  if (!payload.reason.trim()) throw new Error('请填写原因后再提交');
  const secret = secrets.find((row) => row.id === id);
  if (!secret) throw new Error('密钥不存在');
  const grant: ConfigSecretGrant = {
    created_at: isoNow(),
    created_by: 'config-ops',
    env: secret.env,
    id: allocateGrantId(),
    namespace: secret.namespace,
    permission: 'resolve',
    secret_id: id,
    service_identity: payload.service_identity.trim(),
  };
  secretGrants.unshift(grant);
  appendAudit({
    action: 'config.secret.grant',
    actor: 'config-ops',
    result: 'success',
    summary: `授权 ${secret.name} → ${grant.service_identity}`,
    target: `${secret.env}/${secret.namespace}/${secret.name}`,
    trace_id: `tr-grant-${grant.id}`,
  });
  return grant;
}

export async function revokeConfigSecretGrantApi(
  secretId: string,
  grantId: string,
): Promise<void> {
  await mockDelay();
  const grant = secretGrants.find(
    (row) => row.id === grantId && row.secret_id === secretId,
  );
  if (!grant) throw new Error('授权不存在');
  grant.revoked_at = isoNow();
}
