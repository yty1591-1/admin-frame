/** 配置台写操作的错误语义；避免页面各自解析 Axios 结构。 */

interface ApiErrorLike {
  message?: string;
  response?: {
    data?: { code?: number; message?: string; trace_id?: string };
    status?: number;
  };
}

function statusOf(error: unknown): number | undefined {
  return (error as ApiErrorLike)?.response?.status;
}

function codeOf(error: unknown): number | undefined {
  return (error as ApiErrorLike)?.response?.data?.code;
}

/** 409 / 40900：版本冲突或状态冲突。 */
export function isConflict(error: unknown): boolean {
  return statusOf(error) === 409 || codeOf(error) === 40_900;
}

/** 404：资源不存在或越权对外表现。 */
export function isNotFound(error: unknown): boolean {
  return statusOf(error) === 404 || codeOf(error) === 40_400;
}

/** 403：无权限。 */
export function isForbidden(error: unknown): boolean {
  return statusOf(error) === 403 || codeOf(error) === 40_300;
}

/**
 * 提取后端 message，仅供冲突弹窗等需要原文案的场景。
 * 通用错误 toast 由全局拦截器负责。
 */
export function getErrorMessage(error: unknown, fallback = '操作失败'): string {
  const message = (error as ApiErrorLike)?.response?.data?.message;
  if (message) {
    return message;
  }
  return (error as ApiErrorLike)?.message || fallback;
}
