import request, { type PageParams, type PageResult } from './request'

export interface AuditLog {
  id: number
  user_id: number | null
  username?: string
  action: string
  resource: string | null
  resource_id: string | null
  detail: Record<string, unknown> | null
  ip: string
  user_agent: string | null
  created_at: string
}

export interface AuditLogQuery extends PageParams {
  user_id?: number | ''
  action?: string
  date_from?: string
  date_to?: string
}

/** 审计日志分页列表 */
export function listAuditLogs(params: AuditLogQuery): Promise<PageResult<AuditLog>> {
  return request.get<PageResult<AuditLog>>('/audit-logs', { params })
}

/** 审计日志详情 */
export function getAuditLog(id: number): Promise<AuditLog> {
  return request.get<AuditLog>(`/audit-logs/${id}`)
}

/** 按当前筛选导出审计日志 CSV（后端返回 Blob） */
export function exportAuditLogs(params: Omit<AuditLogQuery, 'page' | 'per_page'>): Promise<Blob> {
  return request.get<Blob>('/audit-logs/export', {
    params,
    responseType: 'blob'
  })
}

export interface AuditAnomaly {
  key: string
  label: string
  description: string
  count: number
  window: string
  severity: 'ok' | 'warn' | 'bad'
}

/** 审计异常行为检测：批量删除 / 非工作时间敏感操作 / 批量导入 */
export function getAuditAnomalies(): Promise<AuditAnomaly[]> {
  return request.get<AuditAnomaly[]>('/audit-logs/anomalies')
}
