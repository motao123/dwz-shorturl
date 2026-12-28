import request, { type PageResult } from './request'

/** Link-in-bio 个人主页下的单个链接（v1.21） */
export interface BioLink {
  id?: number
  bio_page_id?: number
  title: string
  url: string
  description: string
  sort_order?: number
  clicks?: number
}

/** 社交图标平台（与后端 handler/bio_meta.go 白名单一致，v1.32） */
export type BioSocialPlatform =
  | 'website'
  | 'github'
  | 'x'
  | 'weibo'
  | 'bilibili'
  | 'zhihu'
  | 'douyin'
  | 'xiaohongshu'
  | 'wechat'
  | 'email'
  | 'telegram'
  | 'youtube'
  | 'linkedin'
  | 'rss'

export interface BioSocial {
  platform: BioSocialPlatform
  url: string
}

export type BioButtonStyle = 'rounded' | 'pill' | 'square'

/** Link-in-bio 公网个人主页 /bio/:slug（v1.21，v1.32 扩展 Bio 2.0） */
export interface BioPage {
  id: number
  workspace_id?: number
  /** 0/缺省 = 管理台工作区主页；>0 = 会员中心个人主页（v1.26） */
  member_id?: number
  slug: string
  title: string
  bio: string
  avatar_url: string
  theme: 'light' | 'dark' | 'auto'
  published: boolean
  views: number
  /** v1.32 Bio 2.0：配色 / 按钮样式 / 名片信息 / 社交图标 / 留资表单 */
  accent_color?: string
  button_style?: BioButtonStyle
  company?: string
  role?: string
  location?: string
  contact_email?: string
  contact_phone?: string
  socials?: BioSocial[]
  lead_form_enabled?: boolean
  lead_form_title?: string
  lead_form_note?: string
  lead_count?: number
  links?: BioLink[]
  link_count?: number
  click_total?: number
  created_at?: string
  updated_at?: string
}

export interface BioPagePayload {
  slug: string
  title: string
  bio?: string
  avatar_url?: string
  theme?: 'light' | 'dark' | 'auto'
  published?: boolean
  links?: BioLink[]
  accent_color?: string
  button_style?: BioButtonStyle
  company?: string
  role?: string
  location?: string
  contact_email?: string
  contact_phone?: string
  socials?: BioSocial[]
  lead_form_enabled?: boolean
  lead_form_title?: string
  lead_form_note?: string
}

/** 留资表单提交记录（v1.32） */
export interface BioLead {
  id: number
  bio_page_id: number
  name: string
  email: string
  phone: string
  message: string
  ip: string
  user_agent: string
  created_at: string
}

export type BioLeadPage = PageResult<BioLead>

export function listBioPages(): Promise<BioPage[]> {
  return request.get<BioPage[]>('/bio-pages')
}

export function getBioPage(id: number): Promise<BioPage> {
  return request.get<BioPage>(`/bio-pages/${id}`)
}

export function createBioPage(data: BioPagePayload): Promise<BioPage> {
  return request.post<BioPage>('/bio-pages', data)
}

export function updateBioPage(id: number, data: BioPagePayload): Promise<BioPage> {
  return request.put<BioPage>(`/bio-pages/${id}`, data)
}

export function deleteBioPage(id: number): Promise<{ deleted: boolean }> {
  return request.delete<{ deleted: boolean }>(`/bio-pages/${id}`)
}

/* ---------------- v1.32 留资线索（管理台） ---------------- */

export function listBioLeads(pageId: number, page = 1, perPage = 20): Promise<BioLeadPage> {
  return request.get<BioLeadPage>(`/bio-pages/${pageId}/leads`, { params: { page, per_page: perPage } })
}

export function deleteBioLead(pageId: number, leadId: number): Promise<{ deleted: boolean }> {
  return request.delete<{ deleted: boolean }>(`/bio-pages/${pageId}/leads/${leadId}`)
}

export function exportBioLeads(pageId: number): Promise<Blob> {
  return request.get<Blob>(`/bio-pages/${pageId}/leads/export`, { responseType: 'blob' })
}
