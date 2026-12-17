import { describe, expect, it } from 'vitest'
import {
  FEEDBACK_OPTIONS,
  feedbackLabel,
  feedbackResultMessage,
  feedbackTagType,
  isNotifiableEmail,
  notifyLabel,
  notifyTagType,
  shouldNotify
} from '../violationFeedback'

// 取值集合必须与后端 service/violation_feedback.go 一致：前端展示文案不能
// 因为后端新增/改名结果值而显示成「未回填」。
describe('举报处理结果展示', () => {
  it('三种处理结果都有中文文案与标签类型', () => {
    expect(FEEDBACK_OPTIONS.map((o) => o.value)).toEqual(['removed', 'dismissed', 'need_info'])
    expect(feedbackLabel('removed')).toBe('已确认违规并处理')
    expect(feedbackLabel('dismissed')).toBe('未发现违规')
    expect(feedbackLabel('need_info')).toBe('需要补充信息')
    expect(feedbackTagType('removed')).toBe('success')
    expect(feedbackTagType('dismissed')).toBe('info')
    expect(feedbackTagType('need_info')).toBe('warning')
  })

  it('未回填/未知值统一回落为「未回填」', () => {
    expect(feedbackLabel('')).toBe('未回填')
    expect(feedbackLabel(undefined)).toBe('未回填')
    expect(feedbackLabel('whatever' as never)).toBe('未回填')
    expect(feedbackTagType('')).toBe('info')
  })

  it('通知状态文案与标签类型', () => {
    expect(notifyLabel('sent')).toBe('已通知')
    expect(notifyLabel('pending')).toBe('发送中')
    expect(notifyLabel('failed')).toBe('通知失败')
    expect(notifyLabel('skipped')).toBe('已跳过')
    expect(notifyLabel('')).toBe('未通知')
    expect(notifyLabel(undefined)).toBe('未通知')
    expect(notifyTagType('sent')).toBe('success')
    expect(notifyTagType('pending')).toBe('warning')
    expect(notifyTagType('failed')).toBe('danger')
    expect(notifyTagType('')).toBe('info')
  })
})

describe('isNotifiableEmail', () => {
  it('接受裸邮箱地址', () => {
    expect(isNotifiableEmail('reporter@example.com')).toBe(true)
    expect(isNotifiableEmail('  reporter@example.com  ')).toBe(true)
  })

  it('拒绝非邮箱联系方式（联系方式是自由填写的）', () => {
    expect(isNotifiableEmail('')).toBe(false)
    expect(isNotifiableEmail(null)).toBe(false)
    expect(isNotifiableEmail('微信 abc123')).toBe(false)
    expect(isNotifiableEmail('reporter@example')).toBe(false)
    expect(isNotifiableEmail('Name <reporter@example.com>')).toBe(false)
  })

  it('拒绝含换行的值（邮件头注入）', () => {
    expect(isNotifiableEmail('a@b.com\r\nBcc: x@y.com')).toBe(false)
  })
})

describe('shouldNotify', () => {
  it('需要同时满足勾选、SMTP 可用、联系方式是邮箱', () => {
    expect(shouldNotify(true, true, 'reporter@example.com')).toBe(true)
    expect(shouldNotify(false, true, 'reporter@example.com')).toBe(false)
    expect(shouldNotify(true, false, 'reporter@example.com')).toBe(false)
    expect(shouldNotify(true, true, '微信 abc123')).toBe(false)
  })
})

describe('feedbackResultMessage', () => {
  it('未请求通知时只报保存成功', () => {
    expect(feedbackResultMessage({ notify_status: '' }, false)).toBe('处理结果已保存')
  })

  it('排队/跳过/失败给出不同提示', () => {
    expect(feedbackResultMessage({ notify_status: 'pending' }, true)).toContain('已加入队列')
    expect(feedbackResultMessage({ notify_status: 'skipped', notify_error: 'SMTP 未配置' }, true)).toContain(
      'SMTP 未配置'
    )
    expect(feedbackResultMessage({ notify_status: 'failed' }, true)).toContain('发送失败')
  })
})
