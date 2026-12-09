import type { RouteRecordRaw } from 'vue-router';

import { $t } from '#/locales';

/**
 * 配置中心业务菜单（frontend accessMode）。
 * 概览 / 配置项 / 发布单 / 审计 为一级菜单；版本历史收敛为配置项深度抽屉。
 * component 路径约定与 views 目录一致：configcenter/<page>
 */
const routes: RouteRecordRaw[] = [
  {
    name: 'ConfigCenterOverview',
    path: '/configcenter/overview',
    component: () => import('#/views/configcenter/overview/index.vue'),
    meta: {
      affixTab: true,
      icon: 'lucide:layout-dashboard',
      order: 10,
      title: $t('page.configcenter.overview'),
    },
  },
  {
    name: 'ConfigCenterItems',
    path: '/configcenter/items',
    component: () => import('#/views/configcenter/items/index.vue'),
    meta: {
      // 筛选写在 query；页签按 path 复用，避免切命名空间/环境时新开标签
      fullPathKey: false,
      icon: 'lucide:sliders-horizontal',
      order: 11,
      title: $t('page.configcenter.items'),
    },
  },
  {
    name: 'ConfigCenterReleases',
    path: '/configcenter/releases',
    component: () => import('#/views/configcenter/releases/index.vue'),
    meta: {
      fullPathKey: false,
      icon: 'lucide:rocket',
      order: 12,
      title: $t('page.configcenter.releases'),
    },
  },
  {
    name: 'ConfigCenterAudit',
    path: '/configcenter/audit',
    component: () => import('#/views/configcenter/audit/index.vue'),
    meta: {
      fullPathKey: false,
      icon: 'lucide:scroll-text',
      order: 13,
      title: $t('page.configcenter.audit'),
    },
  },
  // 旧「版本」独立页：收敛为配置项深度抽屉，保留重定向兼容书签
  {
    name: 'ConfigCenterVersionsRedirect',
    path: '/configcenter/versions',
    redirect: (to) => {
      const id = typeof to.query.id === 'string' ? to.query.id : '';
      return {
        path: '/configcenter/items',
        query: id ? { versionItem: id } : {},
      };
    },
    meta: {
      hideInMenu: true,
      hideInTab: true,
      title: $t('page.configcenter.versions'),
    },
  },
];

export default routes;
