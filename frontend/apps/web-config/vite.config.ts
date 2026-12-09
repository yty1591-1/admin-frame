import { defineConfig } from '@vben/vite-config';

export default defineConfig(async () => {
  return {
    application: {},
    vite: {
      server: {
        // mock 模式不依赖后端；代理仅匹配 API 前缀，避免吃掉 /configcenter 页面路由
        proxy: {
          '/config/v1': {
            changeOrigin: true,
            target: 'http://localhost:8081',
          },
        },
      },
    },
  };
});
