import { describe, expect, it } from 'vitest';

import {
  buildVersionsFilterQuery,
  isVersionsFilterQuerySame,
  pickItemId,
  queryText,
  resolveInitialEnv,
  resolveInitialNamespace,
  resolveNamespaceOrFallback,
} from '../filter-query';

const ENV_VALUES = new Set(['dev', 'local', 'prod', 'staging', 'test']);

describe('versions filter-query', () => {
  it('从 URL 恢复合法的 env / namespace / id', () => {
    const query = {
      env: 'staging',
      id: 'item-42',
      namespace: 'identity',
    };

    expect(resolveInitialEnv(query, ENV_VALUES)).toBe('staging');
    expect(resolveInitialNamespace(query)).toBe('identity');
    expect(queryText(query, 'id')).toBe('item-42');
  });

  it('非法 env 或缺省 namespace 时回退默认值', () => {
    expect(resolveInitialEnv({ env: 'unknown' }, ENV_VALUES)).toBe('dev');
    expect(resolveInitialEnv({}, ENV_VALUES)).toBe('dev');
    expect(resolveInitialNamespace({})).toBe('platform');
  });

  it('切换筛选时写出 env / namespace，并在有配置项时保留 id', () => {
    const next = buildVersionsFilterQuery(
      { env: 'dev', keyword: 'keep', namespace: 'platform' },
      { env: 'test', itemId: 'item-7', namespace: 'notification' },
    );

    expect(next).toEqual({
      env: 'test',
      id: 'item-7',
      keyword: 'keep',
      namespace: 'notification',
    });
    expect(
      isVersionsFilterQuerySame(next, {
        env: 'test',
        itemId: 'item-7',
        namespace: 'notification',
      }),
    ).toBe(true);
  });

  it('清空配置项时移除 id，避免残留无效书签', () => {
    const next = buildVersionsFilterQuery(
      { env: 'dev', id: 'item-old', namespace: 'platform' },
      { env: 'dev', namespace: 'identity' },
    );

    expect(next).toEqual({
      env: 'dev',
      namespace: 'identity',
    });
    expect('id' in next).toBe(false);
    expect(
      isVersionsFilterQuerySame(next, {
        env: 'dev',
        namespace: 'identity',
      }),
    ).toBe(true);
  });

  it('命名空间不在目录中时回退到目录首项', () => {
    const namespaces = [{ namespace: 'audit' }, { namespace: 'platform' }];

    expect(resolveNamespaceOrFallback('platform', namespaces)).toBe('platform');
    expect(resolveNamespaceOrFallback('missing', namespaces)).toBe('audit');
    expect(resolveNamespaceOrFallback('missing', [])).toBe('platform');
  });

  it('优先选中 URL 中仍存在的配置项 id', () => {
    expect(pickItemId('item-2', ['item-1', 'item-2'], 'item-1')).toBe('item-2');
    expect(pickItemId('gone', ['item-1', 'item-2'], 'item-2')).toBe('item-2');
    expect(pickItemId('gone', ['item-1', 'item-2'])).toBe('item-1');
    expect(pickItemId('gone', [])).toBeUndefined();
  });
});
