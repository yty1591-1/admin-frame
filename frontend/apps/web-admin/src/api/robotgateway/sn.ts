/** 从 robot_id / SN 提取型号段（品牌 2 位后的 3 位）。 */
export function extractModelCode(robotId: string): string {
  const normalized = String(robotId ?? '')
    .trim()
    .toUpperCase()
    .replaceAll(/[-_:\s]/g, '')
    .replaceAll(/[IL]/g, '1')
    .replaceAll('O', '0');
  if (normalized.length !== 16) {
    return '';
  }
  return normalized.slice(2, 5);
}

/** 设备是否已绑证（非空指纹）。 */
export function isCertificateBound(
  fingerprint: null | string | undefined,
): boolean {
  return Boolean(fingerprint && String(fingerprint).trim());
}

/** 列表生命周期：停用 > 待安装 > 已上线。 */
export type RobotLifecycle = 'disabled' | 'online' | 'pending_install';

export function deriveLifecycle(
  status: string,
  fingerprint: null | string | undefined,
): RobotLifecycle {
  if (status === 'disabled') {
    return 'disabled';
  }
  if (!isCertificateBound(fingerprint)) {
    return 'pending_install';
  }
  return 'online';
}
