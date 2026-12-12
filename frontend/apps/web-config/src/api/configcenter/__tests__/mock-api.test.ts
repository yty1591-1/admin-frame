import { describe, expect, it } from 'vitest';

import {
  getConfigOverviewApi,
  listConfigAuditsApi,
} from '../audit.mock';
import {
  listConfigDeclaredKeysApi,
  listConfigItemsApi,
  listConfigNamespacesApi,
  updateConfigItemValueApi,
} from '../items.mock';
import { listConfigReleasesApi } from '../releases.mock';
import { listConfigSecretsApi } from '../secrets.mock';

describe('web-config mock configcenter api', () => {
  it('lists namespaces seeded from spec-inspired mock data', async () => {
    const data = await listConfigNamespacesApi();
    expect(data.total).toBeGreaterThan(0);
    expect(data.items.some((item) => item.namespace === 'platform')).toBe(true);
  });

  it('lists platform items and updates value with optimistic version', async () => {
    const listed = await listConfigItemsApi({
      env: 'dev',
      namespace: 'platform',
      page: 1,
      pageSize: 20,
    });
    expect(listed.total).toBeGreaterThan(0);
    const target = listed.items.find((item) => item.key === 'http.retries');
    expect(target).toBeTruthy();
    const prevVersion = target!.current_version;
    const updated = await updateConfigItemValueApi(target!.id, {
      expected_version: target!.version,
      value: '5',
    });
    expect(updated.value).toBe('5');
    expect(updated.current_version).toBe(prevVersion + 1);
  });

  it('reads and writes native JSON for upgraded array/map/object keys', async () => {
    const platform = await listConfigItemsApi({
      env: 'dev',
      namespace: 'platform',
      page: 1,
      pageSize: 50,
    });
    const audience = platform.items.find((item) => item.key === 'auth.jwt.audience');
    expect(audience?.value_type).toBe('array');
    expect(Array.isArray(audience?.value)).toBe(true);

    const audienceUpdated = await updateConfigItemValueApi(audience!.id, {
      expected_version: audience!.version,
      value: ['admin', 'biz'],
    });
    expect(audienceUpdated.value).toEqual(['admin', 'biz']);

    const identity = await listConfigItemsApi({
      env: 'dev',
      namespace: 'identity',
      page: 1,
      pageSize: 50,
    });
    const roleMap = identity.items.find(
      (item) => item.key === 'identity.scim.group_role_map',
    );
    expect(roleMap?.value_type).toBe('map');
    expect(roleMap?.value).toEqual(
      expect.objectContaining({ Admins: 'role.admin' }),
    );
    const mapUpdated = await updateConfigItemValueApi(roleMap!.id, {
      expected_version: roleMap!.version,
      value: { Admins: 'role.admin', Ops: 'role.ops' },
    });
    expect(mapUpdated.value).toEqual({ Admins: 'role.admin', Ops: 'role.ops' });

    const endpoint = platform.items.find((item) => item.key === 'demo.endpoint');
    expect(endpoint?.value_type).toBe('object');
    expect(endpoint?.value).toEqual({ host: '127.0.0.1', port: 8080 });
    const objectUpdated = await updateConfigItemValueApi(endpoint!.id, {
      expected_version: endpoint!.version,
      value: { host: 'api.local', port: 9000 },
    });
    expect(objectUpdated.value).toEqual({ host: 'api.local', port: 9000 });
  });

  it('exposes composite constraints on declared catalog keys', async () => {
    const platformKeys = await listConfigDeclaredKeysApi('platform');
    const audience = platformKeys.items.find((key) => key.key === 'auth.jwt.audience');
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

  it('lists secrets without plaintext values', async () => {
    const data = await listConfigSecretsApi({
      env: 'dev',
      namespace: 'notification',
    });
    expect(data.total).toBeGreaterThan(0);
    expect(data.items[0]?.fingerprint).toBeTruthy();
    expect(data.items[0]).not.toHaveProperty('plaintext');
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
