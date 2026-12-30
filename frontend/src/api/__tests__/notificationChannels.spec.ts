import { afterEach, describe, expect, it } from 'vitest'
import request from '../request'
import {
  createNotificationChannel,
  deleteNotificationChannel,
  getNotificationGatewayToken,
  listNotificationChannels,
  testNotificationChannel,
  updateNotificationChannel
} from '../notificationChannels'

type RequestMock = {
  get: (url: string) => Promise<unknown>
  post: (url: string, data?: unknown) => Promise<unknown>
  put: (url: string, data?: unknown) => Promise<unknown>
  delete: (url: string) => Promise<unknown>
}

const original = {
  get: request.get,
  post: request.post,
  put: request.put,
  delete: request.delete
}

afterEach(() => {
  request.get = original.get
  request.post = original.post
  request.put = original.put
  request.delete = original.delete
})

describe('通知设置 API 契约（v1.38）', () => {
  it('渠道 CRUD 使用 /notification-channels 路径与后端字段', async () => {
    const calls: unknown[] = []
    const mock = request as unknown as RequestMock
    mock.get = async (url: string) => {
      calls.push({ method: 'GET', url })
      return []
    }
    mock.post = async (url: string, data?: unknown) => {
      calls.push({ method: 'POST', url, data })
      return {}
    }
    mock.put = async (url: string, data?: unknown) => {
      calls.push({ method: 'PUT', url, data })
      return {}
    }
    mock.delete = async (url: string) => {
      calls.push({ method: 'DELETE', url })
      return undefined
    }

    await listNotificationChannels()
    const payload = {
      name: '运维群',
      type: 'dingtalk' as const,
      enabled: true,
      config: { url: 'https://oapi.dingtalk.com/robot/send?access_token=x', at_all: true, at_mobiles: ['13800000000'] }
    }
    await createNotificationChannel(payload)
    await updateNotificationChannel(7, payload)
    await testNotificationChannel(7)
    await deleteNotificationChannel(7)
    await getNotificationGatewayToken()

    expect(calls).toEqual([
      { method: 'GET', url: '/notification-channels' },
      { method: 'POST', url: '/notification-channels', data: payload },
      { method: 'PUT', url: '/notification-channels/7', data: payload },
      { method: 'POST', url: '/notification-channels/7/test', data: undefined },
      { method: 'DELETE', url: '/notification-channels/7' },
      { method: 'GET', url: '/notification-channels/gateway-token' }
    ])
  })
})
