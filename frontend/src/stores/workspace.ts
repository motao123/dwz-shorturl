import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { listWorkspaces, type Workspace } from '@/api/workspaces'

export const WORKSPACE_STORAGE_KEY = 'dwz_workspace_id'

function readStoredId(): number {
  try {
    const raw = localStorage.getItem(WORKSPACE_STORAGE_KEY)
    const n = raw ? Number(raw) : 0
    return Number.isFinite(n) && n > 0 ? n : 0
  } catch {
    return 0
  }
}

// 当前工作区由浏览器记住（localStorage），请求拦截器把它写入 X-Workspace-Id；
// 后端在每次请求时校验成员关系，前端的 id 只是「当前选择」而非权限依据。
export const useWorkspaceStore = defineStore('workspace', () => {
  const workspaces = ref<Workspace[]>([])
  const currentId = ref<number>(readStoredId())
  const loaded = ref(false)
  const loading = ref(false)

  const current = computed(() => workspaces.value.find((w) => w.id === currentId.value) || null)
  const currentRole = computed(() => current.value?.my_role || 'member')

  function persist() {
    try {
      if (currentId.value > 0) localStorage.setItem(WORKSPACE_STORAGE_KEY, String(currentId.value))
      else localStorage.removeItem(WORKSPACE_STORAGE_KEY)
    } catch {
      /* localStorage 不可用时仅影响刷新后的默认选择 */
    }
  }

  /** 拉取可访问工作区；若记住的 id 已无效则回退到第一个可用工作区 */
  async function load(): Promise<void> {
    if (loading.value) return
    loading.value = true
    try {
      const list = await listWorkspaces()
      workspaces.value = Array.isArray(list) ? list : []
      loaded.value = true
      if (!workspaces.value.some((w) => w.id === currentId.value)) {
        currentId.value = workspaces.value[0]?.id ?? 0
      }
      persist()
    } catch {
      // 加载失败时保留上次已知状态；网络/权限错误由具体请求提示
      workspaces.value = []
      loaded.value = true
    } finally {
      loading.value = false
    }
  }

  function setCurrent(id: number): void {
    if (!workspaces.value.some((w) => w.id === id)) return
    currentId.value = id
    persist()
  }

  function reset(): void {
    workspaces.value = []
    currentId.value = 0
    loaded.value = false
    try {
      localStorage.removeItem(WORKSPACE_STORAGE_KEY)
    } catch {
      /* ignore */
    }
  }

  return { workspaces, currentId, current, currentRole, loaded, loading, load, setCurrent, reset }
})
