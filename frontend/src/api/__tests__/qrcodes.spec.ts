import { describe, expect, it } from 'vitest'
import request from '../request'

// 批量二维码导出的请求体与二进制响应契约：必须走 responseType: 'blob'
// （否则 axios 会把 zip 当文本解析），且 ids 原样透传。
describe('批量二维码导出契约', () => {
  it('管理台导出按 blob 请求且透传 ids 与样式', async () => {
    const calls: { url: string; data: unknown; config: unknown }[] = []
    const original = request.post
    ;(request as { post: typeof request.post }).post = (async (
      url: string,
      data?: unknown,
      config?: unknown
    ) => {
      calls.push({ url, data, config })
      return new Blob() as never
    }) as typeof request.post
    try {
      const { exportShortUrlQRCodes } = await import('../short-urls')
      await exportShortUrlQRCodes({
        ids: [1, 2],
        size: 512,
        margin: 3,
        foreground: '#112233',
        background: '#ffffff',
        level: 'H',
        logo: 'data:image/png;base64,AAAA'
      })
    } finally {
      ;(request as { post: typeof request.post }).post = original
    }
    expect(calls[0].url).toBe('/short-urls/qrcodes')
    expect(calls[0].config).toMatchObject({ responseType: 'blob' })
    expect(calls[0].data).toEqual({
      ids: [1, 2],
      size: 512,
      margin: 3,
      foreground: '#112233',
      background: '#ffffff',
      level: 'H',
      logo: 'data:image/png;base64,AAAA'
    })
  })
})
