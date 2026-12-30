import request, { type PageParams, type PageResult } from './request'
import type { TagBrief } from './tags'

/** 短链状态：1=启用 0=禁用 2=过期 */
export type ShortUrlStatus = 0 | 1 | 2

export interface ShortUrl {
  id: number
  uid: string
  long_url: string
  url_hash: string
  title: string | null
  category_id: number | null
  category_name?: string
  clicks: number
  status: ShortUrlStatus
  expire_at: string | null
  /** 生效时间：NULL 立即生效；未来时间在到期前返回 403「尚未生效」 */
  start_at?: string | null
  /** 最大访问次数：NULL 不限；1 = 一次性链接 */
  max_visits?: number | null
  /** 已消耗访问次数（达到 max_visits 后双路径返回 410） */
  visit_count?: number
  /** 查询参数透传（v1.19）：访客查询串合并到跳转目标 */
  forward_query?: boolean
  /** 额外路径转发（v1.28）：/<短码>/<额外路径> 追加到目标 */
  forward_path?: boolean
  /** 自定义 Open Graph 链接预览（v1.19） */
  og_title?: string
  og_description?: string
  og_image?: string
  /** 转化追踪（v1.21）：跳转目标附加 dwz_cid */
  conv_track?: boolean
  /** 跳转中间页与图片像素信标（v1.31） */
  interstitial_enabled?: boolean
  interstitial_title?: string
  interstitial_message?: string
  interstitial_delay?: number
  pixels?: LinkPixel[]
  /** 公开只读统计分享 token（v1.31）；仅开启后非空 */
  public_stats_token?: string
  /** 内部备注（v1.32）：仅管理台可见，不对外展示 */
  notes?: string
  created_by: number | null
  creator_name?: string
  source: string
  ip: string | null
  domain_id?: number | null
  domain?: string
  has_password?: boolean
  short_url?: string
  /** v1.40 链接标签（工作区内共享、多对多） */
  tags?: TagBrief[]
  /** 目标地址健康巡检（P1-5）：unknown / healthy / warning / broken */
  health_status?: LinkHealthState
  health_http_status?: number
  health_error?: string
  health_final_url?: string
  health_fail_count?: number
  health_checked_at?: string | null
  created_at: string
  updated_at: string
}

export type LinkHealthState = 'unknown' | 'healthy' | 'warning' | 'broken'

export interface ShortUrlQuery extends PageParams {
  keyword?: string
  status?: ShortUrlStatus | ''
  category_id?: number | ''
  /** 按绑定域名筛选（#43：后端一直支持，此前前端没有可发的字段） */
  domain_id?: number | ''
  /** 按所属会员筛选 */
  member_id?: number | ''
  /** 按创建者（管理员）筛选 */
  created_by?: number | ''
  date_from?: string
  date_to?: string
  sort?: string
  order?: 'asc' | 'desc'
  /** 1=只看已删除（回收站） */
  include_deleted?: 1 | 0
  /** 按目标健康状态筛选（P1-5） */
  health?: LinkHealthState | ''
  /** 按标签筛选（v1.40，逗号分隔的标签 ID，多个标签为 AND 关系） */
  tag_ids?: string
}

export interface ShortUrlPayload {
  long_url: string
  uid?: string
  title?: string
  category_id?: number | null
  expire_days?: number | null
  expire_at?: string | null
  /** 生效时间 YYYY-MM-DD HH:MM:SS；编辑时省略=不修改，""=清除 */
  start_at?: string
  /** 最大访问次数；编辑时省略=不修改，0=清除上限 */
  max_visits?: number
  status?: ShortUrlStatus
  domain_id?: number | null
  /** 访问密码；编辑时省略=不修改，空串=清除 */
  password?: string
  /** 查询参数透传（v1.19） */
  forward_query?: boolean
  /** 额外路径转发（v1.28） */
  forward_path?: boolean
  /** Open Graph 链接预览（v1.19，空串清除） */
  og_title?: string
  og_description?: string
  og_image?: string
  /** 转化追踪（v1.21）：跳转目标附加 dwz_cid 点击标识 */
  conv_track?: boolean
  /** 中间页与像素（v1.31；编辑时省略不修改，空串/空数组清除） */
  interstitial_enabled?: boolean
  interstitial_title?: string
  interstitial_message?: string
  interstitial_delay?: number
  pixels?: LinkPixel[]
  /** 内部备注（v1.32；编辑时省略不修改，空串清除） */
  notes?: string
  /** 标签（v1.40）：创建时附加；编辑时省略=不修改，空数组=清空 */
  tag_ids?: number[]
}

/** 链接级图片像素信标（v1.31）：meta / google / baidu 填 ID，custom 填 http(s) 图片地址 */
export interface LinkPixel {
  type: 'meta' | 'google' | 'baidu' | 'custom'
  id?: string
  url?: string
}

