/**
 * 是否走本地 mock（仅单测 / 无后端联调时开启）。
 *
 * 默认接真 config-api 控制台面；`VITE_USE_MOCK=true` 时回退 mock-store。
 */
export function useConfigMock(): boolean {
  return import.meta.env.VITE_USE_MOCK === 'true';
}
