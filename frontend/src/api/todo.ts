import request from './request'

export interface TodoItem {
  key: string
  label: string
  description: string
  count: number
  severity: 'ok' | 'warn' | 'bad'
  link: string
}

export interface TodoSummary {
  items: TodoItem[]
  total: number
  generated_at: string
}

/** 管理台待办工作台：待审核违规 / 域名证书 / Webhook 失败 / 待验证会员 / 过期短链 */
export function getTodo(): Promise<TodoSummary> {
  return request.get<TodoSummary>('/todo')
}
