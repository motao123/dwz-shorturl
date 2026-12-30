// Member console API layer.
// Auth: PHP member.php issues the member JWT in an HttpOnly + SameSite=Lax
// cookie (dwz_member_token); the browser attaches it automatically to
// /member.php and /member/api/* requests. JS never reads or stores the token.
// Data: Go /member/api/* endpoints (cookie-authenticated).

import type { LinkRule, LinkRuleResult } from '@/api/short-urls'
import type { ConversionEvent, ConversionListResult, ConversionSummaryResult } from '@/api/conversions'
import type { BioLead, BioLeadPage, BioPage, BioPagePayload } from '@/api/bio'

const CSRF_KEY = 'dwz_member_csrf'

// CSRF token is not a credential: it only has to survive page reloads until the
// PHP session is destroyed (logout clears it below so the next login refetches).
let memberCsrf = ''

function safeStorage(): Storage | null {
  try {
    return typeof sessionStorage === 'undefined' ? null : sessionStorage
  } catch {
    return null
  }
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
  if (
    [
      'login',
      'register',
      'send_sms_code',
      'send_reset_sms_code',
      'reset_password_sms',
      'logout',
      'change_password',
      'change_email',
      'close_account'
    ].includes(action)
  ) {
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

/** 会员注册公开设置（v1.33）：注册开关、注册方式与短信服务可用性 */
export interface MemberRegisterSettings {
  registrationEnabled: boolean
  registrationMode: 'email' | 'both' | 'phone'
  smsAvailable: boolean
  smsCooldown: number
}

export const defaultRegisterSettings: MemberRegisterSettings = {
  registrationEnabled: true,
  registrationMode: 'email',
  smsAvailable: false,
  smsCooldown: 60
}

function parseRegisterSettings(data: any): MemberRegisterSettings {
  const mode = String(data?.registration_mode || 'email')
  return {
    registrationEnabled: data?.registration_enabled !== false,
    registrationMode: mode === 'both' || mode === 'phone' ? mode : 'email',
    smsAvailable: data?.sms_available === true,
    smsCooldown: Number(data?.sms_cooldown) > 0 ? Number(data.sms_cooldown) : 60
  }
}

/** 获取当前登录态（会话由 HttpOnly Cookie 承载） + CSRF token + 注册设置 */
export async function fetchSession(): Promise<{ member: any; settings: MemberRegisterSettings }> {
  const body = new URLSearchParams()
  const res = await fetch('/member.php', {
    method: 'POST',
    credentials: 'same-origin',
    body: body.toString()
  })
  const data = await res.json()
  const m = data.data?.member || null
  setMemberCsrf(data.data?.csrf || '')
  return { member: m, settings: parseRegisterSettings(data.data || {}) }
}

export async function login(username: string, password: string, totpCode = '', recoveryCode = ''): Promise<any> {
  const params: Record<string, string> = { username, password }
  if (totpCode) params.totp_code = totpCode
  if (recoveryCode) params.recovery_code = recoveryCode
  const data = await phpHtml('login', params)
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

export interface RegisterOptions {
  /** 手机号注册（v1.33）：传入时走手机号 + 短信验证码注册 */
  phone?: string
  smsCode?: string
}

export async function register(
  username: string,
  email: string,
  password: string,
  options: RegisterOptions = {}
): Promise<any> {
  // agree=1：后端强制要求明示同意协议与隐私政策
  const params: Record<string, string> = { username, email, password, agree: '1' }
  if (options.phone) {
    params.phone = options.phone
    params.sms_code = options.smsCode ?? ''
    params.register_type = 'phone'
  }
  const data = await phpHtml('register', params)
  return data.data?.member
}

/** 发送注册短信验证码（v1.33） */
export async function sendSmsCode(phone: string): Promise<{ cooldown: number; ttl: number }> {
  const data = await phpHtml('send_sms_code', { phone })
  return {
    cooldown: Number(data.data?.cooldown) > 0 ? Number(data.data.cooldown) : 60,
    ttl: Number(data.data?.ttl) > 0 ? Number(data.data.ttl) : 300
  }
}

/**
 * 发送手机号找回密码短信验证码（v1.34）。
 * 后端对“未注册手机号”与“已注册手机号”返回同一成功信封以防枚举，
 * 因此前端也统一提示“若该手机号已注册”。返回冷却秒数（默认 60）与有效期。
 */
export async function sendResetSmsCode(phone: string): Promise<{ cooldown: number; ttl: number }> {
  const data = await phpHtml('send_reset_sms_code', { phone })
  return {
    cooldown: Number(data.data?.cooldown) > 0 ? Number(data.data.cooldown) : 60,
    ttl: Number(data.data?.ttl) > 0 ? Number(data.data.ttl) : 300
  }
}

/**
 * 用短信验证码重置密码（v1.34）。
 * 成功后后端会失效该账号的全部旧会话，但不会自动登录；调用方应回到登录页用新密码登录。
 */
export async function resetPasswordBySMS(phone: string, smsCode: string, password: string): Promise<void> {
  await phpHtml('reset_password_sms', { phone, sms_code: smsCode, password })
}

export async function logout(): Promise<void> {
  try {
    await phpHtml('logout', {})
  } catch {
    /* ignore */
  }
  // PHP 会话已销毁，旧 CSRF 失效；清掉缓存，下次登录前会重新拉取会话。
  setMemberCsrf('')
}

async function go<T = any>(path: string, opts: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(opts.headers as Record<string, string>)
  }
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
  /** v1.24 增长能力：查询参数透传 / Open Graph 预览 / 转化追踪 */
  forward_query?: boolean
  /** v1.28 额外路径转发 */
  forward_path?: boolean
  og_title?: string
  og_description?: string
  og_image?: string
  conv_track?: boolean
  /** v1.40 链接标签（工作区内共享） */
  tags?: MemberTagBrief[]
}

export interface MemberTagBrief {
  id: number
  name: string
  color?: string
}

export interface MemberTag extends MemberTagBrief {
  workspace_id?: number
  link_count?: number
  created_at?: string
  updated_at?: string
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
  from: string
  to: string
  total_links: number
  total_clicks: number
  period_clicks: number
  /** 上一等长周期的点击（v1.26） */
  previous_clicks: number
  /** 环比百分比；上期为 0 时为 null */
  change_percent: number | null
  trend: { date: string; clicks: number }[]
  top: { uid: string; title: string; short_url: string; clicks: number }[]
  referrer_types: MemberBreakdownItem[]
  devices: MemberBreakdownItem[]
  browsers: MemberBreakdownItem[]
  countries: MemberBreakdownItem[]
}

export type MemberOverviewQuery =
  | 7
  | 30
  | 90
  | {
      days?: 7 | 30 | 90
      /** YYYY-MM-DD；与 to 同时提供时覆盖 days，最长 366 天 */
      from?: string
      to?: string
    }

function overviewQueryString(range: MemberOverviewQuery): string {
  const q = new URLSearchParams()
  if (typeof range === 'number') {
    q.set('days', String(range))
  } else {
    if (range.days) q.set('days', String(range.days))
    if (range.from && range.to) {
      q.set('from', range.from)
      q.set('to', range.to)
    }
  }
  return q.toString()
}

/** 会员数据中心：本人全部短链的聚合统计（支持 7/30/90 天或自定义日期范围） */
export async function getOverview(range: MemberOverviewQuery = 7): Promise<MemberOverview> {
  return go(`/member/api/overview?${overviewQueryString(range)}`)
}

/** 导出数据中心为 CSV（与当前日期范围一致，直接触发浏览器下载） */
export async function exportMemberStatsCsv(range: MemberOverviewQuery = 7): Promise<void> {
  const res = await fetch(`/member/api/stats/export?${overviewQueryString(range)}`, { credentials: 'same-origin' })
  if (!res.ok) {
    if (res.status === 401 || res.status === 403) {
      throw new Error('登录状态已失效，请重新登录后再导出')
    }
    const body = await res.json().catch(() => null)
    throw new Error(body?.msg || `导出失败（${res.status}）`)
  }
  downloadBlob(await res.blob(), 'member_stats.csv')
}

/** 导出我的短链为 CSV（直接触发浏览器下载） */
export async function exportLinksCsv(): Promise<void> {
  const res = await fetch('/member/api/links/export', { credentials: 'same-origin' })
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
  group = '',
  tagIds: number[] = []
): Promise<{ list: MemberLink[]; total: number }> {
  const q = new URLSearchParams({ page: String(page), per_page: String(perPage) })
  if (keyword) q.set('keyword', keyword)
  if (status) q.set('status', status)
  if (group) q.set('group', group)
  if (tagIds.length) q.set('tag_ids', tagIds.join(','))
  return go(`/member/api/links?${q.toString()}`)
}

/** v1.40 会员端标签：查看默认工作区标签池 */
export async function listMemberTags(): Promise<MemberTag[]> {
  return go('/member/api/tags')
}

/** v1.40 会员端标签：新建标签（重名返回后端业务错误） */
export async function createMemberTag(data: { name: string; color?: string }): Promise<MemberTag> {
  return go('/member/api/tags', {
    method: 'POST',
    body: JSON.stringify(data)
  })
}

/** v1.40 会员端标签：对本人短链批量添加/移除标签 */
export async function batchTagMemberLinks(data: {
  ids: number[]
  add_tag_ids?: number[]
  remove_tag_ids?: number[]
}): Promise<{ updated: number; added: number; removed: number }> {
  return go('/member/api/links/batch-tags', {
    method: 'POST',
    body: JSON.stringify(data)
  })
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
  try {
    const r = await go('/member/api/links/fetch-title', {
      method: 'POST',
      body: JSON.stringify({ url })
    })
    return r.title as string
  } catch (err) {
    // 后端已返回中文可读错误；这里给代理/浏览器层的原始技术错误兜底，
    // 避免把 "context deadline exceeded (Client.Timeout ...)" 直接展示给用户。
    const message = err instanceof Error ? err.message : ''
    if (/(context deadline exceeded|client\.timeout|awaiting headers|i\/o timeout|timed? out)/i.test(message)) {
      throw new Error('目标网站响应超时，请稍后重试或手动填写标题')
    }
    if (/(failed to fetch|networkerror|load failed)/i.test(message)) {
      throw new Error('网络异常，请稍后重试或手动填写标题')
    }
    throw err instanceof Error ? err : new Error('无法获取标题，请手动填写')
  }
}

/** 会员创建短链的可选限制与增长选项（v1.24 与管理台 / 公开 API 对齐） */
export interface MemberLinkCreateLimits {
  startAt?: string
  maxVisits?: number
  forwardQuery?: boolean
  forwardPath?: boolean
  ogTitle?: string
  ogDescription?: string
  ogImage?: string
  convTrack?: boolean
  /** v1.40 创建时附加的标签 ID */
  tagIds?: number[]
}

export async function createLink(
  url: string,
  custom = '',
  expireDays = 0,
  title = '',
  domainId?: number | null,
  password = '',
  groupName = '',
  limits: MemberLinkCreateLimits = {}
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
      ...(limits.maxVisits ? { max_visits: limits.maxVisits } : {}),
      forward_query: Boolean(limits.forwardQuery),
      forward_path: Boolean(limits.forwardPath),
      og_title: limits.ogTitle || '',
      og_description: limits.ogDescription || '',
      og_image: limits.ogImage || '',
      conv_track: Boolean(limits.convTrack),
      tag_ids: limits.tagIds || []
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

/** 会员导入预览逐行结果（v1.25，与正式导入共享解析与行上限，不写库） */
export interface MemberImportPreviewRow {
  index: number
  url: string
  title?: string
  custom?: string
  expire_days?: number
  status: 'ok' | 'duplicate' | 'error'
  message?: string
  warning?: string
  existing_uid?: string
}

export interface MemberImportPreviewResult {
  total: number
  valid: number
  invalid: number
  duplicate: number
  rows: MemberImportPreviewRow[]
  total_rows: number
  processed: number
  truncated: boolean
}

/** 导入预览校验（v1.25）：与正式导入同一解析/校验口径，不写入数据 */
export function previewMemberImport(content: string): Promise<MemberImportPreviewResult> {
  return go('/member/api/links/import/preview', {
    method: 'POST',
    body: JSON.stringify({ content })
  })
}

/* ------------------ v1.25 转化追踪数据（仅本人短链） ------------------ */

export interface MemberConversionQuery {
  event?: string
  uid?: string
  keyword?: string
  date_from?: string
  date_to?: string
  page?: number
  per_page?: number
}

function conversionQueryString(params: Record<string, string | number | undefined>): string {
  const qs = new URLSearchParams()
  Object.keys(params).forEach((k) => {
    const v = params[k]
    if (v !== undefined && v !== '') qs.set(k, String(v))
  })
  const q = qs.toString()
  return q ? `?${q}` : ''
}

export function listMemberConversions(params: MemberConversionQuery = {}): Promise<ConversionListResult> {
  const q = conversionQueryString({
    event: params.event,
    uid: params.uid,
    keyword: params.keyword,
    date_from: params.date_from,
    date_to: params.date_to,
    page: params.page,
    per_page: params.per_page
  })
  return go('/member/api/conversions' + q)
}

export function getMemberConversionSummary(
  params: { date_from?: string; date_to?: string } = {}
): Promise<ConversionSummaryResult> {
  const q = conversionQueryString({ date_from: params.date_from, date_to: params.date_to })
  return go('/member/api/conversions/summary' + q)
}

export type { ConversionEvent, ConversionSummaryResult }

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

export interface MemberLinkUpdate {
  long_url?: string
  title?: string
  expire_days?: number
  password?: string
  /** v1.24 增长字段（三态：省略=不修改，空串/false 之外显式值才修改） */
  forward_query?: boolean
  forward_path?: boolean
  og_title?: string
  og_description?: string
  og_image?: string
  conv_track?: boolean
  /** v1.40 标签（三态：省略=不修改，空数组=清空） */
  tag_ids?: number[]
}

export async function updateLink(id: number, data: MemberLinkUpdate): Promise<MemberLink> {
  return go(`/member/api/links/${id}`, {
    method: 'PUT',
    body: JSON.stringify(data)
  })
}

/** 上传会员自己的 Open Graph 预览图片（≤512 KB 的 PNG / JPEG / WebP / GIF data URL，v1.24） */
export async function uploadMemberOGImage(
  dataUrl: string
): Promise<{ token: string; url: string; mime: string; size_bytes: number }> {
  return go('/member/api/og-images', {
    method: 'POST',
    body: JSON.stringify({ data: dataUrl })
  })
}

/** 读取本人短链的条件跳转规则（v1.24） */
export function listMemberLinkRules(id: number): Promise<LinkRuleResult> {
  return go(`/member/api/links/${id}/rules`)
}

/** 全量保存本人短链的条件跳转规则（空数组清空，v1.24） */
export function saveMemberLinkRules(id: number, rules: LinkRule[]): Promise<LinkRuleResult> {
  return go(`/member/api/links/${id}/rules`, {
    method: 'PUT',
    body: JSON.stringify({ rules })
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
export function enableTotp(password: string, code: string, secret: string): Promise<{ recovery_codes: string[] }> {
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

/* ---------------- v1.26 会员级 UTM 预设 ---------------- */
export interface MemberUTMPreset {
  id: number
  name: string
  source: string
  medium: string
  campaign: string
  term: string
  content: string
  created_at?: string
  updated_at?: string
}

export interface MemberUTMPresetInput {
  name: string
  source?: string
  medium?: string
  campaign?: string
  term?: string
  content?: string
}

export function listMemberUTMPresets(): Promise<MemberUTMPreset[]> {
  return go('/member/api/utm-presets')
}

export function createMemberUTMPreset(data: MemberUTMPresetInput): Promise<MemberUTMPreset> {
  return go('/member/api/utm-presets', { method: 'POST', body: JSON.stringify(data) })
}

export function deleteMemberUTMPreset(id: number): Promise<{ deleted: boolean }> {
  return go(`/member/api/utm-presets/${id}`, { method: 'DELETE' })
}

/* ---------------- v1.26 会员个人主页（Link-in-bio，仅本人主页） ---------------- */
export type MemberBioPage = BioPage
export type MemberBioPagePayload = BioPagePayload

export function listMemberBioPages(): Promise<MemberBioPage[]> {
  return go('/member/api/bio-pages')
}

export function getMemberBioPage(id: number): Promise<MemberBioPage> {
  return go(`/member/api/bio-pages/${id}`)
}

export function createMemberBioPage(data: MemberBioPagePayload): Promise<MemberBioPage> {
  return go('/member/api/bio-pages', { method: 'POST', body: JSON.stringify(data) })
}

export function updateMemberBioPage(id: number, data: MemberBioPagePayload): Promise<MemberBioPage> {
  return go(`/member/api/bio-pages/${id}`, { method: 'PUT', body: JSON.stringify(data) })
}

export function deleteMemberBioPage(id: number): Promise<{ deleted: boolean }> {
  return go(`/member/api/bio-pages/${id}`, { method: 'DELETE' })
}

/* ---------------- v1.32 会员个人主页留资线索（仅本人主页） ---------------- */
export type MemberBioLead = BioLead
export type MemberBioLeadPage = BioLeadPage

export function listMemberBioLeads(pageId: number, page = 1, perPage = 20): Promise<MemberBioLeadPage> {
  return go(`/member/api/bio-pages/${pageId}/leads?page=${page}&per_page=${perPage}`)
}

export function deleteMemberBioLead(pageId: number, leadId: number): Promise<{ deleted: boolean }> {
  return go(`/member/api/bio-pages/${pageId}/leads/${leadId}`, { method: 'DELETE' })
}

/** 导出个人主页留资线索 CSV（直接触发浏览器下载） */
export async function exportMemberBioLeads(pageId: number, slug = 'bio'): Promise<void> {
  const res = await fetch(`/member/api/bio-pages/${pageId}/leads/export`, { credentials: 'same-origin' })
  if (!res.ok) {
    if (res.status === 401 || res.status === 403) {
      throw new Error('登录状态已失效，请重新登录后再导出')
    }
    const body = await res.json().catch(() => null)
    throw new Error(body?.msg || `导出失败（${res.status}）`)
  }
  downloadBlob(await res.blob(), `bio-${slug}-leads.csv`)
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
export async function exportMemberLinkQRCodes(ids: number[], style: MemberQRCodeStyle = {}): Promise<Blob> {
  const res = await fetch('/member/api/links/qrcodes', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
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
