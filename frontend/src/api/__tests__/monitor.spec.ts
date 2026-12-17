import { describe, expect, it } from 'vitest'
import request from '../request'

// 备份卡片接口契约：只读 GET /monitor/backup（按 monitor.read 权限保护），
// 响应里只有派生事实，不含备份目录的绝对路径。
describe('备份状态接口契约', () => {
  it('走 GET /monitor/backup', async () => {
    const urls: string[] = []
    const original = request.get
    ;(request as { get: typeof request.get }).get = (async (url: string) => {
      urls.push(url)
      return {} as never
    }) as typeof request.get
    try {
      const { getBackupStatus } = await import('../monitor')
      await getBackupStatus()
    } finally {
      ;(request as { get: typeof request.get }).get = original
    }
    expect(urls[0]).toBe('/monitor/backup')
  })
})
