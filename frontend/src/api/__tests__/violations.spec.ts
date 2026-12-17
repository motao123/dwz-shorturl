import { describe, expect, it } from 'vitest'
import request from '../request'

// 举报处理结果反馈的请求契约：路径、方法与请求体字段必须与后端
// PUT /admin/api/violations/:id/feedback 对齐。
describe('举报处理结果反馈契约', () => {
  it('回填处理结果走 PUT /violations/:id/feedback 并透传 result/note/notify', async () => {
    const calls: { url: string; data: unknown }[] = []
    const original = request.put
    ;(request as { put: typeof request.put }).put = (async (url: string, data?: unknown) => {
      calls.push({ url, data })
      return {} as never
    }) as typeof request.put
    try {
      const { setViolationFeedback } = await import('../violations')
      await setViolationFeedback(12, { result: 'removed', note: '已处理', notify: true })
    } finally {
      ;(request as { put: typeof request.put }).put = original
    }
    expect(calls[0].url).toBe('/violations/12/feedback')
    expect(calls[0].data).toEqual({ result: 'removed', note: '已处理', notify: true })
  })

  it('通知可用性查询走 /violations/notification-status', async () => {
    const urls: string[] = []
    const original = request.get
    ;(request as { get: typeof request.get }).get = (async (url: string) => {
      urls.push(url)
      return { enabled: true } as never
    }) as typeof request.get
    try {
      const { getViolationNotificationStatus } = await import('../violations')
      await getViolationNotificationStatus()
    } finally {
      ;(request as { get: typeof request.get }).get = original
    }
    expect(urls[0]).toBe('/violations/notification-status')
  })
})
