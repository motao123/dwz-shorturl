import request, { type PageParams, type PageResult } from './request'

/** 密钥状态：1=有效 0=已吊销 */
export type ApiKeyStatus = 0 | 1

export interface ApiKey {
  id: number
  user_id: number
  name: string
  key_prefix: string
  permissions: string[] | null
  /** 可选 IP / CIDR 白名单（逗号分隔）；空表示不限制来源 IP */
  allowed_ips?: string
  rate_limit: number
  last_used_at: string | null
  expires_at: string | null
  status: ApiKeyStatus
  created_at: string
}

export interface ApiKeyCreatePayload {
  name: string
  rate_limit?: number
  expires_days?: number | null
  permissions?: string[]
  allowed_ips?: string
}

export interface ApiKeyCreateResult {
  id: number
  name: string
  /** 完整密钥明文，仅创建时返回一次 */
  api_key: string
  key_prefix: string
  expires_at: string | null
}

export interface ApiKeyStats {
  key_id: number
  total_requests: number
  today_requests: number
  recent: { label: string; count: number }[]
}

/** 密钥列表 */
export function listApiKeys(params?: PageParams): Promise<PageResult<ApiKey>> {
  return request.get<PageResult<ApiKey>>('/api-keys', { params })
}

/**
 * 创建密钥的请求体映射。后端 CreateApiKeyRequest 收的是
 * permissions: JSON 字符串（不是数组）、expires_at: RFC3339（不是天数）。
 * 直接把表单对象发过去会 400，且到期天数静默失效。
 */
export function buildApiKeyCreatePayload(data: ApiKeyCreatePayload) {
  return {
    name: data.name,
    rate_limit: data.rate_limit,
    permissions: JSON.stringify(data.permissions ?? []),
    allowed_ips: (data.allowed_ips ?? '').trim(),
    expires_at: data.expires_days
      ? new Date(Date.now() + data.expires_days * 86400000).toISOString()
      : ''
  }
}

/** 创建密钥（明文仅返回一次） */
export function createApiKey(data: ApiKeyCreatePayload): Promise<ApiKeyCreateResult> {
  return request.post<ApiKeyCreateResult>('/api-keys', buildApiKeyCreatePayload(data))
}

/** 吊销密钥 */
export function revokeApiKey(id: number): Promise<null> {
  return request.delete<null>(`/api-keys/${id}`)
}

/** 密钥调用统计 */
export function getApiKeyStats(id: number): Promise<ApiKeyStats> {
  return request.get<ApiKeyStats>(`/api-keys/${id}/stats`)
}

/** 轮换密钥：旧密钥立即失效，返回新的明文（仅此一次） */
export function rotateApiKey(id: number): Promise<ApiKeyCreateResult> {
  return request.post<ApiKeyCreateResult>(`/api-keys/${id}/rotate`)
}

/** 修改密钥的 IP / CIDR 白名单（空字符串表示不限制） */
export function updateApiKeyIPs(id: number, allowedIps: string): Promise<{ id: number; allowed_ips: string }> {
  return request.put<{ id: number; allowed_ips: string }>(`/api-keys/${id}/ips`, { allowed_ips: allowedIps })
}
