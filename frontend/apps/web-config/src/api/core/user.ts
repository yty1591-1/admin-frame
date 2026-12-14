import type { RequestClientConfig } from '@vben/request';
import type { UserInfo } from '@vben/types';

import { preferences } from '@vben/preferences';

import { requestClient } from '#/api/request';

import { useConfigMock } from '../configcenter/mode';

/** GET /admin/v1/me 的响应（api/openapi/schemas/admin/me.yaml#MeView）。 */
export interface MeView {
  channel: 'admin' | 'biz';
  /**
   * 展示昵称；服务端始终返回，空串表示未设置。
   *
   * 前端统一用 `display_name || subject` 展示，避免出现空白身份卡。
   */
  display_name: string;
  /** 是否已设置密码凭据。 */
  has_password: boolean;
  merchant_id: string;
  mfa_enabled: boolean;
  /** 管理员重置密码后尚未改密时为 true。 */
  must_change_password: boolean;
  /** 最近一次改密时间；从未改密时后端省略该字段。 */
  password_updated_at?: string;
  /** 是否已绑定手机凭据；号码本身不可回显。 */
  phone_bound: boolean;
  status: 'active' | 'disabled' | 'locked' | 'pending';
  subject: string;
  subject_id: string;
  token_version: number;
}

/**
 * 获取当前登录主体资料。
 *
 * 只含身份域字段；角色与权限由 /iam/me/permissions 提供。
 */
export async function getMeApi(config?: RequestClientConfig): Promise<MeView> {
  if (useConfigMock()) {
    const api = await import('./user.mock');
    return api.getMeApi(config);
  }
  return requestClient.get<MeView>('/me', config);
}

/**
 * 更新当前登录主体资料（`PATCH /admin/v1/me`）。
 *
 * 仅支持展示昵称：传空串表示清除，服务端返回更新后的完整资料。
 */
export async function updateMyProfileApi(
  data: { display_name: string },
  config?: RequestClientConfig,
): Promise<MeView> {
  if (useConfigMock()) {
    const api = await import('./user.mock');
    return api.updateMyProfileApi(data, config);
  }
  return requestClient.request<MeView>('/me', {
    ...config,
    data,
    method: 'PATCH',
  });
}

export async function getUserInfoApi(): Promise<UserInfo> {
  if (useConfigMock()) {
    const api = await import('./user.mock');
    return api.getUserInfoApi();
  }
  const me = await getMeApi();
  const name = me.display_name || me.subject;
  // 本端无 /dashboard；避免偏好缓存残留把登录后落到 404。
  const homePath =
    preferences.app.defaultHomePath === '/dashboard'
      ? '/configcenter/overview'
      : preferences.app.defaultHomePath || '/configcenter/overview';
  return {
    avatar: '',
    desc: '',
    homePath,
    realName: name,
    roles: [],
    token: '',
    userId: me.subject_id,
    username: me.subject,
  };
}
