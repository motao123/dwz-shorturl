import request from './request'

/** 告警通知渠道类型（与后端 notification_channels.type 一致） */
export type NotificationChannelType = 'wecom' | 'dingtalk' | 'feishu' | 'telegram' | 'wxpusher' | 'webhook'

/** 渠道配置：字段与告警网关 alert_gateway.py 的渠道 schema 一致 */
export interface NotificationChannelConfig {
  url?: string
  at_mobiles?: string[]
  at_all?: boolean
  bot_token?: string
  chat_id?: string
  topic_id?: number
  app_token?: string
  uids?: string[]
  topic_ids?: string[]
  method?: 'POST' | 'PUT' | 'GET'
  headers?: Record<string, string>
  content_type?: string
  body_template?: string
}

export interface NotificationChannel {
  id: number
  name: string
  type: NotificationChannelType
  enabled: boolean
  /** 敏感字段由后端掩码为 ******，前端不持有明文 */
  config: NotificationChannelConfig
  created_at: string
  updated_at: string
}

export interface NotificationChannelPayload {
  name: string
  type: NotificationChannelType
  enabled?: boolean
  config: NotificationChannelConfig
}

export interface NotificationGatewayToken {
  token: string
  config_path: string
}

/** 通知渠道列表（敏感字段已掩码） */
export function listNotificationChannels(): Promise<NotificationChannel[]> {
  return request.get<NotificationChannel[]>('/notification-channels')
}

/** 新增通知渠道 */
export function createNotificationChannel(payload: NotificationChannelPayload): Promise<NotificationChannel> {
  return request.post<NotificationChannel>('/notification-channels', payload)
}

/** 更新通知渠道；敏感字段保持 ****** 或留空表示不修改 */
export function updateNotificationChannel(
  id: number,
  payload: NotificationChannelPayload
): Promise<NotificationChannel> {
  return request.put<NotificationChannel>(`/notification-channels/${id}`, payload)
}

/** 删除通知渠道 */
export function deleteNotificationChannel(id: number): Promise<void> {
  return request.delete<void>(`/notification-channels/${id}`)
}

/** 使用已保存的配置发送一条测试消息 */
export function testNotificationChannel(id: number): Promise<{ sent: boolean }> {
  return request.post<{ sent: boolean }>(`/notification-channels/${id}/test`)
}

/** 获取本地告警网关的接入令牌（需 configs.update 权限） */
export function getNotificationGatewayToken(): Promise<NotificationGatewayToken> {
  return request.get<NotificationGatewayToken>('/notification-channels/gateway-token')
}
