import type { RequestClientConfig } from '@vben/request';
import type { UserInfo } from '@vben/types';

import { preferences } from '@vben/preferences';

/** mock 主体资料 */
export interface MeView {
  channel: 'admin' | 'biz';
  display_name: string;
  has_password: boolean;
  merchant_id: string;
  mfa_enabled: boolean;
  must_change_password: boolean;
  password_updated_at?: string;
  phone_bound: boolean;
  status: 'active' | 'disabled' | 'locked' | 'pending';
  subject: string;
  subject_id: string;
  token_version: number;
}

let displayName = '配置运营';

export async function getMeApi(_config?: RequestClientConfig): Promise<MeView> {
  await new Promise((resolve) => setTimeout(resolve, 60));
  return {
    channel: 'admin',
    display_name: displayName,
    has_password: true,
    merchant_id: '',
    mfa_enabled: false,
    must_change_password: false,
    phone_bound: false,
    status: 'active',
    subject: 'config-ops',
    subject_id: 'subj-config-ops',
    token_version: 1,
  };
}

export async function updateMyProfileApi(
  data: { display_name: string },
  _config?: RequestClientConfig,
): Promise<MeView> {
  displayName = data.display_name;
  return getMeApi();
}

export async function getUserInfoApi(): Promise<UserInfo> {
  const me = await getMeApi();
  const name = me.display_name || me.subject;
  return {
    avatar: '',
    desc: '配置中心 mock 账号',
    homePath: preferences.app.defaultHomePath,
    realName: name,
    roles: ['config-admin'],
    token: '',
    userId: me.subject_id,
    username: me.subject,
  };
}
