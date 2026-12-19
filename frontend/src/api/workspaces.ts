import request from './request'

export type WorkspaceRole = 'owner' | 'admin' | 'member'

export interface Workspace {
  id: number
  name: string
  description: string
  owner_id: number
  status: number
  created_at: string
  updated_at: string
  my_role?: WorkspaceRole | string
  member_count?: number
}

export interface WorkspaceMember {
  id: number
  workspace_id: number
  user_id: number
  role: WorkspaceRole | string
  username?: string
  email?: string
  display_name?: string
  created_at: string
}

export interface WorkspacePayload {
  name: string
  description?: string
}

/** 当前管理员可访问的工作区列表（超级管理员可见全部） */
export function listWorkspaces(): Promise<Workspace[]> {
  return request.get<Workspace[]>('/workspaces')
}

/** 新建工作区（创建者自动成为所有者） */
export function createWorkspace(data: WorkspacePayload): Promise<Workspace> {
  return request.post<Workspace>('/workspaces', data)
}

/** 修改工作区名称与说明 */
export function updateWorkspace(id: number, data: WorkspacePayload): Promise<Workspace> {
  return request.put<Workspace>(`/workspaces/${id}`, data)
}

/** 停用（软删除）非默认工作区 */
export function deleteWorkspace(id: number): Promise<null> {
  return request.delete<null>(`/workspaces/${id}`)
}

/** 工作区成员列表 */
export async function listWorkspaceMembers(id: number): Promise<WorkspaceMember[]> {
  const res = await request.get<{ members: WorkspaceMember[] }>(`/workspaces/${id}/members`)
  return res?.members ?? []
}

/** 按用户名或邮箱把管理员加入工作区 */
export function addWorkspaceMember(id: number, login: string, role: WorkspaceRole): Promise<WorkspaceMember> {
  return request.post<WorkspaceMember>(`/workspaces/${id}/members`, { login, role })
}

/** 调整成员的工作区角色 */
export function updateWorkspaceMember(id: number, userId: number, role: WorkspaceRole): Promise<null> {
  return request.put<null>(`/workspaces/${id}/members/${userId}`, { role })
}

/** 移除工作区成员 */
export function removeWorkspaceMember(id: number, userId: number): Promise<null> {
  return request.delete<null>(`/workspaces/${id}/members/${userId}`)
}
