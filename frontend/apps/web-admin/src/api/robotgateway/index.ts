import type {
  RobotDevice,
  RobotDeviceListData,
  RobotDeviceListParams,
  RobotDeviceRegisterPayload,
  RobotDeviceStatus,
  RobotDeviceVersion,
  RobotDeviceVersionListData,
  RobotDeviceVersionListParams,
  RobotDeviceVersionSummaryData,
  RobotKeySetRevokeResult,
  RobotKeySetStagePayload,
  RobotKeySetVersion,
  RobotKeySetVersionListData,
} from './types';

import { toPageQuery } from '../configcenter/types';
import { requestClient } from '../request';

const BASE = '/robots';

/** 查询设备列表。 */
export async function listRobotDevicesApi(
  params: RobotDeviceListParams = {},
): Promise<RobotDeviceListData> {
  return requestClient.get<RobotDeviceListData>(`${BASE}/devices`, {
    params: toPageQuery(params),
  });
}

/** 注册设备：绑定 robot_id、租户与证书指纹；重复登记返回 409。 */
export async function registerRobotDeviceApi(
  payload: RobotDeviceRegisterPayload,
): Promise<RobotDevice> {
  return requestClient.post<RobotDevice>(`${BASE}/devices`, payload);
}

/** 查询单台设备。 */
export async function getRobotDeviceApi(robotId: string): Promise<RobotDevice> {
  return requestClient.get<RobotDevice>(
    `${BASE}/devices/${encodeURIComponent(robotId)}`,
  );
}

/** 停用或启用设备。停用不删除记录、不清空公钥。 */
export async function setRobotDeviceStatusApi(
  robotId: string,
  status: RobotDeviceStatus,
): Promise<RobotDevice> {
  return requestClient.post<RobotDevice>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/status`,
    { status },
  );
}

/** 查询验签公钥版本；只返回版本与状态，不回显 JWKS。 */
export async function listRobotKeySetVersionsApi(
  robotId: string,
): Promise<RobotKeySetVersionListData> {
  return requestClient.get<RobotKeySetVersionListData>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/keys`,
  );
}

/**
 * 预置验签公钥。
 *
 * 返回的 `status` 决定提示文案：首版（该设备没有 active 版本）直接 `active`，
 * 轮换才停在 `provisioning` 等设备回执。
 */
export async function stageRobotKeySetApi(
  robotId: string,
  payload: RobotKeySetStagePayload,
): Promise<RobotKeySetVersion> {
  return requestClient.post<RobotKeySetVersion>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/keys`,
    payload,
  );
}

/** 全量吊销验签公钥（fail-closed，不可按版本回退）。 */
export async function revokeRobotKeySetApi(
  robotId: string,
): Promise<RobotKeySetRevokeResult> {
  return requestClient.delete<RobotKeySetRevokeResult>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/keys`,
  );
}

/** 查询单台设备的版本台账；设备尚未登录上报时返回 404。 */
export async function getRobotDeviceVersionApi(
  robotId: string,
): Promise<RobotDeviceVersion> {
  return requestClient.get<RobotDeviceVersion>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/version`,
  );
}

/** 分页查询版本台账。 */
export async function listRobotDeviceVersionsApi(
  params: RobotDeviceVersionListParams = {},
): Promise<RobotDeviceVersionListData> {
  return requestClient.get<RobotDeviceVersionListData>(`${BASE}/versions`, {
    params: toPageQuery(params),
  });
}

/** 查询固件版本分布（profile × firmware 计数）。 */
export async function getRobotDeviceVersionSummaryApi(): Promise<RobotDeviceVersionSummaryData> {
  return requestClient.get<RobotDeviceVersionSummaryData>(
    `${BASE}/versions/summary`,
  );
}

export * from './errors';
export * from './types';