export interface PublicStatsShareResult {
  enabled: boolean
  token: string
  url: string
  short_url?: string
}

/** 开启短链的公开只读统计分享（生成或复用一个 32 位 token） */
export function enableShortUrlPublicStats(id: number): Promise<PublicStatsShareResult> {
  return request.post<PublicStatsShareResult>(`/short-urls/${id}/public-stats`)
}

/** 关闭公开统计分享（原分享链接立即失效） */
export function disableShortUrlPublicStats(id: number): Promise<PublicStatsShareResult> {
  return request.delete<PublicStatsShareResult>(`/short-urls/${id}/public-stats`)
}

/** 分页列表 */
export function listShortUrls(params: ShortUrlQuery): Promise<PageResult<ShortUrl>> {
  return request.get<PageResult<ShortUrl>>('/short-urls', { params })
}

/** 详情 */
export function getShortUrl(id: number): Promise<ShortUrl> {
  return request.get<ShortUrl>(`/short-urls/${id}`)
}

/**
 * 创建短链的请求体映射。
 * 表单/编辑接口用 long_url、uid，但 POST /short-urls 的契约是 url、custom
 * （见 backend/internal/handler/short_url.go 的 CreateShortUrlRequest）。
 * 直接把表单对象 POST 出去会得到「url 不能为空」，这里显式转换收口。
 */
export function buildAdminCreatePayload(data: ShortUrlPayload) {
  return {
    url: data.long_url?.trim(),
    custom: data.uid?.trim(),
    expire_days: data.expire_days,
    domain_id: data.domain_id,
    password: data.password,
    start_at: data.start_at || undefined,
    max_visits: data.max_visits || undefined,
    // v1.19/v1.21 增长选项：此前创建映射遗漏这些字段，导致新建时勾选的透传 /
    // OG 预览 / 转化追踪在创建后丢失，只有编辑一次才生效。
    forward_query: data.forward_query,
    forward_path: data.forward_path,
    og_title: data.og_title,
    og_description: data.og_description,
    og_image: data.og_image,
    conv_track: data.conv_track,
    // v1.31/v1.32：此前创建映射遗漏中间页 / 像素 / 备注，导致新建表单里填的
    // 这些项保存后丢失，只有再编辑一次才生效。
    interstitial_enabled: data.interstitial_enabled,
    interstitial_title: data.interstitial_title,
    interstitial_message: data.interstitial_message,
    interstitial_delay: data.interstitial_delay,
    pixels: data.pixels,
    notes: data.notes,
    tag_ids: data.tag_ids
  }
}

/** 创建短链 */
export function createShortUrl(data: ShortUrlPayload): Promise<ShortUrl> {
  return request.post<ShortUrl>('/short-urls', buildAdminCreatePayload(data))
}

/** 编辑短链 */
export function updateShortUrl(id: number, data: Partial<ShortUrlPayload>): Promise<ShortUrl> {
  return request.put<ShortUrl>(`/short-urls/${id}`, data)
}

/**
 * 删除结果。当后台本地删除成功、但公共库 wjoy_log 同步失败时，
 * `public_sync_failed` 为 true 并带回未同步的 UID（由定时对账自动重试）。
 */
export interface DeleteResult {
  deleted?: boolean
  public_sync_failed?: boolean
  sync_failed_uids?: string[]
  warning?: string
}

/** 删除（软删除） */
export function removeShortUrl(id: number): Promise<DeleteResult | null> {
  return request.delete<DeleteResult | null>(`/short-urls/${id}`)
}

/** 批量删除 */
export function batchRemoveShortUrls(ids: number[]): Promise<DeleteResult> {
  return request.post<DeleteResult>('/short-urls/batch-delete', { ids })
}

/** 恢复已删除短链（回收站） */
export function restoreShortUrl(id: number): Promise<ShortUrl> {
  return request.post<ShortUrl>(`/short-urls/${id}/restore`)
}

/** 批量更新（状态/有效期） */
/* ---------------- v1.32 协作：批量查找替换 / 变更历史 ---------------- */

export interface BatchReplaceItem {
  id: number
  uid: string
  title: string
  before: string
  after: string
  valid: boolean
  reason?: string
}

export interface BatchReplaceResult {
  dry_run: boolean
  matched: number
  unchanged: number
  updated: number
  skipped: number
  items: BatchReplaceItem[]
}

export interface BatchReplacePayload {
  ids: number[]
  old: string
  new: string
  dry_run?: boolean
}

/** 批量查找替换短链目标地址：dry_run=true 仅预览不写库 */
export function batchReplaceShortUrls(data: BatchReplacePayload): Promise<BatchReplaceResult> {
  return request.post<BatchReplaceResult>('/short-urls/batch-replace', data)
}

