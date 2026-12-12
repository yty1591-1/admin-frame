import { defineConfig } from '@vben/vite-config';

export default defineConfig(async () => {
  return {
    application: {},
    vite: {
      server: {
        // 配置台控制台面 :8086；双前缀原样转发，避免吃掉 /configcenter 页面路由
        proxy: {
          '/admin/v1': {
            changeOrigin: true,
            target: 'http://localhost:8086',
          },
          '/config/v1': {
            changeOrigin: true,
            target: 'http://localhost:8086',
          },
        },
      },
    },
  };
});
