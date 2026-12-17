import request, { type PageParams, type PageResult } from './request'

/** 违规审核：0=待审核 1=已归档 */
export type Reviewed = 0 | 1

export interface ViolationReview {
  id: number
  url: string
  /** 被举报短码（source=report 时有值） */
  uid?: string
  reason: string
  /** 举报人补充说明（来源 report） */
  detail?: string
  /** 举报人联系方式（来源 report，仅审核人员可见） */
  contact?: string
  ip: string
  source: string
  reviewed: Reviewed
  reviewed_at: string | null
  /** 内部审核备注：不对外（举报人看不到） */
  note: string
  /** 举报查询编号（举报人凭它自查处理结果） */
  ticket?: string
  /** 对外处理结果：removed / dismissed / need_info，空串表示尚未回填 */
  feedback_result?: FeedbackResult | ''
  /** 对外处理说明（举报人可见） */
  feedback_note?: string
  feedback_at?: string | null
  /** 邮件通知状态：'' 未请求 / pending / sent / failed / skipped */
  notify_status?: NotifyStatus
  notify_at?: string | null
  /** 通知失败或跳过的原因（仅管理端可见） */
  notify_error?: string
  created_at: string
}

/** 举报处理结果：removed=确认违规已处理 dismissed=未发现违规 need_info=需补充信息 */
export type FeedbackResult = 'removed' | 'dismissed' | 'need_info'

/** 邮件通知状态 */
export type NotifyStatus = '' | 'pending' | 'sent' | 'failed' | 'skipped'

export interface FeedbackResultPayload {
  result: FeedbackResult
  note?: string
  /** 是否给举报人发处理结果邮件（受 SMTP 配置与限流约束，失败不影响审核） */
  notify?: boolean
}

export interface FeedbackResultResponse {
  id: number
  feedback_result: FeedbackResult | ''
  feedback_note: string
  feedback_at: string | null
  notify_status: NotifyStatus
  notify_error: string
}

export interface ViolationQuery extends PageParams {
  reviewed?: Reviewed | ''
  keyword?: string
}

/** 违规审核分页列表 */
export function listViolations(params: ViolationQuery): Promise<PageResult<ViolationReview>> {
  return request.get<PageResult<ViolationReview>>('/violations', { params })
}

/** 标记已审 */
export function markViolationReviewed(id: number, note: string): Promise<null> {
  return request.put<null>(`/violations/${id}/review`, { note })
}

/** 删除记录 */
export function removeViolation(id: number): Promise<null> {
  return request.delete<null>(`/violations/${id}`)
}

/** 批量标记已审 */
export function batchMarkViolationsReviewed(ids: number[], note = ''): Promise<{ affected: number }> {
  return request.post<{ affected: number }>('/violations/batch-review', { ids, note })
}

/** 回填举报处理结果（举报人可凭查询编号自查，也可选择邮件通知） */
export function setViolationFeedback(id: number, data: FeedbackResultPayload): Promise<FeedbackResultResponse> {
  return request.put<FeedbackResultResponse>(`/violations/${id}/feedback`, data)
}

/** 邮件通知通道是否可用（SMTP 是否配置），用于解释「无法通知」的原因 */
export function getViolationNotificationStatus(): Promise<{ enabled: boolean }> {
  return request.get<{ enabled: boolean }>('/violations/notification-status')
}

/** 批量删除违规记录 */
export function batchRemoveViolations(ids: number[]): Promise<{ affected: number }> {
  return request.post<{ affected: number }>('/violations/batch-delete', { ids })
}
