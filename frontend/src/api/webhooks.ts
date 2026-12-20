import request, { type PageParams, type PageResult } from './request'

export interface WebhookSub {
  id: number
  name: string
  url: string
  events: string[]
  status: number
  created_at: string
}

export interface WebhookPayload {
  name: string
  url: string
  events: string[]
  secret?: string
}

export interface WebhookDelivery {
  id: number
  webhook_id: number
  event: string
  payload: string
  response_status: number
  response_body: string
  attempt: number
  success: number
  created_at: string
}

export interface DeliveryParams extends PageParams {
  webhook_id?: number
  event?: string
  result?: 'success' | 'failed'
}

/** Webhook 列表 */
export function listWebhooks(): Promise<WebhookSub[]> {
  return request.get<WebhookSub[]>('/webhooks')
}

/** 创建 Webhook */
export function createWebhook(data: WebhookPayload): Promise<WebhookSub> {
  return request.post<WebhookSub>('/webhooks', data)
}

/** 删除 Webhook */
export function removeWebhook(id: number): Promise<null> {
  return request.delete<null>(`/webhooks/${id}`)
}

/** 投递记录列表 */
export function listWebhookDeliveries(params: DeliveryParams): Promise<PageResult<WebhookDelivery>> {
  return request.get<PageResult<WebhookDelivery>>('/webhooks/deliveries', { params })
}

/** 测试 Webhook（发送 ping 事件） */
export function pingWebhook(id: number): Promise<WebhookDelivery> {
  return request.post<WebhookDelivery>(`/webhooks/${id}/ping`)
}

/** 重试投递记录 */
export function retryWebhookDelivery(id: number): Promise<WebhookDelivery> {
  return request.post<WebhookDelivery>(`/webhooks/deliveries/${id}/retry`)
}

export const WEBHOOK_EVENTS = [
  { value: 'link.created', label: '短链创建 (link.created)' },
  { value: 'link.clicked', label: '短链点击 (link.clicked)' },
  { value: 'link.updated', label: '短链更新 (link.updated)' },
  { value: 'link.deleted', label: '短链删除 (link.deleted)' },
  { value: 'link.expired', label: '短链过期 (link.expired)' },
  { value: 'link.health_broken', label: '短链目标失效 (link.health_broken)' },
  { value: 'workspace.member_changed', label: '工作区成员变更 (workspace.member_changed)' },
  { value: 'member.registered', label: '会员注册 (member.registered)' },
  { value: 'violation.reported', label: '违规举报提交 (violation.reported)' },
  { value: 'system.partition_alert', label: '日志分区告警 (system.partition_alert)' },
  { value: 'system.partition_ok', label: '日志分区恢复 (system.partition_ok)' }
]

/** 轮换签名密钥：返回新的 secret（仅此一次） */
export function rotateWebhookSecret(id: number): Promise<{ id: number; secret: string; secret_rotated_at: string }> {
  return request.post<{ id: number; secret: string; secret_rotated_at: string }>(`/webhooks/${id}/rotate-secret`)
}

export interface WebhookJob {
  id: number
  workspace_id: number
  webhook_id: number
  event: string
  payload: string
  status: 'pending' | 'processing' | 'success' | 'failed' | string
  attempts: number
  max_attempts: number
  next_attempt_at?: string | null
  last_http_status: number
  last_error: string
  created_at: string
  updated_at: string
  finished_at?: string | null
}

export interface WebhookJobParams extends PageParams {
  webhook_id?: number
  event?: string
  status?: string
}

/** Webhook 持久化投递队列列表 */
export function listWebhookJobs(params: WebhookJobParams): Promise<PageResult<WebhookJob>> {
  return request.get<PageResult<WebhookJob>>('/webhooks/jobs', { params })
}

/** 手动重试一条重试耗尽的投递任务 */
export function retryWebhookJob(id: number): Promise<WebhookJob> {
  return request.post<WebhookJob>(`/webhooks/jobs/${id}/retry`)
}
