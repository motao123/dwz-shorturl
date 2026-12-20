import type { TrendGranularity } from '@/api/stats'

/** 统计筛选与 URL 查询串互转（v1.20）：复制的链接带粒度与日期范围，同事打开即还原同一视图。 */
export interface StatsShareFilter {
  granularity: TrendGranularity
  date_from?: string
  date_to?: string
}

const DATE_RE = /^\d{4}-\d{2}-\d{2}$/

export function buildStatsShareQuery(filter: StatsShareFilter): string {
  const params = new URLSearchParams()
  if (filter.granularity === 'hour' || filter.granularity === 'day' || filter.granularity === 'month') {
    params.set('granularity', filter.granularity)
  }
  if (filter.date_from && DATE_RE.test(filter.date_from)) params.set('date_from', filter.date_from)
  if (filter.date_to && DATE_RE.test(filter.date_to)) params.set('date_to', filter.date_to)
  return params.toString()
}

export function parseStatsShareQuery(search: string): Partial<StatsShareFilter> {
  const params = new URLSearchParams(search.startsWith('?') ? search.slice(1) : search)
  const out: Partial<StatsShareFilter> = {}
  const g = params.get('granularity')
  if (g === 'hour' || g === 'day' || g === 'month') out.granularity = g
  const df = params.get('date_from') ?? ''
  const dt = params.get('date_to') ?? ''
  if (DATE_RE.test(df) && DATE_RE.test(dt) && df <= dt) {
    out.date_from = df
    out.date_to = dt
  }
  return out
}

export function buildStatsShareUrl(href: string, filter: StatsShareFilter): string {
  const url = new URL(href)
  url.search = buildStatsShareQuery(filter)
  url.hash = ''
  return url.toString()
}
