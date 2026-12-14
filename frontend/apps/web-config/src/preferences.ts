import {
  defineOverridesPreferences,
  preferences,
  updatePreferences,
} from '@vben/preferences';

/**
 * 品牌静态资源地址。
 *
 * 基于 `VITE_BASE` 拼接，保证子路径部署时资源仍可命中；
 * 资源位于 app 的 `public/brand/`，不走外网 CDN。
 */
const LOGO_URL = `${import.meta.env.BASE_URL}brand/logo.svg`;
const AVATAR_URL = `${import.meta.env.BASE_URL}brand/avatar.svg`;

/**
 * 应用配置
 *
 * 本应用为配置中心独立端：菜单由前端 route modules 定义，数据默认走 mock。
 * 顶栏收敛：隐藏全局搜索、偏好面板、通知；保留深色模式 / 语言 / 时区 / 全屏。
 */
export const overridesPreferences = defineOverridesPreferences({
  app: {
    name: import.meta.env.VITE_APP_TITLE,
    defaultHomePath: '/configcenter/overview',
    defaultAvatar: AVATAR_URL,
    accessMode: 'frontend',
    enablePreferences: false,
    enableRefreshToken: true,
  },
  logo: {
    source: LOGO_URL,
  },
  copyright: {
    companyName: 'Admin Frame',
    companySiteLink: '',
    date: '2026',
    icp: '',
    icpLink: '',
  },
  shortcutKeys: {
    globalSearch: false,
    globalPreferences: false,
  },
  widget: {
    globalSearch: false,
    notification: false,
  },
});

/**
 * 迁移本机残留的偏好 / 演示登录态。
 *
 * 偏好缓存优先于 overrides，因此顶栏收敛项需在此强制写回，避免旧缓存继续展示。
 */
export function migrateLegacyBrandAssets() {
  const currentLogo = preferences.logo.source ?? '';
  const currentAvatar = preferences.app.defaultAvatar ?? '';
  const usesRemoteAsset =
    currentLogo.includes('unpkg.com') || currentAvatar.includes('unpkg.com');
  const needsAccessModeFix = preferences.app.accessMode !== 'frontend';
  const needsRefreshTokenFix = preferences.app.enableRefreshToken !== true;
  const needsHomeFix =
    preferences.app.defaultHomePath !== '/configcenter/overview';
  const needsHeaderTrim =
    preferences.app.enablePreferences !== false ||
    preferences.widget.globalSearch !== false ||
    preferences.widget.notification !== false ||
    preferences.widget.themeToggle !== true ||
    preferences.widget.languageToggle !== true ||
    preferences.widget.fullscreen !== true ||
    preferences.widget.timezone !== true ||
    preferences.shortcutKeys.globalSearch !== false ||
    preferences.shortcutKeys.globalPreferences !== false;

  if (
    usesRemoteAsset ||
    needsAccessModeFix ||
    needsRefreshTokenFix ||
    needsHomeFix ||
    needsHeaderTrim
  ) {
    updatePreferences({
      app: {
        ...(usesRemoteAsset ? { defaultAvatar: AVATAR_URL } : {}),
        ...(needsAccessModeFix ? { accessMode: 'frontend' } : {}),
        enablePreferences: false,
        ...(needsRefreshTokenFix ? { enableRefreshToken: true } : {}),
        ...(needsHomeFix ? { defaultHomePath: '/configcenter/overview' } : {}),
      },
      ...(usesRemoteAsset ? { logo: { source: LOGO_URL } } : {}),
      shortcutKeys: {
        globalSearch: false,
        globalPreferences: false,
      },
      widget: {
        fullscreen: true,
        globalSearch: false,
        languageToggle: true,
        notification: false,
        themeToggle: true,
        timezone: true,
      },
    });
  }

  clearLegacyMockAccessToken();
}

function clearLegacyMockAccessToken() {
  if (typeof localStorage === 'undefined') {
    return;
  }
  for (let index = localStorage.length - 1; index >= 0; index -= 1) {
    const key = localStorage.key(index);
    if (!key || !key.includes('-core-access')) {
      continue;
    }
    try {
      const raw = localStorage.getItem(key);
      if (!raw) {
        continue;
      }
      const parsed = JSON.parse(raw) as {
        accessToken?: string;
        value?: { accessToken?: string };
      };
      const token = parsed.accessToken ?? parsed.value?.accessToken;
      if (!token || !isVbenMockAccessToken(token)) {
        continue;
      }
      localStorage.removeItem(key);
    } catch {
      localStorage.removeItem(key);
    }
  }
}

function isVbenMockAccessToken(token: string): boolean {
  const parts = token.split('.');
  if (parts.length < 2 || !parts[1]) {
    return false;
  }
  try {
    const json =
      typeof atob === 'function'
        ? atob(parts[1].replaceAll('-', '+').replaceAll('_', '/'))
        : '';
    const payload = JSON.parse(json) as {
      password?: string;
      username?: string;
    };
    return payload.username === 'vben' && payload.password === '123456';
  } catch {
    return false;
  }
}
