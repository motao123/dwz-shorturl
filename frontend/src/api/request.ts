import axios, { AxiosError, type AxiosInstance, type AxiosRequestConfig, type InternalAxiosRequestConfig } from 'axios'
import { ensureStepUpToken, getStepUpToken } from './stepUp'
import { t, translateText } from '@/i18n'

/** 后端统一响应包裹 */
export interface ApiEnvelope<T = unknown> {
  code: number
  msg: string
  data: T
}

/** 分页响应结构 */
export interface PageResult<T> {
  list: T[]
  total: number
  page: number
  per_page: number
}

/** 分页查询公共参数 */
export interface PageParams {
  page?: number
  per_page?: number
}

// 管理台令牌只放在后端签发的 HttpOnly Cookie 里：localStorage 里的令牌可以被
// 任意 XSS 读走，而超管令牌一旦泄露等于整个后台失守。浏览器同源请求会自动带上
// Cookie，因此这里既不读也不写令牌。
const service: AxiosInstance = axios.create({
  baseURL: '/admin/api',
  timeout: 15000,
  withCredentials: true
})

function setRequestHeader(config: InternalAxiosRequestConfig, name: string, value: string) {
  const headers = config.headers as unknown as { set?: (k: string, v: string) => void }
  if (typeof headers?.set === 'function') {
    headers.set(name, value)
  } else {
    config.headers = { ...(config.headers as Record<string, string>), [name]: value } as never
  }
}

// 每个管理端请求都带上：
//   - X-Admin-Step-Up：已通过二次验证时的短期凭据（仅内存，刷新/退出即失效）
//   - X-Workspace-Id：当前选择的工作区（localStorage，由工作区切换器维护）
service.interceptors.request.use((config) => {
  const token = getStepUpToken()
  if (token) setRequestHeader(config, 'X-Admin-Step-Up', token)
  try {
    const wid = localStorage.getItem('dwz_workspace_id')
    if (wid && Number(wid) > 0) setRequestHeader(config, 'X-Workspace-Id', wid)
  } catch {
    /* localStorage 不可用时后端回落到默认工作区 */
  }
  return config
})

/* ---------------- 响应拦截器 ---------------- */

// Token 刷新单飞控制。刷新失败时必须 reject 排队请求，不能像以前那样用空 token
// resolve——那会让排队请求带着 "Bearer " 再打一次，产生一串无意义的 401。
let refreshing = false
type QueueEntry = { resolve: (token: string) => void; reject: (reason: unknown) => void }
let pendingQueue: QueueEntry[] = []

function flushQueue(token: string) {
  const queue = pendingQueue
  pendingQueue = []
  queue.forEach(({ resolve }) => resolve(token))
}

function rejectQueue(reason: unknown) {
  const queue = pendingQueue
  pendingQueue = []
  queue.forEach(({ reject }) => reject(reason))
}

// 已经在登录页时绝不能再次跳转：登录页会探测会话，未登录必然 401，
// 若这里再跳回 /login?redirect=<当前地址>，query 会逐层叠加成无限重定向。
export function needsLoginRedirect(pathname: string): boolean {
  return pathname !== '/admin/login'
}

function hardLogout() {
  localStorage.removeItem('dwz_user_info')
  if (!needsLoginRedirect(window.location.pathname)) return
  const redirect = encodeURIComponent(window.location.pathname + window.location.search)
  window.location.href = `/admin/login?redirect=${redirect}`
}

// 这些接口本身就是在确认/建立登录态。它们的 401 由调用方自行处理，
// 拦截器不做整页跳转，否则登录页的会话探测会触发上面的循环。
export function isSessionProbe(url = '') {
  return url.includes('/auth/me') || url.includes('/auth/login') || url.includes('/auth/refresh')
}

async function doRefreshToken(): Promise<void> {
  // 裸 axios：避免走响应拦截器形成递归。刷新凭证在 HttpOnly Cookie 里，请求体为空。
  const { data } = await axios.post<ApiEnvelope<{ access_token: string }>>(
    '/admin/api/auth/refresh',
    {},
    { withCredentials: true }
  )
  if (data?.code !== 0 || !data?.data?.access_token) {
    throw new Error(data?.msg || 'refresh failed')
  }
}

