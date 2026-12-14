import { fileURLToPath, URL } from 'node:url';

import Vue from '@vitejs/plugin-vue';
import VueJsx from '@vitejs/plugin-vue-jsx';
import { defineConfig } from 'vitest/config';

/**
 * 配置中心应用级冒烟用例。
 *
 * 与仓库根 `vitest.config.ts` 分开运行：`#/` 别名必须指向本应用 `src`。
 */
export default defineConfig({
  plugins: [Vue(), VueJsx()],
  resolve: {
    alias: [
      {
        find: /^#\//,
        replacement: fileURLToPath(new URL('src/', import.meta.url)),
      },
    ],
  },
  test: {
    root: fileURLToPath(new URL('.', import.meta.url)),
    environment: 'happy-dom',
    environmentOptions: {
      happyDOM: {
        settings: {
          handleDisabledFileLoadingAsSuccess: true,
        },
      },
    },
    // mock-api 冒烟用例依赖本地 mock-store，不连 config-api
    env: {
      VITE_USE_MOCK: 'true',
    },
    exclude: ['**/node_modules/**', '**/dist/**', '**/e2e/**'],
    coverage: {
      enabled: true,
      provider: 'v8',
      reporter: ['text-summary', 'json-summary'],
      reportsDirectory: './.coverage',
      include: [
        'src/api/configcenter/audit.mock.ts',
        'src/views/configcenter/versions/filter-query.ts',
      ],
      exclude: ['**/*.test.ts', '**/__tests__/**'],
      thresholds: {
        branches: 0,
        functions: 30,
        lines: 15,
        statements: 15,
      },
    },
  },
});
