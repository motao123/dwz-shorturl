import { describe, expect, it } from 'vitest'
import { buildAdminCreatePayload } from '../short-urls'

// 表单字段（long_url/uid）与创建接口契约（url/custom）必须显式转换；
// 曾经直接 POST 表单对象，后端报「url 不能为空」，后台完全无法建链。
describe('buildAdminCreatePayload', () => {
  it('把表单字段映射到创建接口契约', () => {
    const body = buildAdminCreatePayload({
      long_url: '  https://example.com/a  ',
      uid: 'my-link',
      expire_days: 7,
      domain_id: 3,
      password: 'secret'
    })
    expect(body).toEqual({
      url: 'https://example.com/a',
      custom: 'my-link',
      expire_days: 7,
      domain_id: 3,
      password: 'secret'
    })
  })

  it('不会把表单字段名泄漏到请求体', () => {
    const body = buildAdminCreatePayload({ long_url: 'https://example.com', uid: 'abc' }) as Record<string, unknown>
    expect('long_url' in body).toBe(false)
    expect('uid' in body).toBe(false)
    expect(body.url).toBe('https://example.com')
    expect(body.custom).toBe('abc')
  })
})

describe('buildAdminCreatePayload forward_path (v1.28)', () => {
  it('maps forward_path on create', () => {
    const body = buildAdminCreatePayload({
      long_url: 'https://example.com',
      uid: 'promo/2026',
      forward_path: true
    }) as Record<string, unknown>
    expect(body.forward_path).toBe(true)
    expect(body.custom).toBe('promo/2026')
  })
})
