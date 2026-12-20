import { afterEach, describe, expect, it, vi } from 'vitest'
import { parseSSEFrame, startClickStream, type ClickStreamEvent } from '../clickStream'

describe('parseSSEFrame', () => {
  it('parses event + data lines and ignores comments', () => {
    expect(parseSSEFrame('event: click\ndata: {"uid":"abc"}')).toEqual({
      event: 'click',
      data: '{"uid":"abc"}'
    })
    expect(parseSSEFrame(': ping')).toBeNull()
    expect(parseSSEFrame('data: a\ndata: b')).toEqual({ event: 'message', data: 'a\nb' })
  })
})

describe('startClickStream', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
  })

  it('reads SSE chunks via fetch streaming and delivers click events', async () => {
    const encoder = new TextEncoder()
    const chunks = [
      'event: ready\ndata: {"workspace_id":1}\n\n',
      'event: click\ndata: {"uid":"live1","short_url":"https://s.example/live1","at":1766200000}\n\n',
      'event: click\ndata: {"uid":"live2","at":1766200001}\n\n'
    ]
    let calls = 0
    const fetchMock = vi.fn(async () => {
      calls += 1
      if (calls > 1) {
        return new Response(
          new ReadableStream({
            start(controller) {
              controller.close()
            }
          }),
          { status: 200 }
        )
      }
      const stream = new ReadableStream({
        start(controller) {
          for (const ch of chunks) controller.enqueue(encoder.encode(ch))
          controller.close()
        }
      })
      return new Response(stream, { status: 200 })
    })
    vi.stubGlobal('fetch', fetchMock)

    const events: ClickStreamEvent[] = []
    const statuses: string[] = []
    const stop = startClickStream({
      onEvent: (evt) => events.push(evt),
      onStatus: (st) => statuses.push(st)
    })
    await vi.waitFor(() => expect(events.length).toBe(2))
    expect(events[0]).toEqual({ uid: 'live1', short_url: 'https://s.example/live1', at: 1766200000 })
    expect(events[1]).toEqual({ uid: 'live2', short_url: undefined, at: 1766200001 })
    expect(statuses).toContain('open')
    expect(fetchMock).toHaveBeenCalledWith(
      '/admin/api/stats/stream',
      expect.objectContaining({ credentials: 'include' })
    )
    stop()
  })

  it('surfaces closed status and stops cleanly on non-OK responses', async () => {
    const statuses: string[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('nope', { status: 503 }))
    )
    const stop = startClickStream({ onEvent: () => {}, onStatus: (st) => statuses.push(st) })
    await vi.waitFor(() => expect(statuses).toContain('closed'))
    stop()
  })
})
