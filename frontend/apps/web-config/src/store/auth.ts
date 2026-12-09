import { BIZ_CAPABILITIES } from '@vben/app-kernel';
import { createAuthStore } from '@vben/app-kernel/store';

import {
  completePasswordChangeApi,
  confirmMfaBindingSessionApi,
  disableMfaApi,
  getMyPermissionsApi,
  getUserInfoApi,
  loginApi,
  logoutApi,
  mfaSetupApi,
  mfaSetupSessionApi,
  mfaVerifyApi,
} from '#/api';

/**
 * 登录态：本应用关闭 MFA/改密，数据走 mock。
 * 复用 BIZ_CAPABILITIES（fail-closed），避免误开未实现流程。
 */
export const useAuthStore = createAuthStore({
  authApi: {
    completePasswordChangeApi,
    confirmMfaBindingSessionApi,
    disableMfaApi,
    getMyPermissionsApi,
    getUserInfoApi,
    loginApi,
    logoutApi,
    mfaSetupApi,
    mfaSetupSessionApi,
    mfaVerifyApi,
  },
  capabilities: BIZ_CAPABILITIES,
});
