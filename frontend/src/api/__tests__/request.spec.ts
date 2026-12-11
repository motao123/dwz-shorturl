import { describe, expect, it } from 'vitest'
import { isSessionProbe, needsLoginRedirect } from '../request'

// 登录页的会话探测（/auth/me）返回 401 是正常状态，拦截器不能把它当成
// "登录过期" 触发整页跳转，否则 /login?redirect=... 会逐层叠加成无限重定向。
describe('isSessionProbe', () => {
  it('把认证态探测接口排除在全站登出之外', () => {
    expect(isSessionProbe('/auth/me')).toBe(true)
    expect(isSessionProbe('/auth/login')).toBe(true)
    expect(isSessionProbe('/auth/refresh')).toBe(true)
  })

  it('普通业务接口仍然按 401 处理', () => {
    expect(isSessionProbe('/short-urls')).toBe(false)
    expect(isSessionProbe('/stats/overview')).toBe(false)
    expect(isSessionProbe(undefined)).toBe(false)
  })
})

describe('needsLoginRedirect', () => {
  it('登录页自身不再跳回登录页，避免 query 叠加', () => {
    expect(needsLoginRedirect('/admin/login')).toBe(false)
  })

  it('其它页面 401 仍跳转到登录页', () => {
    expect(needsLoginRedirect('/admin/dashboard')).toBe(true)
    expect(needsLoginRedirect('/admin/short-urls')).toBe(true)
  })
})
