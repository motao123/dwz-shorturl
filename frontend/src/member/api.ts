// Member console API layer.
// Auth: PHP member.php (session cookie) issues a member JWT.
// Data: Go /member/api/* endpoints (X-Member-Token header).

const TOKEN_KEY = 'dwz_member_token'
const CSRF_KEY = 'dwz_member_csrf'

// Token 持久化到 sessionStorage：F5 刷新后仍可读取，关闭标签页即清除。
// 读取顺序：内存 → sessionStorage（避免页面刷新后会员接口全部 401）。
let memberToken = ''
let memberCsrf = ''

function safeStorage(): Storage | null {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage
  } catch {
    return null
  }
}

export function setMemberToken(t: string) {
  memberToken = t
  const storage = safeStorage()
  if (!storage) return
  if (t) storage.setItem(TOKEN_KEY, t)
  else storage.removeItem(TOKEN_KEY)
}

export function getMemberToken(): string {
  if (memberToken) return memberToken
  const storage = safeStorage()
  if (!storage) return ''
  memberToken = storage.getItem(TOKEN_KEY) || ''
  return memberToken
}

function setMemberCsrf(token: string) {
  memberCsrf = token
  const storage = safeStorage()
  if (!storage) return
  if (token) storage.setItem(CSRF_KEY, token)
  else storage.removeItem(CSRF_KEY)
}

function getMemberCsrf(): string {
  if (memberCsrf) return memberCsrf
  const storage = safeStorage()
  if (!storage) return ''
  memberCsrf = storage.getItem(CSRF_KEY) || ''
  return memberCsrf
}

/** 获取 CSRF token；没有则先拉一次会话（member.php 默认 action 会刷新 csrf） */
async function ensureCsrf(): Promise<string> {
  const cached = getMemberCsrf()
  if (cached) return cached
  await fetchSession()
  return getMemberCsrf()
}

async function phpHtml(action: string, params: Record<string, string> = {}): Promise<any> {
  const body = new URLSearchParams(params)
  body.set('action', action)
  if (['login', 'register', 'logout', 'change_password', 'change_email', 'close_account'].includes(action)) {
    body.set('csrf', await ensureCsrf())
  }
  const res = await fetch('/member.php', {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded;charset=UTF-8' },
    body: body.toString(),
    credentials: 'same-origin'
  })
  const data = await res.json()
  if (data.result !== 1) {
    const err = new Error(data.msg || '操作失败') as Error & {
      code?: number
      totpRequired?: boolean
    }
    err.code = typeof data.result === 'number' ? data.result : undefined
    err.totpRequired = Boolean(data.data?.totp_required)
    throw err
  }
  return data
}

/** 获取当前登录态 + 会员 token（member.php 默认 action） */
export async function fetchSession(): Promise<{ member: any; token: string }> {
  const body = new URLSearchParams()
  const res = await fetch('/member.php', {
    method: 'POST',
    credentials: 'same-origin',
    body: body.toString()
  })
  const data = await res.json()
  const m = data.data?.member || null
  const token = data.data?.token || ''
  if (data.data?.csrf) setMemberCsrf(data.data.csrf)
  setMemberToken(token)
  return { member: m, token }
}

export async function login(
  username: string,
  password: string,
  totpCode = '',
  recoveryCode = ''
): Promise<any> {
  const params: Record<string, string> = { username, password }
  if (totpCode) params.totp_code = totpCode
  if (recoveryCode) params.recovery_code = recoveryCode
  const data = await phpHtml('login', params)
  setMemberToken(data.data?.token || '')
  return data.data?.member
}

/** 请求重置密码（发送邮件） */
export async function requestPasswordReset(email: string): Promise<void> {
  await go('/member/api/auth/forgot-password', {
    method: 'POST',
    body: JSON.stringify({ email })
  })
}

/** 用 token 重置密码 */
export async function resetPassword(token: string, password: string): Promise<void> {
  await go('/member/api/auth/reset-password', {
    method: 'POST',
    body: JSON.stringify({ token, password })
  })
}

/** 发送邮箱验证邮件 */
export async function sendVerification(email: string): Promise<void> {
  await go('/member/api/auth/send-verification', {
    method: 'POST',
    body: JSON.stringify({ email })
  })
}

/** 用 token 验证邮箱 */
export async function verifyEmail(token: string): Promise<void> {
  await go('/member/api/auth/verify-email', {
    method: 'POST',
    body: JSON.stringify({ token })
  })
}

