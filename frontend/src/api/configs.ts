import request from './request'

/** 配置值类型 */
export type ConfigValueType = 'string' | 'int' | 'bool' | 'json'

export interface ConfigItem {
  id: number
  config_key: string
  config_value: string
  value_type: ConfigValueType
  description: string | null
  is_public: 0 | 1
  updated_by: number | null
  updated_at: string
}

export interface ConfigUpdateItem {
  config_key: string
  config_value: string
}

/** 获取全部配置 */
export function getAllConfigs(): Promise<ConfigItem[]> {
  return request.get<ConfigItem[]>('/configs')
}

/** 批量更新配置（后端契约是 configs，不是 items） */
export function batchUpdateConfigs(items: ConfigUpdateItem[]): Promise<{ updated: number }> {
  return request.put<{ updated: number }>('/configs', { configs: items })
}

export interface ConfigHistoryItem {
  id: number
  config_key: string
  old_value: string
  new_value: string
  updated_by: number | null
  created_at: string
}

/** 配置变更历史（敏感值已由后端掩码） */
export function getConfigHistory(limit = 50): Promise<ConfigHistoryItem[]> {
  return request.get<ConfigHistoryItem[]>('/configs/history', { params: { limit } })
}

/** 用当前生效的 SMTP 配置发送一封测试邮件（to 留空时发给发信邮箱） */
export function sendTestMail(to = ''): Promise<{ sent: boolean; to: string }> {
  return request.post<{ sent: boolean; to: string }>('/configs/mail/test', { to })
}

/** 将某个配置项回滚到指定历史记录的旧值 */
export function rollbackConfig(historyId: number): Promise<{ config_key: string }> {
  return request.post<{ config_key: string }>(`/configs/history/${historyId}/rollback`)
}
