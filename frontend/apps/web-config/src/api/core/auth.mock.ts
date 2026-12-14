import type {
  LoginOutcome,
  MfaSetupData,
  SubjectPermissions,
  TokenPairVM,
} from '@vben/app-kernel/api/core/auth';
import type { RequestClientConfig } from '@vben/request';

export * from '@vben/app-kernel/api/core/auth';

const MOCK_PERMISSIONS = [
  'config:read',
  'config:write',
  'config:publish',
  'config:secret:read',
  'config:secret:write',
] as const;

function mockTokens(subject = 'config-ops'): TokenPairVM {
  return {
    accessToken: `mock-access.${subject}.${Date.now()}`,
    refreshToken: `mock-refresh.${subject}.${Date.now()}`,
  };
}

async function wait(ms = 180) {
  await new Promise((resolve) => setTimeout(resolve, ms));
}

/** 密码登录：任意非空账号密码均可进入（本地 mock）。 */
export async function loginApi(data: {
  password: string;
  username: string;
}): Promise<LoginOutcome> {
  await wait();
  if (!data.username.trim() || !data.password) {
    throw new Error('请输入账号和密码');
  }
  return { kind: 'token', tokens: mockTokens(data.username.trim()) };
}

export async function refreshTokenApi(
  _refreshToken: string,
): Promise<TokenPairVM> {
  await wait(80);
  return mockTokens();
}

export async function logoutApi(_accessToken?: null | string): Promise<void> {
  await wait(50);
}

export async function getMyPermissionsApi(): Promise<SubjectPermissions> {
  await wait(80);
  return {
    channel: 'admin',
    data_scopes: [],
    generated_at: new Date().toISOString(),
    permissions: [...MOCK_PERMISSIONS],
    roles: ['config-admin'],
    snapshot_version: 1,
    subject_id: 'subj-config-ops',
    subject_type: 'user',
  };
}

export async function getAccessCodesApi(): Promise<string[]> {
  const permissions = await getMyPermissionsApi();
  return permissions.permissions;
}

export async function completePasswordChangeApi(_params: {
  newPassword: string;
  ticket: string;
}): Promise<LoginOutcome> {
  throw new Error('本应用未启用强制改密');
}

export async function changePasswordApi(_params: {
  accessToken?: null | string;
  newPassword: string;
  oldPassword: string;
}): Promise<void> {
  throw new Error('本应用未启用改密');
}

export async function mfaSetupApi(_setupTicket: string): Promise<MfaSetupData> {
  throw new Error('本应用未启用 MFA');
}

export async function mfaSetupSessionApi(): Promise<MfaSetupData> {
  throw new Error('本应用未启用 MFA');
}

export async function mfaVerifyApi(_params: {
  code: string;
  mfaSetupTicket?: string;
  mfaTicket?: string;
}): Promise<TokenPairVM> {
  throw new Error('本应用未启用 MFA');
}

export async function confirmMfaBindingSessionApi(
  _code: string,
  _accessToken?: null | string,
): Promise<void> {
  throw new Error('本应用未启用 MFA');
}

export async function disableMfaApi(
  _code: string,
  _accessToken?: null | string,
): Promise<void> {
  throw new Error('本应用未启用 MFA');
}

export async function listMySessionsApi(
  _params: { cursor?: string; limit?: number } = {},
  _config?: Omit<RequestClientConfig, 'params'>,
) {
  await wait(80);
  return {
    items: [],
    next_cursor: '',
  };
}

export async function revokeMySessionApi(
  _id: string,
  _config?: RequestClientConfig,
): Promise<void> {
  await wait(50);
}

export async function revokeAllMySessionsApi(
  _config?: RequestClientConfig,
): Promise<void> {
  await wait(50);
}