service.interceptors.response.use(
  (response) => {
    // 二进制流直接返回 Blob 本体
    if (response.config.responseType === 'blob') {
      return response.data as never
    }

    const body = response.data as ApiEnvelope | Record<string, unknown>

    // 统一包裹格式：{ code, msg, data }
    if (body && typeof body === 'object' && 'code' in body) {
      const envelope = body as ApiEnvelope
      if (envelope.code === 0) {
        return envelope.data as never
      }
      const rid = (response.headers?.['x-request-id'] as string | undefined) || ''
      const err = new Error(translateText(envelope.msg || t('请求失败'))) as Error & {
        code?: number
        data?: unknown
        requestId?: string
      }
      err.code = envelope.code
      err.data = envelope.data
      err.requestId = rid || undefined
      if (rid) err.message = `${err.message}${t('（请求编号 ')}${rid}）`
      return Promise.reject(err)
    }

    // 兼容直接返回数据的后端
    return body as never
  },
  async (error: AxiosError<ApiEnvelope>) => {
    const original = error.config as
      | (InternalAxiosRequestConfig & { _retried?: boolean; _stepUpRetried?: boolean })
      | undefined
    const status = error.response?.status
    const msg = error.response?.data?.msg

    // 428：高风险操作需要动态口令二次验证。弹出输入框换取短期凭据后自动重放一次原请求；
    // 多个并发请求同时触发时共享同一个弹窗（ensureStepUpToken 单飞）。
    const stepUpFlag = (error.response?.data?.data as { step_up_required?: boolean } | undefined)?.step_up_required
    if (status === 428 && stepUpFlag && original && !original._stepUpRetried) {
      original._stepUpRetried = true
      try {
        const token = await ensureStepUpToken()
        const headers = original.headers as unknown as { set?: (k: string, v: string) => void }
        if (typeof headers?.set === 'function') {
          headers.set('X-Admin-Step-Up', token)
        } else {
          original.headers = { ...(original.headers as Record<string, string>), 'X-Admin-Step-Up': token } as never
        }
        return service(original)
      } catch (stepErr) {
        const finalMsg = stepErr instanceof Error ? stepErr.message : t('已取消二次验证')
        const err = new Error(finalMsg) as Error & { status?: number; stepUpCancelled?: boolean }
        err.status = status
        err.stepUpCancelled = true
        return Promise.reject(err)
      }
    }

    // 401：尝试静默续期并重放一次。凭证在 Cookie 里，不需要前端持有任何 token。
    if (status === 401 && original && !original._retried && !isSessionProbe(original.url)) {
      original._retried = true

      if (refreshing) {
        return new Promise((resolve, reject) => {
          pendingQueue.push({
            resolve: () => resolve(service(original)),
            reject
          })
        })
      }

      refreshing = true
      try {
        await doRefreshToken()
        flushQueue('')
        return service(original)
      } catch (refreshErr) {
        rejectQueue(refreshErr)
        hardLogout()
        return Promise.reject(new Error(t('登录已过期，请重新登录')))
      } finally {
        refreshing = false
      }
    }

    if (status === 401 && !isSessionProbe(original?.url)) {
      hardLogout()
    }

    const fallback = status ? `${t('请求失败（')}${status}）` : t('网络异常，请检查后端服务')
    // 错误提示带上服务端请求编号：用户截图/反馈时可直接对照 nginx 与后端日志。
    const rid = (error.response?.headers?.['x-request-id'] as string | undefined) || ''
    const finalMsg = msg ? translateText(msg) : fallback
    const err = new Error(rid ? `${finalMsg}${t('（请求编号 ')}${rid}）` : finalMsg) as Error & {
      code?: number
      status?: number
      data?: unknown
      requestId?: string
    }
    err.status = status
    err.code = error.response?.data?.code
    err.data = error.response?.data?.data
    err.requestId = rid || undefined
    return Promise.reject(err)
  }
)

/* ---------------- 便捷方法（直接返回 data） ---------------- */

const request = {
  get<T>(url: string, config?: AxiosRequestConfig): Promise<T> {
    return service.get(url, config) as unknown as Promise<T>
  },
  post<T>(url: string, data?: unknown, config?: AxiosRequestConfig): Promise<T> {
    return service.post(url, data, config) as unknown as Promise<T>
  },
  put<T>(url: string, data?: unknown, config?: AxiosRequestConfig): Promise<T> {
    return service.put(url, data, config) as unknown as Promise<T>
  },
  delete<T>(url: string, config?: AxiosRequestConfig): Promise<T> {
    return service.delete(url, config) as unknown as Promise<T>
  }
}

export default request
