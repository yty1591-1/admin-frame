import { describe, expect, it } from 'vitest';

import { getConfigOverviewApi, listConfigAuditsApi } from '../audit.mock';
import {
  listConfigDeclaredKeysApi,
  listConfigItemsApi,
  listConfigNamespacesApi,
  updateConfigItemValueApi,
} from '../items.mock';
import { listNamespaces } from '../mock-store';
import {
  cancelConfigReleaseApi,
  listConfigReleasesApi,
} from '../releases.mock';
import { listConfigSecretsApi } from '../secrets.mock';

function requireItem<T>(value: T | undefined, label: string): T {
  expect(value).toBeTruthy();
  if (!value) {
    throw new Error(`expected ${label}`);
  }
  return value;
}

describe('web-config mock configcenter api', () => {
  it('lists namespaces seeded from spec-inspired mock data', async () => {
    const data = await listConfigNamespacesApi();
    expect(data.total).toBeGreaterThan(0);
    expect(data.items.some((item) => item.namespace === 'platform')).toBe(true);
  });

  it('lists unique mock namespaces with display titles', () => {
    const namespaces = listNamespaces();
    const values = namespaces.map((item) => item.namespace);

    expect(new Set(values).size).toBe(values.length);
    expect(namespaces.every((item) => item.title.trim().length > 0)).toBe(true);
    expect(values).toEqual([
      'audit',
      'filestore',
      'iam',
      'identity',
      'notification',
      'platform',
      'robotgateway',
      'tenant',
    ]);
  });

  it('lists platform items and updates value with optimistic version', async () => {
    const listed = await listConfigItemsApi({
      env: 'dev',
      namespace: 'platform',
      page: 1,
      pageSize: 20,
    });
    expect(listed.total).toBeGreaterThan(0);
    const target = requireItem(
      listed.items.find((item) => item.key === 'http.retries'),
      'http.retries',
    );
    const prevVersion = target.current_version;
    const updated = await updateConfigItemValueApi(target.id, {
      expected_version: target.version,
      value: '5',
    });
    expect(updated.value).toBe('5');
    expect(updated.current_version).toBe(prevVersion + 1);
  });

  it('reads legacy bool strings and writes native JSON booleans', async () => {
    const listed = await listConfigItemsApi({
      env: 'dev',
      namespace: 'filestore',
      page: 1,
      pageSize: 20,
    });
    const target = requireItem(
      listed.items.find((item) => item.key === 'filestore.enabled'),
      'filestore.enabled',
    );
    expect(target.value_type).toBe('bool');
    expect(target.value === false || target.value === 'false').toBe(true);

    const updated = await updateConfigItemValueApi(target.id, {
      expected_version: target.version,
      value: true,
    });
    expect(updated.value).toBe(true);
    expect(typeof updated.value).toBe('boolean');
  });

  it('reads and writes native JSON for upgraded array/map/object keys', async () => {
    const platform = await listConfigItemsApi({
      env: 'dev',
      namespace: 'platform',
      page: 1,
      pageSize: 50,
    });
    const audience = requireItem(
      platform.items.find((item) => item.key === 'auth.jwt.audience'),
      'auth.jwt.audience',
    );
    expect(audience.value_type).toBe('array');
    expect(Array.isArray(audience.value)).toBe(true);

    const audienceUpdated = await updateConfigItemValueApi(audience.id, {
      expected_version: audience.version,
      value: ['admin', 'biz'],
    });
    expect(audienceUpdated.value).toEqual(['admin', 'biz']);

    const identity = await listConfigItemsApi({
      env: 'dev',
      namespace: 'identity',
      page: 1,
      pageSize: 50,
    });
    const roleMap = requireItem(
      identity.items.find(
        (item) => item.key === 'identity.scim.group_role_map',
      ),
      'identity.scim.group_role_map',
    );
    expect(roleMap.value_type).toBe('map');
    expect(roleMap.value).toEqual(
      expect.objectContaining({ Admins: 'role.admin' }),
    );
    const mapUpdated = await updateConfigItemValueApi(roleMap.id, {
      expected_version: roleMap.version,
      value: { Admins: 'role.admin', Ops: 'role.ops' },
    });
    expect(mapUpdated.value).toEqual({ Admins: 'role.admin', Ops: 'role.ops' });

    const endpoint = requireItem(
      platform.items.find((item) => item.key === 'demo.endpoint'),
      'demo.endpoint',
    );
    expect(endpoint.value_type).toBe('object');
    expect(endpoint.value).toEqual({ host: '127.0.0.1', port: 8080 });
    const objectUpdated = await updateConfigItemValueApi(endpoint.id, {
      expected_version: endpoint.version,
      value: { host: 'api.local', port: 9000 },
    });
    expect(objectUpdated.value).toEqual({ host: 'api.local', port: 9000 });
  });

  it('exposes composite constraints on declared catalog keys', async () => {
    const platformKeys = await listConfigDeclaredKeysApi('platform');
    const audience = platformKeys.items.find(
      (key) => key.key === 'auth.jwt.audience',
    );
    expect(audience?.value_type).toBe('array');
    expect(audience?.element_type).toBe('string');
    expect(audience?.unique_items).toBe(true);

    const demo = platformKeys.items.find((key) => key.key === 'demo.endpoint');
    expect(demo?.value_type).toBe('object');
    expect(demo?.object_fields?.map((field) => field.name)).toEqual([
      'host',
      'port',
    ]);

    const identityKeys = await listConfigDeclaredKeysApi('identity');
    const roleMap = identityKeys.items.find(
      (key) => key.key === 'identity.scim.group_role_map',
    );
    expect(roleMap?.value_type).toBe('map');
    expect(roleMap?.map_value_type).toBe('string');

    const filestoreKeys = await listConfigDeclaredKeysApi('filestore');
    const categories = filestoreKeys.items.find(
      (key) => key.key === 'filestore.allowed_categories',
    );
    expect(categories?.value_type).toBe('array');
    expect(categories?.unique_items).toBe(true);
  });

  it('lists all secrets when the namespace query exceeds a page', async () => {
    const data = await listConfigSecretsApi({
      all: true,
      env: 'dev',
      namespace: 'notification',
      page: 1,
      pageSize: 1,
    });
    expect(data.items.length).toBe(data.total);
    expect(data.items[0]?.fingerprint).toBeTruthy();
    expect(data.items[0]).not.toHaveProperty('plaintext');
  });

  it('cancels a draft release and records the cancellation reason', async () => {
    const listed = await listConfigReleasesApi({ page: 1, pageSize: 100 });
    const draft = requireItem(
      listed.items.find((release) => release.status === 'draft'),
      'draft release',
    );

    const cancelled = await cancelConfigReleaseApi(draft.id, {
      reason: '配置内容已过期',
    });
    expect(cancelled.status).toBe('cancelled');
    const audits = await listConfigAuditsApi({ page: 1, pageSize: 20 });
    expect(audits.items[0]?.action).toBe('config.change');
    expect(audits.items[0]?.summary).toContain('配置内容已过期');
  });

  it('rejects cancellation without a reason', async () => {
    await expect(
      cancelConfigReleaseApi('5', { reason: '   ' }),
    ).rejects.toThrow('请填写取消原因');
  });

  it('filters mock audit records by resource path and displays that path', async () => {
    const result = await listConfigAuditsApi({ resource: 'platform/R-1024' });
    expect(result.items[0]?.target).toBe('dev/platform/R-1024');
  });

  it('returns overview stats, releases and audits', async () => {
    const overview = await getConfigOverviewApi();
    expect(overview.item_total).toBeGreaterThan(0);
    const releases = await listConfigReleasesApi({ page: 1, pageSize: 10 });
    expect(releases.total).toBeGreaterThan(0);
    const audits = await listConfigAuditsApi({ page: 1, pageSize: 10 });
    expect(audits.total).toBeGreaterThan(0);
    expect(audits.actions.length).toBeGreaterThan(0);
  });
});
