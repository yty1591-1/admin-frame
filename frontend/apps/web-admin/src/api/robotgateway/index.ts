import type {
  RobotControlActionCatalogData,
  RobotControlActionPayload,
  RobotControlActionResult,
  RobotControlSession,
  RobotControlTelemetry,
  RobotDevice,
  RobotDeviceListData,
  RobotDeviceListParams,
  RobotDeviceModelListData,
  RobotDeviceRegisterPayload,
  RobotDeviceStatus,
  RobotDeviceStatusResult,
  RobotDeviceVersion,
  RobotDeviceVersionListData,
  RobotDeviceVersionListParams,
  RobotDeviceVersionSummaryData,
  RobotInstallLink,
  RobotInstallStatus,
  RobotKeySetRevokeResult,
  RobotKeySetStagePayload,
  RobotKeySetVersion,
  RobotKeySetVersionListData,
} from './types';

import { toPageQuery } from '../configcenter/types';
import { requestClient } from '../request';

const BASE = '/robots';

/** 查询型号目录（发号用，只读）。 */
export async function listRobotModelsApi(): Promise<RobotDeviceModelListData> {
  return requestClient.get<RobotDeviceModelListData>(`${BASE}/models`);
}

/** 查询设备列表。 */
export async function listRobotDevicesApi(
  params: RobotDeviceListParams = {},
): Promise<RobotDeviceListData> {
  return requestClient.get<RobotDeviceListData>(`${BASE}/devices`, {
    params: toPageQuery(params),
  });
}

/** 发号登记（model_code）或过渡期显式 SN 登记。 */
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

/** 停用或启用设备。停用不删除记录、不清空公钥；停用时返回 tunnel_disconnect。 */
export async function setRobotDeviceStatusApi(
  robotId: string,
  status: RobotDeviceStatus,
): Promise<RobotDeviceStatusResult> {
  return requestClient.post<RobotDeviceStatusResult>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/status`,
    { status },
  );
}

/** 签发一次性安装链接；返回的 URL 含明文 token，仅展示一次。 */
export async function createRobotInstallLinkApi(
  robotId: string,
  ttlSeconds?: number,
): Promise<RobotInstallLink> {
  return requestClient.post<RobotInstallLink>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/install-links`,
    ttlSeconds ? { ttl_seconds: ttlSeconds } : {},
  );
}

/** 查询安装引导状态（绑证、最近链接、最近进度；无 token）。 */
export async function getRobotInstallStatusApi(
  robotId: string,
): Promise<RobotInstallStatus> {
  return requestClient.get<RobotInstallStatus>(
    `${BASE}/devices/${encodeURIComponent(robotId)}/install-status`,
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

/** 查询设备登记与隧道会话状态；不创建订阅，也不执行控制操作。 */
export async function getRobotControlSessionApi(
  robotId: string,
): Promise<RobotControlSession> {
  return requestClient.get<RobotControlSession>(
    `${BASE}/${encodeURIComponent(robotId)}/control/session`,
  );
}

/** 查询封闭动作目录（含 available / danger_level）。 */
export async function listRobotControlActionsApi(
  robotId: string,
): Promise<RobotControlActionCatalogData> {
  return requestClient.get<RobotControlActionCatalogData>(
    `${BASE}/${encodeURIComponent(robotId)}/control/actions`,
  );
}

/** 读取会话当前声明的白名单遥测并续订本登录会话的短租约。 */
export async function getRobotControlTelemetryApi(
  robotId: string,
  topics: string[],
  leaseId: string,
): Promise<RobotControlTelemetry> {
  return requestClient.get<RobotControlTelemetry>(
    `${BASE}/${encodeURIComponent(robotId)}/control/telemetry`,
    { params: { topics: topics.join(','), lease_id: leaseId } },
  );
}

/** 释放当前登录会话持有的遥测订阅租约。 */
export async function releaseRobotControlTelemetryApi(
  robotId: string,
  topics: string[],
  leaseId: string,
): Promise<void> {
  await requestClient.delete(
    `${BASE}/${encodeURIComponent(robotId)}/control/telemetry`,
    { params: { topics: topics.join(','), lease_id: leaseId } },
  );
}

/** 执行固定目录中的 admin 机器人动作。写请求由 requestClient 注入幂等键。 */
export async function executeRobotControlActionApi(
  robotId: string,
  payload: RobotControlActionPayload,
): Promise<RobotControlActionResult> {
  return requestClient.post<RobotControlActionResult>(
    `${BASE}/${encodeURIComponent(robotId)}/control/actions`,
    payload,
  );
}

export * from './errors';
export * from './sn';
export * from './types';
