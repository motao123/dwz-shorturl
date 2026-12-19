import request from './request'

/** 全局搜索单条结果（P1-6） */
export interface SearchItem {
  id: number
  title: string
  subtitle: string
  /** 管理台内跳转地址（含已编码的 keyword 查询参数） */
  path: string
  badge?: string
}

export interface SearchGroup {
  key: string
  label: string
  items: SearchItem[]
}

export interface SearchResult {
  query: string
  total: number
  groups: SearchGroup[]
}

/** 管理台全局搜索：按权限返回短链 / 注册用户 / 域名 / 违规审核分组 */
export function searchAdmin(q: string): Promise<SearchResult> {
  return request.get<SearchResult>('/search', { params: { q } })
}
