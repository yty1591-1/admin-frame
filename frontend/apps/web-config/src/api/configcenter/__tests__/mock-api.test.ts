import { describe, expect, it } from 'vitest';

import {
  getConfigOverviewApi,
  listConfigAuditsApi,
} from '../audit.mock';
import {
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
