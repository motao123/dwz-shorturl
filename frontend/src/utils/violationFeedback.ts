/**
 * 举报处理结果反馈的前端展示/校验逻辑（P2-2）。
 *
 * 与后端 service/violation_feedback.go 的取值集合保持一致：
 *   result: removed / dismissed / need_info
 *   notify_status: '' / pending / sent / failed / skipped
 * 抽成纯函数便于单测；真正的权限与校验仍在后端。
 */
import type { FeedbackResult, NotifyStatus } from '@/api/violations'

export const FEEDBACK_OPTIONS: { label: string; value: FeedbackResult }[] = [
  { label: '已确认违规并处理', value: 'removed' },
  { label: '未发现违规', value: 'dismissed' },
  { label: '需要补充信息', value: 'need_info' }
]

/** 处理结果 → 展示文案（未知/空值统一显示「未回填」） */
export function feedbackLabel(result?: FeedbackResult | '' | null): string {
  const hit = FEEDBACK_OPTIONS.find((o) => o.value === result)
  return hit ? hit.label : '未回填'
}

/** 处理结果 → Element Plus 标签类型 */
export function feedbackTagType(result?: FeedbackResult | '' | null): 'success' | 'info' | 'warning' {
  if (result === 'removed') return 'success'
  if (result === 'dismissed') return 'info'
  if (result === 'need_info') return 'warning'
  return 'info'
}

/** 通知状态 → 展示文案 */
export function notifyLabel(status?: NotifyStatus | null): string {
  switch (status) {
    case 'sent':
      return '已通知'
    case 'pending':
      return '发送中'
    case 'failed':
      return '通知失败'
    case 'skipped':
      return '已跳过'
  }
  return '未通知'
}

/** 通知状态 → Element Plus 标签类型 */
export function notifyTagType(status?: NotifyStatus | null): 'success' | 'warning' | 'danger' | 'info' {
  if (status === 'sent') return 'success'
  if (status === 'pending') return 'warning'
  if (status === 'failed') return 'danger'
  return 'info'
}

/**
 * 举报人留下的联系方式是否能作为邮件收件人。
 * 与后端 report_looks_like_email / service.LooksLikeEmail 同一口径：
 * 只接受裸邮箱地址，且域名必须含点。
 */
export function isNotifiableEmail(contact?: string | null): boolean {
  const s = (contact ?? '').trim()
  if (!s || s.length > 128 || /[\r\n]/.test(s)) return false
  return /^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(s)
}

/** 是否应当真的请求后端发通知：需要勾选、SMTP 可用且联系方式是邮箱 */
export function shouldNotify(checked: boolean, smtpEnabled: boolean, contact?: string | null): boolean {
  return checked && smtpEnabled && isNotifiableEmail(contact)
}

export interface FeedbackNotifyOutcome {
  notify_status?: NotifyStatus
  notify_error?: string
}

/**
 * 保存后的提示文案：通知被跳过/排队/未请求要给出不同反馈，
 * 否则管理员会以为邮件已经发出去了。
 */
export function feedbackResultMessage(res: FeedbackNotifyOutcome, requested: boolean): string {
  if (!requested) return '处理结果已保存'
  if (res.notify_status === 'pending') return '处理结果已保存，邮件通知已加入队列'
  if (res.notify_status === 'skipped') {
    return `处理结果已保存；邮件通知已跳过：${res.notify_error || '条件不满足'}`
  }
  if (res.notify_status === 'failed') return '处理结果已保存，但邮件通知发送失败'
  return '处理结果已保存'
}