/** 修改密码（成功后后端会登出，前端应跳转登录页） */
export async function changePassword(
  currentPassword: string,
  newPassword: string,
  secondFactor: { totpCode?: string; recoveryCode?: string } = {}
): Promise<void> {
  await phpHtml('change_password', {
    current_password: currentPassword,
    new_password: newPassword,
    totp_code: secondFactor.totpCode || '',
    recovery_code: secondFactor.recoveryCode || ''
  })
}

/** 修改邮箱（成功后需重新验证并登录） */
export async function changeEmail(
  password: string,
  email: string,
  secondFactor: { totpCode?: string; recoveryCode?: string } = {}
): Promise<void> {
  await phpHtml('change_email', {
    password,
    email,
    totp_code: secondFactor.totpCode || '',
    recovery_code: secondFactor.recoveryCode || ''
  })
}

/** 注销账号（成功后跳转登录页） */
export async function closeAccount(
  password: string,
  secondFactor: { totpCode?: string; recoveryCode?: string } = {}
): Promise<void> {
  await phpHtml('close_account', {
    password,
    confirm: 'DELETE',
    totp_code: secondFactor.totpCode || '',
    recovery_code: secondFactor.recoveryCode || ''
  })
}

export async function register(username: string, email: string, password: string): Promise<any> {
  // agree=1：后端强制要求明示同意协议与隐私政策
  const data = await phpHtml('register', { username, email, password, agree: '1' })
  setMemberToken(data.data?.token || '')
  return data.data?.member
}

export async function logout(): Promise<void> {
  try {
    await phpHtml('logout', {})
  } catch {
    /* ignore */
  }
  setMemberToken('')
}

async function go<T = any>(path: string, opts: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(opts.headers as Record<string, string>)
  }
  const token = getMemberToken()
  if (token) headers['X-Member-Token'] = token
  const res = await fetch(path, { ...opts, headers, credentials: 'same-origin' })
  const data = await res.json()
  if (data.code !== 0) throw new Error(data.msg || '请求失败')
  return data.data
}

export interface MemberLink {
  id: number
  uid: string
  long_url: string
  title?: string | null
  clicks: number
  expire_at: string | null
  created_at: string
  short_url?: string
  has_password?: boolean
  group_name?: string | null
}

export function buildShortUrl(uid: string): string {
  return `${location.origin}/${uid}`
}

export interface MemberSummary {
  total_links: number
  total_clicks: number
  month_new: number
  /** 单次批量上限（后台 batch.max_urls，默认 100，上限 1000） */
  batch_max_urls?: number
  /** 7 天内到期的有效短链数 */
  expiring_soon?: number
}

export async function getSummary(): Promise<MemberSummary> {
  return go('/member/api/summary')
}

export interface MemberBreakdownItem {
  device: string
  count: number
}

export interface MemberOverview {
  days: number
  total_links: number
  total_clicks: number
  period_clicks: number
  trend: { date: string; clicks: number }[]
  top: { uid: string; title: string; short_url: string; clicks: number }[]
  referrer_types: MemberBreakdownItem[]
  devices: MemberBreakdownItem[]
  browsers: MemberBreakdownItem[]
  countries: MemberBreakdownItem[]
}

/** 会员数据中心：本人全部短链的聚合统计 */
export async function getOverview(days: 7 | 30): Promise<MemberOverview> {
  return go(`/member/api/overview?days=${days}`)
}

