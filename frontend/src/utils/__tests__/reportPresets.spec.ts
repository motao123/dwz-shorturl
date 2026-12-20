import { beforeEach, describe, expect, it, vi } from 'vitest'
import { loadReportPresets, removeReportPreset, saveReportPreset, REPORT_PRESET_KEY } from '../reportPresets'

const store = new Map<string, string>()
vi.stubGlobal('localStorage', {
  getItem: (k: string) => (store.has(k) ? store.get(k)! : null),
  setItem: (k: string, v: string) => void store.set(k, String(v)),
  removeItem: (k: string) => void store.delete(k)
})

describe('reportPresets', () => {
  beforeEach(() => store.clear())

  it('saves, replaces same-name presets and loads them in order', () => {
    const p1 = { name: '周报', granularity: 'day' as const, date_from: '2026-12-14', date_to: '2026-12-20' }
    const p2 = { name: '小时监控', granularity: 'hour' as const, date_from: '2026-12-20', date_to: '2026-12-20' }
    saveReportPreset(p1)
    const list = saveReportPreset(p2)
    expect(list.map((x) => x.name)).toEqual(['小时监控', '周报'])
    expect(loadReportPresets()).toHaveLength(2)
    const replaced = saveReportPreset({ ...p1, date_from: '2026-12-01' })
    expect(replaced).toHaveLength(2)
    expect(replaced.find((x) => x.name === '周报')?.date_from).toBe('2026-12-01')
    expect(JSON.parse(store.get(REPORT_PRESET_KEY) || '[]')).toHaveLength(2)
  })

  it('removes presets and rejects blank names / corrupt storage', () => {
    saveReportPreset({ name: '周报', granularity: 'day', date_from: '', date_to: '' })
    expect(removeReportPreset('周报')).toEqual([])
    expect(() => saveReportPreset({ name: '  ', granularity: 'day', date_from: '', date_to: '' })).toThrow(
      '请输入报表名称'
    )
    store.set(REPORT_PRESET_KEY, '{bad json')
    expect(loadReportPresets()).toEqual([])
  })
})
