import type { RouteRecordStringComponent } from '@vben/types';

/**
 * frontend 模式下菜单由 route modules 生成；
 * 保留该 API 以满足 access 注入形状，返回空列表即可。
 */
export async function getAllMenusApi(): Promise<RouteRecordStringComponent[]> {
  return [];
}
