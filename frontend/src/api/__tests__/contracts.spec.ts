import { describe, expect, it } from 'vitest'
import { buildApiKeyCreatePayload } from '../api-keys'
import request from '../request'

// 前端表单字段与后端请求结构必须一一对应。此前 long_url/uid、items、
// permissions 数组都曾因为直接透传而让对应页面完全不可用。
describe('API 请求体契约', () => {
  it('配置批量更新使用 configs 字段', async () => {
    const calls: unknown[] = []
    const original = request.put
    ;(request as { put: typeof request.put }).put = async (url: string, data?: unknown) => {
      calls.push({ url, data })
      return {} as never
    }
    const { batchUpdateConfigs } = await import('../configs')
    await batchUpdateConfigs([{ config_key: 'a.b', config_value: '1' }])
    ;(request as { put: typeof request.put }).put = original
    expect(calls[0]).toEqual({
      url: '/configs',
      data: { configs: [{ config_key: 'a.b', config_value: '1' }] }
    })
  })

  it('API 密钥创建把权限数组序列化为 JSON 字符串', () => {
    const body = buildApiKeyCreatePayload({
      name: 'ci',
      permissions: ['short_urls.create', 'short_urls.batch'],
      rate_limit: 50
    })
    expect(body.permissions).toBe('["short_urls.create","short_urls.batch"]')
    expect(body.expires_at).toBe('')
  })

  it('API 密钥创建把到期天数转成 RFC3339', () => {
    const body = buildApiKeyCreatePayload({ name: 'ci', expires_days: 7 })
    expect(body.expires_at).toMatch(/^\d{4}-\d{2}-\d{2}T/)
    expect(new Date(body.expires_at).getTime()).toBeGreaterThan(Date.now())
  })
})
