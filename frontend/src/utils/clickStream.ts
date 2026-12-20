// 实时点击流客户端（v1.17）：GET /admin/api/stats/stream 是 SSE 响应，但这里用
// fetch + ReadableStream 消费而不是 EventSource —— fetch 天然携带 HttpOnly 会话
// Cookie、可自定义请求头，也便于在浏览器自动化测试里用普通响应 mock 流内容。
// 断线后按指数退避自动重连（1s → 2s → 4s → 8s → 15s 上限），调用返回的停止函数
// 会取消连接并清理定时器。

export interface ClickStreamEvent {
  uid: string
  short_url?: string
  /** Unix 秒级时间戳（服务端发布时刻） */
  at?: number
}

export type ClickStreamStatus = 'connecting' | 'open' | 'closed'

export interface ClickStreamHandlers {
  onEvent: (evt: ClickStreamEvent) => void
  onStatus?: (status: ClickStreamStatus) => void
}

/** 解析一个 SSE 帧（以空行分隔）；返回事件名与 data 文本。 */
export function parseSSEFrame(raw: string): { event: string; data: string } | null {
  let event = 'message'
  const dataLines: string[] = []
  for (const line of raw.split('\n')) {
    const clean = line.endsWith('\r') ? line.slice(0, -1) : line
    if (clean.startsWith('event:')) event = clean.slice(6).trim()
    else if (clean.startsWith('data:')) dataLines.push(clean.slice(5).trim())
  }
  if (!dataLines.length) return null
  return { event, data: dataLines.join('\n') }
}

export function startClickStream(handlers: ClickStreamHandlers): () => void {
  let stopped = false
  let controller: AbortController | null = null
  let retryTimer: ReturnType<typeof setTimeout> | undefined
  let attempt = 0

  const scheduleRetry = () => {
    if (stopped) return
    handlers.onStatus?.('closed')
    const delay = Math.min(15000, 1000 * Math.pow(2, Math.min(attempt, 4)))
    attempt += 1
    retryTimer = setTimeout(() => {
      void connect()
    }, delay)
  }

  const connect = async () => {
    if (stopped) return
    handlers.onStatus?.('connecting')
    controller = new AbortController()
    try {
      const resp = await fetch('/admin/api/stats/stream', {
        credentials: 'include',
        headers: { Accept: 'text/event-stream' },
        signal: controller.signal
      })
      if (!resp.ok || !resp.body) throw new Error(`stream status ${resp.status}`)
      handlers.onStatus?.('open')
      attempt = 0
      const reader = resp.body.getReader()
      const decoder = new TextDecoder('utf-8')
      let buffer = ''
      for (;;) {
        const { value, done } = await reader.read()
        if (done) break
        buffer += decoder.decode(value, { stream: true })
        let idx = buffer.indexOf('\n\n')
        while (idx >= 0) {
          const raw = buffer.slice(0, idx)
          buffer = buffer.slice(idx + 2)
          idx = buffer.indexOf('\n\n')
          const frame = parseSSEFrame(raw)
          if (!frame || frame.event !== 'click') continue
          try {
            const parsed = JSON.parse(frame.data) as { uid?: unknown; short_url?: unknown; at?: unknown }
            if (typeof parsed.uid === 'string' && parsed.uid) {
              handlers.onEvent({
                uid: parsed.uid,
                short_url: typeof parsed.short_url === 'string' ? parsed.short_url : undefined,
                at: typeof parsed.at === 'number' ? parsed.at : undefined
              })
            }
          } catch {
            /* 忽略格式异常的帧，等待下一帧 */
          }
        }
      }
    } catch {
      /* 被停止或网络异常：统一走下面的重连调度 */
    } finally {
      controller = null
    }
    scheduleRetry()
  }

  void connect()
  return () => {
    stopped = true
    if (retryTimer) clearTimeout(retryTimer)
    controller?.abort()
    handlers.onStatus?.('closed')
  }
}
