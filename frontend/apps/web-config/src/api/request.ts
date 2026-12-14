import { createAppRequestClient } from '@vben/app-kernel/api/request';
import { useAppConfig } from '@vben/hooks';

import { useAuthStore } from '#/store';

import { ensureIdempotencyHeader } from './idempotency';

const { apiURL, configApiURL: configuredConfigApiURL } = useAppConfig(
  import.meta.env,
  import.meta.env.PROD,
);

/** 配置业务面前缀；控制台 :8086 同时挂 /admin/v1 与 /config/v1。 */
const configApiURL = configuredConfigApiURL?.trim() || '/config/v1';

/**
 * 鉴权 / IAM / 审计客户端（baseURL = /admin/v1）。
 */
const { baseRequestClient, requestClient: adminRequestClient } =
  createAppRequestClient({
    apiURL,
    ensureIdempotencyHeader,
    getAuthStore: () => useAuthStore(),
    // 延迟解析，避免 api/request 与 api/core/auth 的模块环
    refreshTokenApi: (refreshToken: string) =>
      import('./core/auth').then((m) => m.refreshTokenApi(refreshToken)),
  });

/**
 * 配置中心业务客户端（baseURL = /config/v1）。
 * 与 admin 客户端共享鉴权 store 与刷新逻辑。
 */
const { requestClient: configRequestClient } = createAppRequestClient({
  apiURL: configApiURL,
  ensureIdempotencyHeader,
  getAuthStore: () => useAuthStore(),
  refreshTokenApi: (refreshToken: string) =>
    import('./core/auth').then((m) => m.refreshTokenApi(refreshToken)),
});

/** 兼容旧名：默认指向 admin 面（登录 / me / 权限 / 审计）。 */
const requestClient = adminRequestClient;

export {
  adminRequestClient,
  baseRequestClient,
  configRequestClient,
  requestClient,
};
