import request from './request'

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

/** Link-in-bio 公网个人主页 /bio/:slug（v1.21） */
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
}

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
