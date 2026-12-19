import request, { type PageParams, type PageResult } from './request'

/** 用户状态：1=正常 0=禁用 */
export type UserStatus = 0 | 1

export interface AdminUser {
  id: number
  username: string
  email: string
  display_name: string | null
  avatar_url: string | null
  status: UserStatus
  last_login_at: string | null
  last_login_ip: string | null
  roles: string[]
  role_ids?: number[]
  totp_enabled?: boolean
  created_at: string
  updated_at: string
}

export interface UserQuery extends PageParams {
  keyword?: string
  status?: UserStatus | ''
}

export interface UserPayload {
  username: string
  email: string
  password?: string
  display_name?: string
  status?: UserStatus
}

/** 用户分页列表 */
export function listUsers(params: UserQuery): Promise<PageResult<AdminUser>> {
  return request.get<PageResult<AdminUser>>('/users', { params })
}

/** 创建用户 */
export function createUser(data: UserPayload): Promise<AdminUser> {
  return request.post<AdminUser>('/users', data)
}

/** 编辑用户 */
export function updateUser(id: number, data: Partial<UserPayload>): Promise<AdminUser> {
  return request.put<AdminUser>(`/users/${id}`, data)
}

/** 删除用户 */
export function removeUser(id: number): Promise<null> {
  return request.delete<null>(`/users/${id}`)
}

/** 重置密码 */
export function resetUserPassword(id: number, password: string): Promise<null> {
  return request.put<null>(`/users/${id}/password`, { password })
}

/** 分配角色 */
export function assignUserRoles(id: number, role_ids: number[]): Promise<null> {
  return request.put<null>(`/users/${id}/roles`, { role_ids })
}

/** 查询用户的 2FA 状态 */
export function getTotpStatus(id: number): Promise<{ enabled: boolean }> {
  return request.get<{ enabled: boolean }>(`/users/${id}/totp`)
}

/** 生成 TOTP 密钥 + otpauth URI（未持久化） */
export function provisionTotp(id: number): Promise<{ secret: string; uri: string }> {
  return request.post<{ secret: string; uri: string }>(`/users/${id}/totp/provision`)
}

/** 用验证码确认并启用 2FA */
export function enableTotp(id: number, code: string, secret: string): Promise<null> {
  return request.post<null>(`/users/${id}/totp/enable`, { code, secret })
}

/** 关闭 2FA */
export function disableTotp(id: number): Promise<null> {
  return request.delete<null>(`/users/${id}/totp`)
}

/** 管理端登录设备 */
export interface UserSession {
  id: number
  ip: string
  user_agent: string
  device: string
  created_at: string
  last_active_at: string
  expires_at: string
  current: boolean
}

/** 查看指定用户的登录设备 */
export async function listUserSessions(id: number): Promise<UserSession[]> {
  const res = await request.get<{ sessions: UserSession[] }>(`/users/${id}/sessions`)
  return res?.sessions ?? []
}

/** 强制下线指定用户的一台设备 */
export function revokeUserSession(id: number, sid: number): Promise<null> {
  return request.delete<null>(`/users/${id}/sessions/${sid}`)
}

/** 强制下线指定用户的全部设备 */
export function revokeAllUserSessions(id: number): Promise<{ revoked: number }> {
  return request.delete<{ revoked: number }>(`/users/${id}/sessions`)
}
