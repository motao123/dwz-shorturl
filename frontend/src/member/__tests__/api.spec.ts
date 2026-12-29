import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

// v1.34 手机号找回密码：会员端 API 契约（action 名、表单参数、CSRF 注入与错误信封）。
// 后端 /member.php 对这两个 action 强制校验会话 CSRF，因此 api.ts 必须把
// send_reset_sms_code / reset_password_sms 加入 CSRF action 名单。

interface CapturedCall {
  url: string
  init: RequestInit
}

describe('member/api.ts 手机号找回密码', () => {
  const originalFetch = globalThis.fetch
  const originalSessionStorage = (globalThis as { sessionStorage?: unknown }).sessionStorage
  let calls: CapturedCall[] = []
  let actionReply: { status: number; body: Record<string, unknown> }
  let sessionCsrf: string

  function jsonResponse(body: Record<string, unknown>, status = 200): Response {
    return new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })
  }

  beforeEach(() => {
    calls = []
    sessionCsrf = 'csrf-token-123'
    actionReply = { status: 200, body: { code: 1, msg: 'ok', result: 1, data: { cooldown: 60, ttl: 300 } } }
    vi.resetModules()
    // api.ts 的 CSRF 缓存在模块级变量里；每个用例都从空 sessionStorage 开始，
    // 这样 ensureCsrf 会先走一次 /member.php 会话引导。
    ;(globalThis as { sessionStorage?: unknown }).sessionStorage = {
      getItem: () => null,
      setItem: () => undefined,
      removeItem: () => undefined
    }
    globalThis.fetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push({ url, init: init || {} })
      const params = new URLSearchParams(String(init?.body ?? ''))
      if (url === '/member.php' && !params.has('action')) {
        return jsonResponse({ code: 1, msg: 'ok', result: 1, data: { csrf: sessionCsrf } })
      }
      return jsonResponse(actionReply.body, actionReply.status)
    }) as typeof fetch
  })

  afterEach(() => {
    globalThis.fetch = originalFetch
    ;(globalThis as { sessionStorage?: unknown }).sessionStorage = originalSessionStorage
  })

  function lastActionForm(): URLSearchParams {
    expect(calls.length).toBeGreaterThanOrEqual(2)
    const last = calls[calls.length - 1]
    expect(last.url).toBe('/member.php')
    expect(last.init.method).toBe('POST')
    expect(last.init.credentials).toBe('same-origin')
    return new URLSearchParams(String(last.init.body))
  }

  it('sendResetSmsCode 以 send_reset_sms_code 发送手机号并携带 CSRF', async () => {
    const { sendResetSmsCode } = await import('../api')
    const result = await sendResetSmsCode('13800138000')
    expect(result).toEqual({ cooldown: 60, ttl: 300 })
    const form = lastActionForm()
    expect(form.get('action')).toBe('send_reset_sms_code')
    expect(form.get('phone')).toBe('13800138000')
    expect(form.get('csrf')).toBe('csrf-token-123')
  })

  it('sendResetSmsCode 在后端省略冷却/有效期时回退到 60 秒 / 300 秒', async () => {
    actionReply = { status: 200, body: { code: 1, msg: 'ok', result: 1, data: {} } }
    const { sendResetSmsCode } = await import('../api')
    await expect(sendResetSmsCode('13800138000')).resolves.toEqual({ cooldown: 60, ttl: 300 })
  })

  it('resetPasswordBySMS 以 reset_password_sms 提交手机号、验证码与新密码', async () => {
    const { resetPasswordBySMS } = await import('../api')
    await resetPasswordBySMS('13800138000', '123456', 'NewPassw0rd2')
    const form = lastActionForm()
    expect(form.get('action')).toBe('reset_password_sms')
    expect(form.get('phone')).toBe('13800138000')
    expect(form.get('sms_code')).toBe('123456')
    expect(form.get('password')).toBe('NewPassw0rd2')
    expect(form.get('csrf')).toBe('csrf-token-123')
  })

  it('失败信封抛出带 code 的错误并保留后端提示文案', async () => {
    actionReply = {
      status: 429,
      body: { code: 0, msg: '请求过于频繁，请稍后再试', result: 10005 }
    }
    const { sendResetSmsCode } = await import('../api')
    await expect(sendResetSmsCode('13800138000')).rejects.toMatchObject({
      message: '请求过于频繁，请稍后再试',
      code: 10005
    })
  })

  it('短信未配置（10031）同样转换为可展示的错误', async () => {
    actionReply = {
      status: 422,
      body: { code: 0, msg: '短信服务尚未配置，请联系管理员', result: 10031 }
    }
    const { resetPasswordBySMS } = await import('../api')
    await expect(resetPasswordBySMS('13800138000', '123456', 'NewPassw0rd2')).rejects.toMatchObject({
      message: '短信服务尚未配置，请联系管理员',
      code: 10031
    })
  })
})
