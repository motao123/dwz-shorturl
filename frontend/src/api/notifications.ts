import request from './request'

/** 通知中心条目（由后端待办聚合 + 权限过滤） */
export interface NotificationItem {
  key: string
  label: string
  description: string
  count: number
  severity: 'ok' | 'warn' | 'bad'
  /** 点击后进入的管理台路径（可能带查询参数，如 /short-urls?health=broken） */
  link: string
}

export interface NotificationSummary {
  items: NotificationItem[]
  total: number
  pending: number
  generated_at: string
}

/** 通知中心：仅返回当前管理员有权限查看且有数量的告警项 */
export function getNotifications(): Promise<NotificationSummary> {
  return request.get<NotificationSummary>('/notifications')
}
