import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import * as authApi from '@/api/auth'
import type { LoginParams, MeInfo } from '@/api/auth'
import { clearStepUpToken } from '@/api/stepUp'

const USER_KEY = 'dwz_user_info'

function readCachedUser(): MeInfo | null {
  try {
    const raw = localStorage.getItem(USER_KEY)
    return raw ? (JSON.parse(raw) as MeInfo) : null
  } catch {
    return null
  }
}

// 令牌不再进入前端状态：登录时后端写入 HttpOnly Cookie，前端只保存非敏感的用户
// 展示信息。sessionReady 只在本次页面加载中 /auth/me 成功后才为 true，避免拿
// localStorage 里的旧用户信息冒充有效会话。
export const useAuthStore = defineStore('auth', () => {
  const userInfo = ref<MeInfo | null>(readCachedUser())
  const sessionReady = ref(false)

  const isLoggedIn = computed(() => sessionReady.value && Boolean(userInfo.value))
  const displayName = computed(() => userInfo.value?.display_name || userInfo.value?.username || '未登录')
  const roles = computed<string[]>(() => userInfo.value?.roles ?? [])
  const permissions = computed<string[]>(() => userInfo.value?.permissions ?? [])
  const isSuperAdmin = computed(() => roles.value.includes('super_admin'))
  // 公开只读演示账号：后端中间件会拒绝所有非安全方法，前端只用于展示只读提示
  // 与隐藏无意义的演示写入口。
  const isDemoReadonly = computed(() => roles.value.includes('demo_readonly'))

  /** 用户名密码登录（Cookie 由后端设置） */
  async function login(params: LoginParams): Promise<void> {
    await authApi.login(params)
    await fetchMe()
  }

  /** 拉取当前用户信息 + 权限列表 */
  async function fetchMe(): Promise<MeInfo> {
    const me = await authApi.getMe()
    userInfo.value = me
    sessionReady.value = true
    localStorage.setItem(USER_KEY, JSON.stringify(me))
    return me
  }

  /** 路由守卫调用：确认本次页面加载中会话确实有效 */
  async function ensureSession(): Promise<boolean> {
    if (sessionReady.value) return true
    try {
      await fetchMe()
      return true
    } catch {
      logoutLocal()
      return false
    }
  }

  /** 刷新会话（凭证在 HttpOnly Cookie 里，无需传参） */
  async function refreshAccessToken(): Promise<boolean> {
    try {
      await authApi.refreshToken()
      sessionReady.value = true
      return true
    } catch {
      logoutLocal()
      return false
    }
  }

  /** 仅清理本地状态（用于 401 被动登出） */
  function logoutLocal() {
    userInfo.value = null
    sessionReady.value = false
    localStorage.removeItem(USER_KEY)
    localStorage.removeItem('dwz_workspace_id')
    clearStepUpToken()
  }

  /** 主动登出：通知后端拉黑令牌并清除 Cookie，再清理本地 */
  async function logout(): Promise<void> {
    try {
      await authApi.logout()
    } catch {
      // 后端不可达时也允许本地登出
    }
    logoutLocal()
  }

  return {
    userInfo,
    sessionReady,
    isLoggedIn,
    displayName,
    roles,
    permissions,
    isSuperAdmin,
    isDemoReadonly,
    login,
    fetchMe,
    ensureSession,
    refreshAccessToken,
    logout,
    logoutLocal
  }
})
