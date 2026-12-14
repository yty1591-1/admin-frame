import { ADMIN_CAPABILITIES } from '@vben/app-kernel';
import { createAuthApi } from '@vben/app-kernel/api/core/auth';

import { baseRequestClient, requestClient } from '#/api/request';

import { useConfigMock } from '../configcenter/mode';

export * from '@vben/app-kernel/api/core/auth';

const realAuth = createAuthApi({
  baseRequestClient,
  capabilities: ADMIN_CAPABILITIES,
  requestClient,
});

async function mockModule() {
  return import('./auth.mock');
}

/**
 * 认证 API：默认走 config-api 控制台 /admin/v1；
 * `VITE_USE_MOCK=true` 时回退本地 mock（任意账号密码可登录）。
 */
export async function loginApi(
  ...args: Parameters<typeof realAuth.loginApi>
): ReturnType<typeof realAuth.loginApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.loginApi(...args);
  }
  return realAuth.loginApi(...args);
}

export async function refreshTokenApi(
  ...args: Parameters<typeof realAuth.refreshTokenApi>
): ReturnType<typeof realAuth.refreshTokenApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.refreshTokenApi(...args);
  }
  return realAuth.refreshTokenApi(...args);
}

export async function logoutApi(
  ...args: Parameters<typeof realAuth.logoutApi>
): ReturnType<typeof realAuth.logoutApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.logoutApi(...args);
  }
  return realAuth.logoutApi(...args);
}

export async function getMyPermissionsApi(
  ...args: Parameters<typeof realAuth.getMyPermissionsApi>
): ReturnType<typeof realAuth.getMyPermissionsApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.getMyPermissionsApi(...args);
  }
  return realAuth.getMyPermissionsApi(...args);
}

export async function getAccessCodesApi(
  ...args: Parameters<typeof realAuth.getAccessCodesApi>
): ReturnType<typeof realAuth.getAccessCodesApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.getAccessCodesApi(...args);
  }
  return realAuth.getAccessCodesApi(...args);
}

export async function completePasswordChangeApi(
  ...args: Parameters<typeof realAuth.completePasswordChangeApi>
): ReturnType<typeof realAuth.completePasswordChangeApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.completePasswordChangeApi(...args);
  }
  return realAuth.completePasswordChangeApi(...args);
}

export async function changePasswordApi(
  ...args: Parameters<typeof realAuth.changePasswordApi>
): ReturnType<typeof realAuth.changePasswordApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.changePasswordApi(...args);
  }
  return realAuth.changePasswordApi(...args);
}

export async function mfaSetupApi(
  ...args: Parameters<typeof realAuth.mfaSetupApi>
): ReturnType<typeof realAuth.mfaSetupApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.mfaSetupApi(...args);
  }
  return realAuth.mfaSetupApi(...args);
}

export async function mfaSetupSessionApi(
  ...args: Parameters<typeof realAuth.mfaSetupSessionApi>
): ReturnType<typeof realAuth.mfaSetupSessionApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.mfaSetupSessionApi(...args);
  }
  return realAuth.mfaSetupSessionApi(...args);
}

export async function mfaVerifyApi(
  ...args: Parameters<typeof realAuth.mfaVerifyApi>
): ReturnType<typeof realAuth.mfaVerifyApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.mfaVerifyApi(...args);
  }
  return realAuth.mfaVerifyApi(...args);
}

export async function confirmMfaBindingSessionApi(
  ...args: Parameters<typeof realAuth.confirmMfaBindingSessionApi>
): ReturnType<typeof realAuth.confirmMfaBindingSessionApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.confirmMfaBindingSessionApi(...args);
  }
  return realAuth.confirmMfaBindingSessionApi(...args);
}

export async function disableMfaApi(
  ...args: Parameters<typeof realAuth.disableMfaApi>
): ReturnType<typeof realAuth.disableMfaApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.disableMfaApi(...args);
  }
  return realAuth.disableMfaApi(...args);
}

export async function listMySessionsApi(
  ...args: Parameters<typeof realAuth.listMySessionsApi>
): ReturnType<typeof realAuth.listMySessionsApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.listMySessionsApi(...args);
  }
  return realAuth.listMySessionsApi(...args);
}

export async function revokeMySessionApi(
  ...args: Parameters<typeof realAuth.revokeMySessionApi>
): ReturnType<typeof realAuth.revokeMySessionApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.revokeMySessionApi(...args);
  }
  return realAuth.revokeMySessionApi(...args);
}

export async function revokeAllMySessionsApi(
  ...args: Parameters<typeof realAuth.revokeAllMySessionsApi>
): ReturnType<typeof realAuth.revokeAllMySessionsApi> {
  if (useConfigMock()) {
    const api = await mockModule();
    return api.revokeAllMySessionsApi(...args);
  }
  return realAuth.revokeAllMySessionsApi(...args);
}
