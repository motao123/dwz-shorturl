import request, { type PageParams, type PageResult } from './request'

/** 公网注册用户状态：1=正常 0=禁用 */
export type MemberStatus = 0 | 1

export interface Member {
  id: number
  username: string
  email: string
  status: MemberStatus
  email_verified: number
  /** 手机号与短信验证状态（v1.33 手机号注册） */
  phone?: string
  phone_verified?: number
  /** 1 = 已开启两步验证（TOTP） */
  totp_enabled?: number
  totp_enabled_at?: string | null
  last_login_at: string | null
  last_login_ip: string | null
  created_at: string
}

export interface MemberSession {
  id: number
  ip: string
  user_agent: string
  device: string
  created_at: string
  last_active_at: string
  current: boolean
}

export interface MemberQuery extends PageParams {
  keyword?: string
  status?: MemberStatus | ''
}

/** 公网注册用户分页列表 */
export function listMembers(params: MemberQuery): Promise<PageResult<Member>> {
  return request.get<PageResult<Member>>('/members', { params })
}

/** 启用/禁用 */
export function updateMemberStatus(id: number, status: MemberStatus): Promise<null> {
  return request.put<null>(`/members/${id}/status`, { status })
}

/** 管理员手动验证邮箱（无 SMTP 的部署用此解锁批量生成） */
export function verifyMemberEmail(id: number): Promise<null> {
  return request.put<null>(`/members/${id}/verify-email`)
}

/** 重置密码 */
export function resetMemberPassword(id: number, password: string): Promise<null> {
  return request.put<null>(`/members/${id}/password`, { password })
}

/** 删除注册用户 */
export function removeMember(id: number): Promise<null> {
  return request.delete<null>(`/members/${id}`)
}

/* ---------------- 会员登录设备 / 两步验证管理 ---------------- */

/** 查看会员当前活跃的登录设备 */
export function listMemberSessions(id: number): Promise<{ sessions: MemberSession[] }> {
  return request.get<{ sessions: MemberSession[] }>(`/members/${id}/sessions`)
}

/** 强制退出该会员的某一台设备 */
export function revokeMemberSession(id: number, sessionId: number): Promise<{ revoked: boolean }> {
  return request.delete<{ revoked: boolean }>(`/members/${id}/sessions/${sessionId}`)
}

/** 强制退出该会员全部设备（同时提升 token_version） */
export function revokeAllMemberSessions(id: number): Promise<{ revoked: boolean }> {
  return request.delete<{ revoked: boolean }>(`/members/${id}/sessions`)
}

/** 重置（关闭）会员的两步验证，用于用户丢失验证器且无恢复码时 */
export function resetMemberTotp(id: number): Promise<{ enabled: boolean }> {
  return request.post<{ enabled: boolean }>(`/members/${id}/totp/reset`)
}
