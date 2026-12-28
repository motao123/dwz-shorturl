import request from './request'

export interface StatsOverview {
  total_urls: number
  total_clicks: number
  today_new: number
  today_clicks: number
  active_rate: number
}

export type TrendGranularity = 'hour' | 'day' | 'month'

export interface TrendPoint {
  label: string
  clicks: number
  new_urls?: number
}

export interface TrendQuery {
  granularity?: TrendGranularity
  date_from?: string
  date_to?: string
  days?: number
}

export interface TopUrl {
  id: number
  uid: string
  long_url: string
  title: string | null
  clicks: number
  /** 完整短链地址，由后端按下辖域名下发（#30） */
  short_url?: string
}

export interface TopQuery {
  limit?: number
  date_from?: string
  date_to?: string
}

export interface RecentUrl {
  id: number
  uid: string
  long_url: string
  title: string | null
  clicks: number
  source: string
  /** 完整短链地址，由后端按下辖域名下发（#30） */
  short_url?: string
  created_at: string
}

/** 按当前筛选导出统计 CSV（后端返回 Blob） */
export function exportStatsCsv(params: TrendQuery & TopQuery): Promise<Blob> {
  return request.get<Blob>('/stats/export', {
    params,
    responseType: 'blob'
  })
}

/** 概览：总数 / 今日新增 / 今日点击 / 活跃率 */
export function getOverview(): Promise<StatsOverview> {
  return request.get<StatsOverview>('/stats/overview')
}

/** 点击趋势（按小时/天/月聚合） */
export function getTrend(params: TrendQuery): Promise<TrendPoint[]> {
  return request.get<TrendPoint[]>('/stats/trend', { params })
}

/** Top N 短链 */
export function getTop(params: TopQuery): Promise<TopUrl[]> {
  return request.get<TopUrl[]>('/stats/top', { params })
}

/** 最近创建列表 */
export function getRecent(limit = 20): Promise<RecentUrl[]> {
  return request.get<RecentUrl[]>('/stats/recent', { params: { limit } })
}

/** 全局地域分布（近 30 天） */
export function getCountries(limit = 12): Promise<TrendPoint[]> {
  return request.get<TrendPoint[]>('/stats/countries', { params: { limit } })
}

/** 全局来源类型分布（近 30 天） */
export function getReferrerTypes(limit = 8): Promise<TrendPoint[]> {
  return request.get<TrendPoint[]>('/stats/referrer-types', { params: { limit } })
}

/** 全局省份分布（近 30 天，v1.31） */
export function getProvinces(limit = 12): Promise<TrendPoint[]> {
  return request.get<TrendPoint[]>('/stats/provinces', { params: { limit } })
}

/** 全局城市分布（近 30 天，v1.31） */
export function getCities(limit = 12): Promise<TrendPoint[]> {
  return request.get<TrendPoint[]>('/stats/cities', { params: { limit } })
}

/** 定时邮件报表（v1.20） */
export interface ReportSchedule {
  id: number
  workspace_id: number
  name: string
  frequency: 'daily' | 'weekly' | 'monthly'
  recipients: string
  enabled: boolean
  last_run_at?: string | null
  last_status: string
  next_run_at: string
  created_at?: string
  updated_at?: string
}

export interface ReportSchedulePayload {
  name: string
  frequency: 'daily' | 'weekly' | 'monthly'
  recipients: string
  enabled?: boolean
}

export function listReportSchedules(): Promise<ReportSchedule[]> {
  return request.get<ReportSchedule[]>('/report-schedules')
}

export function createReportSchedule(data: ReportSchedulePayload): Promise<ReportSchedule> {
  return request.post<ReportSchedule>('/report-schedules', data)
}

export function updateReportSchedule(id: number, data: ReportSchedulePayload): Promise<ReportSchedule> {
  return request.put<ReportSchedule>(`/report-schedules/${id}`, data)
}

export function deleteReportSchedule(id: number): Promise<{ deleted: boolean }> {
  return request.delete<{ deleted: boolean }>(`/report-schedules/${id}`)
}

export function runReportSchedule(id: number): Promise<ReportSchedule> {
  return request.post<ReportSchedule>(`/report-schedules/${id}/run`)
}
