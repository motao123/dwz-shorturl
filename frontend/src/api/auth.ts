import request from './request'

export interface LoginParams {
  username: string
  password: string
  captcha?: string
  captcha_id?: string
  totp_code?: string
}

export interface LoginUser {
  id: number
  username: string
  email?: string
  display_name?: string
  avatar_url?: string
  roles: string[]
}

export interface LoginResult {
  access_token: string
  refresh_token: string
  expires_in: number
  user: LoginUser
}

export interface MeInfo {
  id: number
  username: string
  email: string
  display_name: string
  avatar_url: string
  status: number
  last_login_at: string | null
  last_login_ip: string | null
  roles: string[]
  permissions: string[]
}

/** 用户名密码登录 */
export function login(data: LoginParams): Promise<LoginResult> {
  return request.post<LoginResult>('/auth/login', data)
}

/** 登出（Token 加入黑名单） */
export function logout(): Promise<null> {
  return request.post<null>('/auth/logout')
}

/** 刷新 Access Token（凭证在 HttpOnly Cookie 中，无需传参） */
export function refreshToken(): Promise<LoginResult> {
  return request.post<LoginResult>('/auth/refresh')
}

/** 获取当前用户信息 + 权限列表 */
export function getMe(): Promise<MeInfo> {
  return request.get<MeInfo>('/auth/me')
}

/** 管理端登录设备（会话） */
export interface AdminSession {
  id: number
  ip: string
  user_agent: string
  device: string
  created_at: string
  last_active_at: string
  expires_at: string
  current: boolean
}

/** 当前账号的登录设备列表 */
export async function listAdminSessions(): Promise<AdminSession[]> {
  const res = await request.get<{ sessions: AdminSession[] }>('/auth/sessions')
  return res?.sessions ?? []
}

/** 退出当前账号的一台其他设备 */
export function revokeAdminSession(id: number): Promise<null> {
  return request.delete<null>(`/auth/sessions/${id}`)
}

/** 退出当前账号除本机外的全部设备 */
export function revokeOtherAdminSessions(): Promise<{ revoked: number }> {
  return request.post<{ revoked: number }>('/auth/sessions/revoke-others', {})
}

/** 当前账号两步验证状态 */
export function getAdminTotp(): Promise<{ enabled: boolean }> {
  return request.get<{ enabled: boolean }>('/auth/totp')
}

/** 为当前账号生成新的两步验证密钥（未保存） */
export function provisionAdminTotp(): Promise<{ secret: string; uri: string }> {
  return request.post<{ secret: string; uri: string }>('/auth/totp/provision', {})
}

/** 校验动态码并为当前账号开启两步验证 */
export function enableAdminTotp(code: string, secret: string): Promise<{ enabled: boolean }> {
  return request.post<{ enabled: boolean }>('/auth/totp/enable', { code, secret })
}

/** 校验动态码后关闭当前账号的两步验证 */
export function disableAdminTotp(code: string): Promise<{ enabled: boolean }> {
  return request.delete<{ enabled: boolean }>('/auth/totp', { data: { code } })
}

/** 企业单点登录（OIDC）状态：登录页据此决定是否展示 SSO 按钮 */
export interface OidcStatus {
  enabled: boolean
  display_name: string
  login_url: string
}

/** 读取 OIDC 登录开关与按钮显示名（公开接口） */
export function getOidcStatus(): Promise<OidcStatus> {
  return request.get<OidcStatus>('/auth/oidc/status')
}

/** 企业单点登录（SAML 2.0）状态：登录页据此决定是否展示 SAML 按钮 */
export interface SamlStatus {
  enabled: boolean
  display_name: string
  login_url: string
}

/** 读取 SAML 登录开关与按钮显示名（公开接口） */
export function getSamlStatus(): Promise<SamlStatus> {
  return request.get<SamlStatus>('/auth/saml/status')
}