/** 导出我的短链为 CSV（直接触发浏览器下载） */
export async function exportLinksCsv(): Promise<void> {
  const token = getMemberToken()
  const res = await fetch('/member/api/links/export', {
    headers: token ? { 'X-Member-Token': token } : {},
    credentials: 'same-origin'
  })
  if (!res.ok) {
    // 401/403 说明登录态已失效：必须给出可操作的提示，
    // 否则用户只看到笼统的「导出失败」，不知道需要重新登录。
    if (res.status === 401 || res.status === 403) {
      throw new Error('登录状态已失效，请重新登录后再导出')
    }
    const body = await res.json().catch(() => null)
    throw new Error(body?.msg || `导出失败（${res.status}）`)
  }
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = 'my_links.csv'
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

export async function getMyLinks(
  page = 1,
  perPage = 20,
  keyword = '',
  status = '',
  group = ''
): Promise<{ list: MemberLink[]; total: number }> {
  const q = new URLSearchParams({ page: String(page), per_page: String(perPage) })
  if (keyword) q.set('keyword', keyword)
  if (status) q.set('status', status)
  if (group) q.set('group', group)
  return go(`/member/api/links?${q.toString()}`)
}

/** 批量操作（改分组 / 续期 / 删除） */
export async function batchOperateLinks(
  ids: number[],
  action: 'group' | 'renew' | 'delete',
  opts: { group_name?: string; expire_days?: number } = {}
): Promise<{ affected: number }> {
  return go('/member/api/links/batch-action', {
    method: 'POST',
    body: JSON.stringify({ ids, action, ...opts })
  })
}

export interface ClaimLinkPayload {
  uid: string
  claim_token: string
}

/** 认领游客在本机生成的短链（必须携带创建时下发的 claim_token） */
export async function claimLinks(
  links: ClaimLinkPayload[]
): Promise<{ claimed: string[]; skipped: string[]; failed: string[] }> {
  return go('/member/api/links/claim', {
    method: 'POST',
    body: JSON.stringify({ links })
  })
}

/** 获取目标网页标题 */
export async function fetchTitle(url: string): Promise<string> {
  const r = await go('/member/api/links/fetch-title', {
    method: 'POST',
    body: JSON.stringify({ url })
  })
  return r.title as string
}

export async function createLink(
  url: string,
  custom = '',
  expireDays = 0,
  title = '',
  domainId?: number | null,
  password = '',
  groupName = '',
  limits: { startAt?: string; maxVisits?: number } = {}
): Promise<MemberLink> {
  return go('/member/api/links', {
    method: 'POST',
    body: JSON.stringify({
      url,
      title,
      group_name: groupName,
      custom,
      expire_days: expireDays,
      domain_id: domainId ?? null,
      password,
      start_at: limits.startAt || '',
      ...(limits.maxVisits ? { max_visits: limits.maxVisits } : {})
    })
  })
}

/** 域名池中启用中的域名（公开路由，管理端配置后会员端可选择） */
export interface ActiveDomain {
  id: number
  domain: string
  scheme?: string
  name?: string
}

export async function listActiveDomains(): Promise<ActiveDomain[]> {
  const res = await fetch('/admin/api/domains/active', {
    credentials: 'same-origin',
    headers: { Accept: 'application/json' }
  })
  if (!res.ok) throw new Error(`HTTP ${res.status}`)
  const payload = await res.json()
  const list = Array.isArray(payload) ? payload : (payload?.data ?? [])
  return list as ActiveDomain[]
}

export interface MemberBatchResult {
  url: string
  uid: string
  short_url: string
  error?: string
}

export interface MemberImportResult {
  items: MemberBatchResult[]
  total_rows: number
  processed: number
  truncated: boolean
}

export async function importLinks(content: string): Promise<MemberImportResult> {
  return go('/member/api/links/import', {
    method: 'POST',
    body: JSON.stringify({ content })
  })
}

export async function batchCreateLinks(urls: string[]): Promise<MemberBatchResult[]> {
  return go('/member/api/links/batch', {
    method: 'POST',
    body: JSON.stringify({ urls })
  })
}

export interface MemberDeleteResult {
  deleted?: boolean
  public_sync_failed?: boolean
  warning?: string
}

export async function deleteLink(id: number): Promise<MemberDeleteResult | null> {
  return go<MemberDeleteResult>(`/member/api/links/${id}`, { method: 'DELETE' })
}

export interface LinkStat {
  uid: string
  total: number
  trend: { date: string; clicks: number }[]
  referrers: { referrer: string; count: number }[]
  referrer_types: { device: string; count: number }[]
  devices: { device: string; count: number }[]
  browsers: { device: string; count: number }[]
  countries: { device: string; count: number }[]
}

export async function getLinkStats(uid: string): Promise<LinkStat> {
  return go(`/member/api/links/${uid}/stats`)
}

/** 一键续期全部已过期/即将过期的链接 */
export async function renewExpiring(expireDays: number): Promise<{ renewed: number } & MemberSyncResult> {
  return go('/member/api/links/renew-expiring', {
    method: 'POST',
    body: JSON.stringify({ expire_days: expireDays })
  })
}

export interface MemberSyncResult {
  public_sync_failed?: boolean
  sync_failed_uids?: string[]
  warning?: string
}

export async function updateLinkExpiry(
  id: number,
  expireDays: number
): Promise<{ expire_at: string | null } & MemberSyncResult> {
  return go(`/member/api/links/${id}/expiry`, {
    method: 'PUT',
    body: JSON.stringify({ expire_days: expireDays })
  })
}

export async function updateLink(
  id: number,
  data: { long_url?: string; title?: string; expire_days?: number; password?: string }
): Promise<MemberLink> {
  return go(`/member/api/links/${id}`, {
    method: 'PUT',
    body: JSON.stringify(data)
  })
}

/* ------------------ 账号安全：两步验证（TOTP）与登录设备 ------------------ */

export interface MemberTotpStatus {
  enabled: boolean
  enabled_at?: string | null
  recovery_codes_remaining: number
}

export interface MemberSessionItem {
  id: number
  ip: string
  user_agent: string
  device: string
  created_at: string
  last_active_at: string
  current: boolean
}

export function getTotpStatus(): Promise<MemberTotpStatus> {
  return go('/member/api/security/totp')
}

/** 生成待绑定的 TOTP 密钥与 otpauth:// URI（尚未落库，需 enable 验证后生效） */
export function provisionTotp(): Promise<{ secret: string; uri: string }> {
  return go('/member/api/security/totp/provision', { method: 'POST', body: '{}' })
}

/** 校验当前密码 + 6 位动态码后开启两步验证；恢复码仅在本次返回 */
export function enableTotp(
  password: string,
  code: string,
  secret: string
): Promise<{ recovery_codes: string[] }> {
  return go('/member/api/security/totp/enable', {
    method: 'POST',
    body: JSON.stringify({ password, code, secret })
  })
}

export function disableTotp(
  password: string,
  secondFactor: { code?: string; recoveryCode?: string }
): Promise<{ enabled: boolean }> {
  return go('/member/api/security/totp/disable', {
    method: 'POST',
    body: JSON.stringify({
      password,
      code: secondFactor.code || '',
      recovery_code: secondFactor.recoveryCode || ''
    })
  })
}

export function regenerateRecoveryCodes(
  password: string,
  secondFactor: { code?: string; recoveryCode?: string }
): Promise<{ recovery_codes: string[] }> {
  return go('/member/api/security/totp/recovery-codes', {
    method: 'POST',
    body: JSON.stringify({
      password,
      code: secondFactor.code || '',
      recovery_code: secondFactor.recoveryCode || ''
    })
  })
}

export function getMemberSessions(): Promise<{ sessions: MemberSessionItem[] }> {
  return go('/member/api/security/sessions')
}

export function revokeMemberSession(id: number): Promise<{ revoked: boolean }> {
  return go(`/member/api/security/sessions/${id}`, { method: 'DELETE' })
}

export function revokeOtherMemberSessions(): Promise<{ revoked: number }> {
  return go('/member/api/security/sessions/revoke-others', { method: 'POST', body: '{}' })
}

/** 二维码导出样式（与后端 pkg.QRCodeStyle 对齐） */
export interface MemberQRCodeStyle {
  /** 渲染边长 px，128–1024（默认 320） */
  size?: number
  /** 静区边距（模块数），0–10（默认 2） */
  margin?: number
  foreground?: string
  background?: string
  level?: 'L' | 'M' | 'Q' | 'H'
  /** 中心 Logo：data URL 或裸 base64（仅 PNG/JPEG/GIF，≤256KB）；不接受远程 URL */
  logo?: string
}

/**
 * 批量导出二维码（ZIP，每链一个 PNG）。
 * 只导出本人名下的短链：非本人的 id 被后端静默忽略，不会泄露存在性。
 */
export async function exportMemberLinkQRCodes(
  ids: number[],
  style: MemberQRCodeStyle = {}
): Promise<Blob> {
  const token = getMemberToken()
  const res = await fetch('/member/api/links/qrcodes', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      ...(token ? { 'X-Member-Token': token } : {})
    },
    credentials: 'same-origin',
    body: JSON.stringify({ ids, ...style })
  })
  if (!res.ok) {
    if (res.status === 401 || res.status === 403) {
      throw new Error('登录状态已失效，请重新登录后再导出')
    }
    const body = await res.json().catch(() => null)
    throw new Error(body?.msg || `二维码导出失败（${res.status}）`)
  }
  return res.blob()
}

/** 触发浏览器下载（二维码 ZIP 等二进制导出共用） */
export function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
