// 自定义报表 / 保存筛选（v1.19）：把统计页的粒度与日期范围命名后保存在本机
// localStorage，可一键回填并配合「导出」生成当前筛选的 CSV 报表。
export interface ReportPreset {
  name: string
  granularity: 'hour' | 'day' | 'month'
  date_from: string
  date_to: string
}

export const REPORT_PRESET_KEY = 'dwz_stats_presets'
const MAX_PRESETS = 20

function readRaw(): ReportPreset[] {
  try {
    const raw = localStorage.getItem(REPORT_PRESET_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    return parsed.filter(
      (p): p is ReportPreset =>
        Boolean(p) &&
        typeof p.name === 'string' &&
        p.name.trim() !== '' &&
        ['hour', 'day', 'month'].includes(p.granularity)
    )
  } catch {
    return []
  }
}

export function loadReportPresets(): ReportPreset[] {
  return readRaw()
}

export function saveReportPreset(preset: ReportPreset): ReportPreset[] {
  const name = preset.name.trim()
  if (!name) throw new Error('请输入报表名称')
  const next = readRaw().filter((p) => p.name !== name)
  next.unshift({ ...preset, name })
  const capped = next.slice(0, MAX_PRESETS)
  try {
    localStorage.setItem(REPORT_PRESET_KEY, JSON.stringify(capped))
  } catch {
    /* 隐私模式 / 配额不足时忽略持久化失败 */
  }
  return capped
}

export function removeReportPreset(name: string): ReportPreset[] {
  const next = readRaw().filter((p) => p.name !== name)
  try {
    localStorage.setItem(REPORT_PRESET_KEY, JSON.stringify(next))
  } catch {
    /* ignore */
  }
  return next
}