export interface ShortUrlHistoryEntry {
  id: number
  user_id: number | null
  action: string
  resource: string
  resource_id: string
  detail?: Record<string, unknown> | null
  ip: string
  user_agent: string
  created_at: string
}

/** 单条短链的变更历史（来自审计日志，最新在前） */
export function getShortUrlHistory(id: number): Promise<ShortUrlHistoryEntry[]> {
  return request.get<ShortUrlHistoryEntry[]>(`/short-urls/${id}/history`)
}

export function batchUpdateShortUrls(
  ids: number[],
  data: { status?: number; expire_days?: number }
): Promise<{ updated: number }> {
  return request.post<{ updated: number }>('/short-urls/batch-update', { ids, ...data })
}

export interface LinkStat {
  uid: string
  total: number
  trend: { label: string; clicks: number }[]
  referrers: { label: string; clicks: number }[]
  referrer_types?: { label: string; clicks: number }[]
  devices?: { label: string; clicks: number }[]
  browsers?: { label: string; clicks: number }[]
  countries?: { label: string; clicks: number }[]
}

/** 单链统计数据 */
export function getShortUrlStats(id: number): Promise<LinkStat> {
  return request.get<LinkStat>(`/stats/link/${id}`)
}

export interface LinkCheckResult {
  id: number
  url: string
  ok: boolean
  status: number
  error?: string
}

/** 链接健康检查（HEAD 目标 URL） */
export function checkShortUrl(id: number): Promise<LinkCheckResult> {
  return request.get<LinkCheckResult>(`/short-urls/${id}/check`)
}

export interface BatchCreateResult {
  results: ShortUrl[]
  errors: string[]
  total: number
}

/** 批量创建 */
export function batchCreateShortUrls(urls: string[], domainId?: number | null): Promise<BatchCreateResult> {
  return request.post<BatchCreateResult>('/short-urls/batch-create', {
    urls,
    domain_id: domainId || undefined
  })
}

/** 导出 CSV（二进制流） */
export function exportShortUrlsCsv(params: Omit<ShortUrlQuery, 'page' | 'per_page'>): Promise<Blob> {
  return request.get<Blob>('/short-urls/export', { params, responseType: 'blob' })
}

export interface ImportResult {
  results: ShortUrl[]
  errors: string[]
  total: number
}

export interface ImportShortUrlPayload {
  format?: 'csv' | 'json' | 'sql'
  content: string
  /** 导入来源（v1.18）：generic 通用 CSV/JSON；bitly / yourls / kutt / shlink 三方导出（YOURLS 另支持 mysqldump SQL 导出文件） */
  source?: 'generic' | 'bitly' | 'yourls' | 'kutt' | 'shlink'
  domain_id?: number | null
}

export interface ImportPreviewRow {
  index: number
  url: string
  title?: string
  custom?: string
  status: 'ok' | 'duplicate' | 'error'
  message?: string
  warning?: string
  existing_uid?: string
}

export interface ImportPreviewResult {
  total: number
  valid: number
  invalid: number
  duplicate: number
  rows: ImportPreviewRow[]
}

function importPayload(data: ImportShortUrlPayload) {
  return {
    format: data.format,
    content: data.content,
    source: data.source && data.source !== 'generic' ? data.source : undefined,
    domain_id: data.domain_id || undefined
  }
}

/** CSV/JSON 导入 */
export function importShortUrls(data: ImportShortUrlPayload): Promise<ImportResult> {
  return request.post<ImportResult>('/short-urls/import', importPayload(data))
}

/** 导入预览校验（v1.23）：与正式导入同一解析/校验口径，不写入数据 */
export function previewImportShortUrls(data: ImportShortUrlPayload): Promise<ImportPreviewResult> {
  return request.post<ImportPreviewResult>('/short-urls/import/preview', importPayload(data))
}

/** 二维码导出样式（与后端 handler.QRExportRequest 一一对应） */
export interface QRCodeStylePayload {
  /** 渲染边长 px，128–1024（默认 320） */
  size?: number
  /** 静区边距（模块数），0–10（默认 2） */
  margin?: number
  /** 前景色 #RRGGBB */
  foreground?: string
  /** 背景色 #RRGGBB，不能与前景色相同 */
  background?: string
  /** 纠错级别，含中心 Logo 时建议 H */
  level?: 'L' | 'M' | 'Q' | 'H'
  /** 中心 Logo：data URL 或裸 base64（仅 PNG/JPEG/GIF，≤256KB）；不接受远程 URL */
  logo?: string
  /** v1.31 二维码 2.0：格式 / 模板 / 模块样式 / 文案 */
  format?: 'png' | 'svg' | 'pdf'
  template?: 'plain' | 'card' | 'poster'
  shape?: 'square' | 'rounded' | 'dots'
  title?: string
  caption?: string
}

