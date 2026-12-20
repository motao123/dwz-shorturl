import request from './request'

/** 一条转化事件（v1.21）：由落地页通过 /conv.js 上报并按 dwz_cid 归因到短链点击 */
export interface ConversionEvent {
  id: number
  workspace_id: number
  short_url_id: number
  uid: string
  click_id: string
  event_name: string
  value: number
  currency: string
  url: string
  referrer: string
  metadata: string
  created_at: string
}

export interface ConversionListResult {
  list: ConversionEvent[]
  total: number
  page: number
  per_page: number
}

export interface ConversionEventSummaryRow {
  event_name: string
  count: number
  total_value: number
}

export interface ConversionLinkSummaryRow {
  uid: string
  count: number
  total_value: number
}

export interface ConversionSummaryResult {
  total_events: number
  total_value: number
  by_event: ConversionEventSummaryRow[]
  by_link: ConversionLinkSummaryRow[]
}

export interface ConversionQuery {
  event?: string
  uid?: string
  keyword?: string
  date_from?: string
  date_to?: string
  page?: number
  per_page?: number
}

export function listConversions(params: ConversionQuery = {}): Promise<ConversionListResult> {
  return request.get<ConversionListResult>('/conversions', { params })
}

export function getConversionSummary(
  params: { date_from?: string; date_to?: string } = {}
): Promise<ConversionSummaryResult> {
  return request.get<ConversionSummaryResult>('/conversions/summary', { params })
}
