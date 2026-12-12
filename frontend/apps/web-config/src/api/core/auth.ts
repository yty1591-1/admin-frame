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
    return (await mockModule()).loginApi(...args);
  }
  return realAuth.loginApi(...args);
}

export async function refreshTokenApi(
  ...args: Parameters<typeof realAuth.refreshTokenApi>
): ReturnType<typeof realAuth.refreshTokenApi> {
  if (useConfigMock()) {
    return (await mockModule()).refreshTokenApi(...args);
  }
  return realAuth.refreshTokenApi(...args);
}

export async function logoutApi(
  ...args: Parameters<typeof realAuth.logoutApi>
): ReturnType<typeof realAuth.logoutApi> {
  if (useConfigMock()) {
    return (await mockModule()).logoutApi(...args);
  }
  return realAuth.logoutApi(...args);
}

export async function getMyPermissionsApi(
  ...args: Parameters<typeof realAuth.getMyPermissionsApi>
): ReturnType<typeof realAuth.getMyPermissionsApi> {
  if (useConfigMock()) {
    return (await mockModule()).getMyPermissionsApi(...args);
  }
  return realAuth.getMyPermissionsApi(...args);
}

export async function getAccessCodesApi(
  ...args: Parameters<typeof realAuth.getAccessCodesApi>
): ReturnType<typeof realAuth.getAccessCodesApi> {
  if (useConfigMock()) {
    return (await mockModule()).getAccessCodesApi(...args);
  }
  return realAuth.getAccessCodesApi(...args);
}

export async function completePasswordChangeApi(
  ...args: Parameters<typeof realAuth.completePasswordChangeApi>
): ReturnType<typeof realAuth.completePasswordChangeApi> {
  if (useConfigMock()) {
    return (await mockModule()).completePasswordChangeApi(...args);
  }
  return realAuth.completePasswordChangeApi(...args);
}

export async function changePasswordApi(
  ...args: Parameters<typeof realAuth.changePasswordApi>
): ReturnType<typeof realAuth.changePasswordApi> {
  if (useConfigMock()) {
    return (await mockModule()).changePasswordApi(...args);
  }
  return realAuth.changePasswordApi(...args);
}

export async function mfaSetupApi(
  ...args: Parameters<typeof realAuth.mfaSetupApi>
): ReturnType<typeof realAuth.mfaSetupApi> {
  if (useConfigMock()) {
    return (await mockModule()).mfaSetupApi(...args);
  }
  return realAuth.mfaSetupApi(...args);
}

export async function mfaSetupSessionApi(
  ...args: Parameters<typeof realAuth.mfaSetupSessionApi>
): ReturnType<typeof realAuth.mfaSetupSessionApi> {
  if (useConfigMock()) {
    return (await mockModule()).mfaSetupSessionApi(...args);
  }
  return realAuth.mfaSetupSessionApi(...args);
}

export async function mfaVerifyApi(
  ...args: Parameters<typeof realAuth.mfaVerifyApi>
): ReturnType<typeof realAuth.mfaVerifyApi> {
  if (useConfigMock()) {
    return (await mockModule()).mfaVerifyApi(...args);
  }
  return realAuth.mfaVerifyApi(...args);
}

export async function confirmMfaBindingSessionApi(
  ...args: Parameters<typeof realAuth.confirmMfaBindingSessionApi>
): ReturnType<typeof realAuth.confirmMfaBindingSessionApi> {
  if (useConfigMock()) {
    return (await mockModule()).confirmMfaBindingSessionApi(...args);
  }
  return realAuth.confirmMfaBindingSessionApi(...args);
}

export async function disableMfaApi(
  ...args: Parameters<typeof realAuth.disableMfaApi>
): ReturnType<typeof realAuth.disableMfaApi> {
  if (useConfigMock()) {
    return (await mockModule()).disableMfaApi(...args);
  }
  return realAuth.disableMfaApi(...args);
}

export async function listMySessionsApi(
  ...args: Parameters<typeof realAuth.listMySessionsApi>
): ReturnType<typeof realAuth.listMySessionsApi> {
  if (useConfigMock()) {
    return (await mockModule()).listMySessionsApi(...args);
  }
  return realAuth.listMySessionsApi(...args);
}

export async function revokeMySessionApi(
  ...args: Parameters<typeof realAuth.revokeMySessionApi>
): ReturnType<typeof realAuth.revokeMySessionApi> {
  if (useConfigMock()) {
    return (await mockModule()).revokeMySessionApi(...args);
  }
  return realAuth.revokeMySessionApi(...args);
}

export async function revokeAllMySessionsApi(
  ...args: Parameters<typeof realAuth.revokeAllMySessionsApi>
): ReturnType<typeof realAuth.revokeAllMySessionsApi> {
  if (useConfigMock()) {
    return (await mockModule()).revokeAllMySessionsApi(...args);
  }
  return realAuth.revokeAllMySessionsApi(...args);
}