export interface BatchQRCodePayload extends QRCodeStylePayload {
  ids: number[]
}

/** 批量导出二维码（ZIP 内含每链一个 PNG） */
export function exportShortUrlQRCodes(data: BatchQRCodePayload): Promise<Blob> {
  return request.post<Blob>('/short-urls/qrcodes', data, { responseType: 'blob' })
}

/* ---------------- 条件重定向规则（v1.16） ----------------
 * 每条短链可配置 0..20 条规则，按 priority 升序（同级按保存顺序）求值，
 * 首条命中即生效；动作支持单一跳转（redirect）与 A/B 权重分流（ab）。
 * 规则语义在 Go /r/:code 与 PHP do.php 两条跳转路径完全一致。
 */
export type LinkRuleQueryOp = 'eq' | 'ne' | 'contains' | 'present' | 'absent'

export interface LinkRuleQueryCond {
  key: string
  op: LinkRuleQueryOp
  value?: string
}

export interface LinkRuleTimeRange {
  start: string
  end: string
}

export interface LinkRuleDateRange {
  start?: string
  end?: string
}

export interface LinkRuleConditions {
  devices?: string[]
  languages?: string[]
  countries?: string[]
  ips?: string[]
  query?: LinkRuleQueryCond[]
  /** v1.31：操作系统 / 浏览器 / 星期 / 时间段 / 日期范围 / 来源域名 / 省 / 市 */
  os?: string[]
  browsers?: string[]
  weekdays?: number[]
  time_ranges?: LinkRuleTimeRange[]
  date_range?: LinkRuleDateRange
  referers?: string[]
  provinces?: string[]
  cities?: string[]
}

export interface LinkRuleTarget {
  url: string
  weight: number
}

export interface LinkRule {
  id?: number
  name?: string
  priority: number
  enabled: boolean
  conditions: LinkRuleConditions
  action: 'redirect' | 'ab'
  target_url: string
  targets?: LinkRuleTarget[]
}

export interface LinkRuleResult {
  short_url_id: number
  uid: string
  rules: LinkRule[]
}

/** 读取短链的条件重定向规则 */
export function listShortUrlRules(id: number): Promise<LinkRuleResult> {
  return request.get<LinkRuleResult>(`/short-urls/${id}/rules`)
}

/** 全量保存短链的条件重定向规则（空数组表示清空全部规则） */
export function saveShortUrlRules(id: number, rules: LinkRule[]): Promise<LinkRuleResult> {
  return request.put<LinkRuleResult>(`/short-urls/${id}/rules`, { rules })
}

/* ---------------- 收尾增强（v1.20）：远端导入 / UTM 预设 / OG 上传 / 示例数据 ---------------- */

/** 从三方平台 REST API 直接拉取短链并导入（仅支持 shlink / kutt / bitly） */
export interface RemoteImportPayload {
  source: 'shlink' | 'kutt' | 'bitly'
  base_url: string
  api_key: string
  max_items?: number
  domain_id?: number | null
}

export function importShortUrlsRemote(data: RemoteImportPayload): Promise<ImportResult> {
  return request.post<ImportResult>('/short-urls/import-remote', data)
}

/** 工作区级 UTM 预设模板 */
export interface UTMPreset {
  id: number
  workspace_id: number
  name: string
  source: string
  medium: string
  campaign: string
  term: string
  content: string
  created_at?: string
  updated_at?: string
}

export interface UTMPresetPayload {
  name: string
  source?: string
  medium?: string
  campaign?: string
  term?: string
  content?: string
}

export function listUTMPresets(): Promise<UTMPreset[]> {
  return request.get<UTMPreset[]>('/utm-presets')
}

export function createUTMPreset(data: UTMPresetPayload): Promise<UTMPreset> {
  return request.post<UTMPreset>('/utm-presets', data)
}

export function deleteUTMPreset(id: number): Promise<{ deleted: boolean }> {
  return request.delete<{ deleted: boolean }>(`/utm-presets/${id}`)
}

/** Open Graph 预览图片本地上传结果 */
export interface OGImageUploadResult {
  token: string
  url: string
  mime: string
  size_bytes: number
}

export function uploadOGImage(dataUrl: string): Promise<OGImageUploadResult> {
  return request.post<OGImageUploadResult>('/og-images', { data: dataUrl })
}

/** 新装示例数据（is_demo=1，可在仪表盘一键清理） */
export interface DemoSeedResult {
  created: number
  existing: number
  links: { id: number; uid: string; short_url: string; title: string }[]
}

export function seedDemoData(): Promise<DemoSeedResult> {
  return request.post<DemoSeedResult>('/demo/seed')
}

export function cleanupDemoData(): Promise<{ deleted: number }> {
  return request.delete<{ deleted: number }>('/demo/cleanup')
}
