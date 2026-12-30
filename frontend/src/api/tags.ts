import request from './request'

/** 链接标签（v1.40）：工作区内共享，可挂到多条短链上。 */
export interface Tag {
  id: number
  workspace_id?: number
  name: string
  color?: string
  link_count?: number
  created_at?: string
  updated_at?: string
}

export interface TagBrief {
  id: number
  name: string
  color?: string
}

export interface TagPayload {
  name: string
  color?: string
}

export interface BatchTagsPayload {
  ids: number[]
  add_tag_ids?: number[]
  remove_tag_ids?: number[]
}

export interface BatchTagsResult {
  updated: number
  added: number
  removed: number
}

/** 工作区标签列表（含每条标签关联的未删除短链数） */
export function listTags(): Promise<Tag[]> {
  return request.get<Tag[]>('/tags')
}

/** 新建标签（同名已存在时返回业务错误） */
export function createTag(data: TagPayload): Promise<Tag> {
  return request.post<Tag>('/tags', data)
}

/** 重命名 / 修改标签颜色 */
export function updateTag(id: number, data: TagPayload): Promise<Tag> {
  return request.put<Tag>(`/tags/${id}`, data)
}

/** 删除标签（仅解除与短链的关联，不删除短链） */
export function deleteTag(id: number): Promise<{ deleted: boolean }> {
  return request.delete<{ deleted: boolean }>(`/tags/${id}`)
}

/** 批量添加 / 移除短链标签 */
export function batchTagShortUrls(data: BatchTagsPayload): Promise<BatchTagsResult> {
  return request.post<BatchTagsResult>('/short-urls/batch-tags', data)
}

/** CSP 安全调色板：键与后端 AllowedTagColors 一致，UI 以 CSS class 渲染。 */
export const TAG_COLORS: { value: string; label: string }[] = [
  { value: '', label: '默认' },
  { value: 'blue', label: '蓝色' },
  { value: 'green', label: '绿色' },
  { value: 'orange', label: '橙色' },
  { value: 'red', label: '红色' },
  { value: 'purple', label: '紫色' },
  { value: 'cyan', label: '青色' },
  { value: 'pink', label: '粉色' },
  { value: 'gray', label: '灰色' }
]
