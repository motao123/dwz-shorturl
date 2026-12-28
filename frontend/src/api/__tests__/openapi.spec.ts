import { describe, expect, it } from 'vitest'
import { API_OPERATIONS, API_OPERATION_COUNT } from '@/api/generated/openapi'

describe('OpenAPI 生成的接口清单', () => {
  it('包含公开 API v1 规范路径', () => {
    const paths = API_OPERATIONS.map((o) => `${o.method} ${o.path}`)
    expect(paths).toContain('POST /public/api/v1/short-urls')
    expect(paths).toContain('POST /public/api/v1/short-urls/batch')
    expect(paths).toContain('GET /public/api/v1/short-urls')
    expect(paths).toContain('GET /public/api/v1/short-urls/{uid}')
    expect(paths).toContain('POST /public/api/v1/short-urls/{uid}/renew')
    expect(paths).toContain('DELETE /public/api/v1/short-urls/{uid}')
  })

  it('旧版未版本化公开接口标记为 deprecated', () => {
    const legacy = API_OPERATIONS.filter(
      (o) =>
        o.path.startsWith('/public/api/') &&
        !o.path.startsWith('/public/api/v1/') &&
        o.path !== '/public/api/report-status'
    )
    expect(legacy.length).toBeGreaterThan(0)
    expect(legacy.every((o) => o.deprecated)).toBe(true)
    const v1 = API_OPERATIONS.filter(
      (o) =>
        o.path.startsWith('/public/api/v1/') &&
        o.path !== '/public/api/v1/conversions' &&
        o.path !== '/public/api/v1/stats/share/{token}'
    )
    expect(v1.every((o) => !o.deprecated && o.auth === 'apiKey')).toBe(true)
    // v1.21：转化事件收集器是面向落地页的公开端点（无 API Key），不属于密钥计费面。
    const conversion = API_OPERATIONS.find((o) => o.method === 'POST' && o.path === '/public/api/v1/conversions')
    expect(conversion).toBeTruthy()
    expect(conversion?.deprecated).toBeFalsy()
    expect(conversion?.auth).not.toBe('apiKey')
    // v1.31：链接公开统计分享以分享 token 为凭证（无 API Key），与转化收集器同属公开端点。
    const share = API_OPERATIONS.find((o) => o.method === 'GET' && o.path === '/public/api/v1/stats/share/{token}')
    expect(share).toBeTruthy()
    expect(share?.deprecated).toBeFalsy()
    expect(share?.auth).not.toBe('apiKey')
  })

  it('管理台新增的搜索/通知/健康巡检接口在清单中', () => {
    const paths = API_OPERATIONS.map((o) => o.path)
    expect(paths).toContain('/admin/api/search')
    expect(paths).toContain('/admin/api/notifications')
    expect(paths).toContain('/admin/api/monitor/link-health')
    expect(API_OPERATION_COUNT).toBe(API_OPERATIONS.length)
    expect(API_OPERATION_COUNT).toBeGreaterThan(140)
  })
})
