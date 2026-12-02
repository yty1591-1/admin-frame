import { describe, expect, it } from 'vitest';

import {
  normalizeFingerprint,
  shortenFingerprint,
  validateFingerprint,
  validateJwksText,
} from '../robotgateway/errors';

const VALID_FP =
  '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef';

function jwks(keys: unknown[]): string {
  return JSON.stringify({ keys });
}

describe('validateFingerprint', () => {
  it('接受 64 位小写十六进制', () => {
    expect(validateFingerprint(VALID_FP)).toBeNull();
  });

  it('接受大写与首尾空白（后端会 trim + ToLower）', () => {
    expect(validateFingerprint(`  ${VALID_FP.toUpperCase()}  `)).toBeNull();
  });

  it('空输入与纯空白报 empty', () => {
    expect(validateFingerprint('')).toBe('empty');
    expect(validateFingerprint('   ')).toBe('empty');
  });

  it('长度不足或超长报 format', () => {
    expect(validateFingerprint(VALID_FP.slice(0, 63))).toBe('format');
    expect(validateFingerprint(`${VALID_FP}00`)).toBe('format');
  });

  it('含非十六进制字符报 format', () => {
    expect(validateFingerprint('z'.repeat(64))).toBe('format');
    expect(validateFingerprint(VALID_FP.replace('0', ':'))).toBe('format');
  });
});

describe('normalizeFingerprint / shortenFingerprint', () => {
  it('归一化为小写无空白', () => {
    expect(normalizeFingerprint(` ${VALID_FP.toUpperCase()}\n`)).toBe(VALID_FP);
  });

  it('缩写默认保留 12 位并加省略号', () => {
    expect(shortenFingerprint(VALID_FP)).toBe('0123456789ab…');
  });

  it('短于阈值时原样返回', () => {
    expect(shortenFingerprint('abc', 12)).toBe('abc');
  });
});

describe('validateJwksText', () => {
  const okKey = { kid: 'k1', kty: 'EC', crv: 'P-256', x: 'x', y: 'y' };

  it('接受合法公钥集', () => {
    expect(validateJwksText(jwks([okKey]))).toBeNull();
  });

  it('接受多把 kid 不同的公钥', () => {
    expect(validateJwksText(jwks([okKey, { ...okKey, kid: 'k2' }]))).toBeNull();
  });

  it('空输入报 empty', () => {
    expect(validateJwksText('   ')).toBe('empty');
  });

  it('非 JSON 报 not-json', () => {
    expect(validateJwksText('{"keys": [')).toBe('not-json');
  });

  it('缺 keys 或 keys 为空数组报 no-keys', () => {
    expect(validateJwksText('{}')).toBe('no-keys');
    expect(validateJwksText(jwks([]))).toBe('no-keys');
    expect(validateJwksText('[]')).toBe('no-keys');
  });

  it('缺 kid 报 missing-kid', () => {
    expect(validateJwksText(jwks([{ kty: 'EC' }]))).toBe('missing-kid');
    expect(validateJwksText(jwks([{ ...okKey, kid: '  ' }]))).toBe(
      'missing-kid',
    );
  });

  it('缺 kty 报 missing-kty', () => {
    expect(validateJwksText(jwks([{ kid: 'k1' }]))).toBe('missing-kty');
  });

  it.each(['d', 'p', 'q', 'dp', 'dq', 'qi', 'oth', 'k'])(
    '含私钥成员 %s 报 private-member',
    (member) => {
      expect(validateJwksText(jwks([{ ...okKey, [member]: 'secret' }]))).toBe(
        'private-member',
      );
    },
  );

  it('kid 重复报 duplicate-kid', () => {
    expect(validateJwksText(jwks([okKey, { ...okKey }]))).toBe('duplicate-kid');
  });
});
