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

describe('buildAdminCreatePayload interstitial / pixels / notes (v1.31–v1.32)', () => {
  it('keeps the interstitial, pixel and notes fields on create', () => {
    const body = buildAdminCreatePayload({
      long_url: 'https://example.com/landing',
      interstitial_enabled: true,
      interstitial_title: '即将前往',
      interstitial_message: '请稍候',
      interstitial_delay: 5,
      pixels: [{ type: 'meta', id: '123456' }],
      notes: '投放负责人：小王'
    }) as Record<string, unknown>
    expect(body.interstitial_enabled).toBe(true)
    expect(body.interstitial_title).toBe('即将前往')
    expect(body.interstitial_message).toBe('请稍候')
    expect(body.interstitial_delay).toBe(5)
    expect(body.pixels).toEqual([{ type: 'meta', id: '123456' }])
    expect(body.notes).toBe('投放负责人：小王')
  })
})
