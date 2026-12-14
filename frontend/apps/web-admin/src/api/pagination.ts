export interface PageQuery {
  page?: number;
  pageSize?: number;
}

/** 前端 page/pageSize → 后端 page/page_size，并夹紧上限 100。 */
export function toPageQuery<T extends PageQuery>(
  query: T,
): Record<string, unknown> {
  const { page = 1, pageSize = 20 } = query;
  const rest: Record<string, unknown> = {};
  for (const [key, value] of Object.entries(query)) {
    if (key !== 'page' && key !== 'pageSize') {
      rest[key] = value;
    }
  }
  return {
    ...rest,
    page,
    page_size: Math.min(Math.max(pageSize, 1), 100),
  };
}
