import axios from 'axios'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { ElMessage } from 'element-plus/es/components/message/index'

// 高风险操作二次验证凭据只保存在内存中（不写 localStorage/sessionStorage）：
// 页面刷新或退出登录后即失效，需要重新输入动态口令；后端再校验令牌归属当前管理员。
let stepUpToken = ''
let stepUpExpiresAt = 0
let pendingPrompt: Promise<string> | null = null

export function getStepUpToken(): string {
  if (!stepUpToken || Date.now() >= stepUpExpiresAt) {
    stepUpToken = ''
    stepUpExpiresAt = 0
    return ''
  }
  return stepUpToken
}

export function clearStepUpToken(): void {
  stepUpToken = ''
  stepUpExpiresAt = 0
}

async function requestStepUpToken(): Promise<string> {
  for (;;) {
    let code = ''
    try {
      const { value } = await ElMessageBox.prompt(
        '此操作涉及敏感变更，请输入身份验证器当前显示的 6 位动态验证码。验证通过后 10 分钟内无需重复验证。',
        '高风险操作二次验证',
        {
          confirmButtonText: '验证并继续',
          cancelButtonText: '取消',
          inputPattern: /^\d{6}$/,
          inputErrorMessage: '请输入 6 位数字验证码',
          inputPlaceholder: '6 位动态验证码',
          closeOnClickModal: false
        }
      )
      code = String(value ?? '').trim()
    } catch {
      throw new Error('已取消二次验证')
    }

    try {
      // 裸 axios：避免再次进入统一拦截器造成 401 刷新 / 428 重试循环。
      const { data } = await axios.post<{
        code: number
        msg: string
        data?: { step_up_token?: string; expires_in?: number }
      }>('/admin/api/auth/step-up', { code }, { withCredentials: true })
      if (data?.code === 0 && data.data?.step_up_token) {
        stepUpToken = data.data.step_up_token
        const ttl = Number(data.data.expires_in) > 0 ? Number(data.data.expires_in) : 600
        stepUpExpiresAt = Date.now() + ttl * 1000 - 5000
        return stepUpToken
      }
      throw new Error(data?.msg || '验证失败，请稍后重试')
    } catch (err) {
      const e = err as { response?: { status?: number; data?: { msg?: string } }; message?: string }
      const status = e.response?.status
      const msg = e.response?.data?.msg || e.message || '验证失败，请稍后重试'
      ElMessage.error(msg)
      // 验证码错误（400）允许重新输入；限流 / 未绑定 / 会话失效等直接抛给调用方。
      if (status === 400) continue
      throw new Error(msg)
    }
  }
}

/** 获取（或在需要时弹出动态口令输入框换取）当前浏览器标签页的二次验证凭据 */
export function ensureStepUpToken(): Promise<string> {
  const existing = getStepUpToken()
  if (existing) return Promise.resolve(existing)
  if (!pendingPrompt) {
    pendingPrompt = requestStepUpToken().finally(() => {
      pendingPrompt = null
    })
  }
  return pendingPrompt
}
