import dayjs from 'dayjs'
import type { TrendPoint } from '@/api/stats'

/** 统计区间对比（v1.20）：把当前 [from, to] 向前平移相同天数得到上一周期。 */
export interface DateRange {
  from: string
  to: string
}

export function previousRange(from: string, to: string): DateRange | null {
  if (!from || !to) return null
  const a = dayjs(from)
  const b = dayjs(to)
  if (!a.isValid() || !b.isValid() || b.isBefore(a, 'day')) return null
  const span = b.diff(a, 'day') + 1
  return {
    from: a.subtract(span, 'day').format('YYYY-MM-DD'),
    to: a.subtract(1, 'day').format('YYYY-MM-DD')
  }
}

/** 按位置对齐上期数据到当前横轴（缺失补 0），用于 ECharts 第二序列。 */
export function alignPreviousSeries(current: TrendPoint[], previous: TrendPoint[]): number[] {
  const prevClicks = (previous ?? []).map((p) => p.clicks ?? 0)
  return (current ?? []).map((_, i) => prevClicks[i] ?? 0)
}

export function sumClicks(points: TrendPoint[]): number {
  return (points ?? []).reduce((acc, p) => acc + (p.clicks || 0), 0)
}

/** 环比变化百分比；上期为 0 时：本期 0 → 0，本期 >0 → null（表示“新增”，不显示百分比）。 */
export function changePercent(current: number, previous: number): number | null {
  if (previous === 0) return current === 0 ? 0 : null
  return Math.round(((current - previous) / previous) * 1000) / 10
}
