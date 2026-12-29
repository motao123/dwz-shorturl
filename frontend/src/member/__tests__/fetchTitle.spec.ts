import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchTitle } from '../api'

// 会员创建短链的「获取标题」：接口返回与客户端技术错误兜底。
describe('member fetchTitle', () => {
  const originalFetch = globalThis.fetch

  afterEach(() => {
    globalThis.fetch = originalFetch
  })

  function mockJSON(body: Record<string, unknown>, status = 200) {
    const mock = vi.fn(async () => {
      return new Response(JSON.stringify(body), {
        status,
        headers: { 'Content-Type': 'application/json' }
      })
    })
    globalThis.fetch = mock as unknown as typeof fetch
    return mock
  }

  it('成功时返回页面标题', async () => {
    const mock = mockJSON({ code: 0, msg: 'success', data: { title: '冷行日记' } })
    await expect(fetchTitle('https://lenghang.com')).resolves.toBe('冷行日记')
    expect(mock).toHaveBeenCalledWith(
      '/member/api/links/fetch-title',
      expect.objectContaining({ method: 'POST', credentials: 'same-origin' })
    )
  })

  it('后端超时错误原样展示可读中文', async () => {
    mockJSON({ code: 50000, msg: '目标网站响应超时，请稍后重试或手动填写标题' }, 504)
    await expect(fetchTitle('https://lenghang.com')).rejects.toThrow('目标网站响应超时，请稍后重试或手动填写标题')
  })

  it('浏览器/代理层原始超时错误转换成可读文案', async () => {
    globalThis.fetch = vi.fn(async () => {
      throw new Error(
        'Get "https://lenghang.com": context deadline exceeded (Client.Timeout exceeded while awaiting headers)'
      )
    }) as unknown as typeof fetch
    await expect(fetchTitle('https://lenghang.com')).rejects.toThrow('目标网站响应超时，请稍后重试或手动填写标题')
  })

  it('网络异常转换成可读文案', async () => {
    globalThis.fetch = vi.fn(async () => {
      throw new TypeError('Failed to fetch')
    }) as unknown as typeof fetch
    await expect(fetchTitle('https://lenghang.com')).rejects.toThrow('网络异常，请稍后重试或手动填写标题')
  })
})
