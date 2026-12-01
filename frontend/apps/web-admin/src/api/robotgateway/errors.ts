/**
 * 机器人网关表单校验的纯函数。
 *
 * 规则镜像后端而不是「看起来合理」：
 * - 证书指纹：`domain/device.go` 先 trim 再 ToLower，然后要求长度 64 且只含
 *   `0-9a-f`，所以大写输入后端能接受，前端只做提示与归一化。
 * - JWKS：`domain/keys.go` 要求可解析、`keys` 非空、每项有 `kid` 与 `kty`、
 *   `kid` 集合内唯一，且出现任何私钥成员（`d`/`p`/`q`/`dp`/`dq`/`qi`/`oth`/`k`）
 *   直接拒绝。
 *
 * 返回错误码而非文案：文案要按语言取 `$t()`（FE-20），纯函数不依赖 i18n。
 */

/** 证书指纹的校验结果码。 */
export type FingerprintIssue = 'empty' | 'format';

/** JWKS 文本的校验结果码。 */
export type JwksIssue =
  /** 含私钥成员；后端会整单拒绝。 */
  | 'duplicate-kid'
  | 'empty'
  | 'missing-kid'
  | 'missing-kty'
  | 'no-keys'
  | 'not-json'
  | 'private-member';

/** 私钥成员字段名；出现任一即不可作为公钥集提交。 */
const PRIVATE_KEY_MEMBERS = [
  'd',
  'p',
  'q',
  'dp',
  'dq',
  'qi',
  'oth',
  'k',
] as const;

const FINGERPRINT_PATTERN = /^[0-9a-f]{64}$/;

/** 归一化指纹：去空白并转小写，与后端存储口径一致。 */
export function normalizeFingerprint(input: string): string {
  return input.trim().toLowerCase();
}

/** 校验证书指纹（SHA-256 十六进制摘要）。 */
export function validateFingerprint(input: string): FingerprintIssue | null {
  const normalized = normalizeFingerprint(input);
  if (!normalized) {
    return 'empty';
  }
  return FINGERPRINT_PATTERN.test(normalized) ? null : 'format';
}

/**
 * 校验 JWKS 文本。
 *
 * 只做结构与「仅公钥」判定，不判断算法是否被网关支持——那属于网关侧能力，
 * 平台提前猜会与设备实际支持的算法清单不一致。
 */
export function validateJwksText(text: string): JwksIssue | null {
  const raw = text.trim();
  if (!raw) {
    return 'empty';
  }

  let document: unknown;
  try {
    document = JSON.parse(raw);
  } catch {
    return 'not-json';
  }

  if (!document || typeof document !== 'object') {
    return 'no-keys';
  }
  const keys = (document as { keys?: unknown }).keys;
  if (!Array.isArray(keys) || keys.length === 0) {
    return 'no-keys';
  }

  const seen = new Set<string>();
  for (const key of keys) {
    if (!key || typeof key !== 'object') {
      return 'no-keys';
    }
    const record = key as Record<string, unknown>;
    for (const member of PRIVATE_KEY_MEMBERS) {
      if (member in record) {
        return 'private-member';
      }
    }
    const kid = typeof record.kid === 'string' ? record.kid.trim() : '';
    if (!kid) {
      return 'missing-kid';
    }
    const kty = typeof record.kty === 'string' ? record.kty.trim() : '';
    if (!kty) {
      return 'missing-kty';
    }
    if (seen.has(kid)) {
      return 'duplicate-kid';
    }
    seen.add(kid);
  }
  return null;
}

/** 指纹缩写展示：默认保留前 12 位，避免表格被 64 字符撑开。 */
export function shortenFingerprint(input: string, length = 12): string {
  const normalized = normalizeFingerprint(input);
  if (normalized.length <= length) {
    return normalized;
  }
  return `${normalized.slice(0, length)}…`;
}
