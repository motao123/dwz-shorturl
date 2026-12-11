import axios, {
  AxiosError,
  type AxiosInstance,
  type AxiosRequestConfig,
  type InternalAxiosRequestConfig
} from 'axios'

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

function hardLogout() {
  localStorage.removeItem('dwz_user_info')
  const redirect = encodeURIComponent(window.location.pathname + window.location.search)
  window.location.href = `/admin/login?redirect=${redirect}`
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
      const err = new Error(envelope.msg || '请求失败') as Error & { code?: number; data?: unknown }
      err.code = envelope.code
      err.data = envelope.data
      return Promise.reject(err)
    }

    // 兼容直接返回数据的后端
    return body as never
  },
  async (error: AxiosError<ApiEnvelope>) => {
    const original = error.config as (InternalAxiosRequestConfig & { _retried?: boolean }) | undefined
    const status = error.response?.status
    const msg = error.response?.data?.msg

    // 401：尝试静默续期并重放一次。凭证在 Cookie 里，不需要前端持有任何 token。
    if (
      status === 401 &&
      original &&
      !original._retried &&
      !original.url?.includes('/auth/login') &&
      !original.url?.includes('/auth/refresh')
    ) {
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
        return Promise.reject(new Error('登录已过期，请重新登录'))
      } finally {
        refreshing = false
      }
    }

    if (status === 401) {
      hardLogout()
    }

    const fallback = status ? `请求失败（${status}）` : '网络异常，请检查后端服务'
    const finalMsg = msg || fallback
    const err = new Error(finalMsg) as Error & { code?: number; status?: number; data?: unknown }
    err.status = status
    err.code = error.response?.data?.code
    err.data = error.response?.data?.data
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
