<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { Plus, EditPen, Delete, Refresh, SwitchButton, UserFilled, OfficeBuilding } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { useAuthStore } from '@/stores/auth'
import { useWorkspaceStore } from '@/stores/workspace'
import { t } from '@/i18n'
import {
  createWorkspace,
  updateWorkspace,
  deleteWorkspace,
  listWorkspaceMembers,
  addWorkspaceMember,
  updateWorkspaceMember,
  removeWorkspaceMember,
  type Workspace,
  type WorkspaceMember,
  type WorkspaceRole
} from '@/api/workspaces'

const authStore = useAuthStore()
const wsStore = useWorkspaceStore()

const loading = ref(false)
const rows = computed(() => wsStore.workspaces)
const isSuper = computed(() => authStore.isSuperAdmin)
const isDemoReadonly = computed(() => authStore.isDemoReadonly)

function roleLabel(role: string | undefined): string {
  if (role === 'owner') return t('所有者')
  if (role === 'admin') return t('管理员')
  return t('成员')
}

function canManage(ws: Workspace): boolean {
  return !isDemoReadonly.value && (isSuper.value || ws.my_role === 'owner' || ws.my_role === 'admin')
}

function canDelete(ws: Workspace): boolean {
  return !isDemoReadonly.value && ws.id !== 1 && (isSuper.value || ws.my_role === 'owner')
}

async function refresh() {
  loading.value = true
  try {
    await wsStore.load()
  } finally {
    loading.value = false
  }
}

function handleSwitch(ws: Workspace) {
  if (ws.id === wsStore.currentId) return
  wsStore.setCurrent(ws.id)
  ElMessage.success(t('已切换到工作区「{name}」，正在刷新页面…', { name: ws.name }))
  window.location.reload()
}

/* ---------------- 新建 / 编辑 ---------------- */
const formVisible = ref(false)
const editingId = ref<number | null>(null)
const saving = ref(false)
const form = reactive({ name: '', description: '' })

function openCreate() {
  editingId.value = null
  form.name = ''
  form.description = ''
  formVisible.value = true
}

function openEdit(ws: Workspace) {
  editingId.value = ws.id
  form.name = ws.name
  form.description = ws.description || ''
  formVisible.value = true
}

async function submitWorkspace() {
  const name = form.name.trim()
  if (!name) {
    ElMessage.warning(t('请填写工作区名称'))
    return
  }
  saving.value = true
  try {
    if (editingId.value) {
      await updateWorkspace(editingId.value, { name, description: form.description.trim() })
      ElMessage.success(t('工作区已更新'))
    } else {
      await createWorkspace({ name, description: form.description.trim() })
      ElMessage.success(t('工作区已创建'))
    }
    formVisible.value = false
    await refresh()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('保存工作区失败'))
  } finally {
    saving.value = false
  }
}

async function handleDelete(ws: Workspace) {
  try {
    await confirmDanger(
      t(
        '确定删除工作区「{name}」吗？该工作区停用后，其中的短链、域名、API 密钥、Webhook 与审计日志将无法再通过控制台访问（数据仍保留在数据库）。',
        { name: ws.name }
      ),
      t('删除工作区'),
      { confirmButtonText: t('删除工作区') }
    )
  } catch {
    return
  }
  const wasCurrent = ws.id === wsStore.currentId
  try {
    await deleteWorkspace(ws.id)
    ElMessage.success(t('工作区已删除'))
    await refresh()
    if (wasCurrent) window.location.reload()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('删除工作区失败'))
  }
}

/* ---------------- 成员管理 ---------------- */
const membersVisible = ref(false)
const membersWorkspace = ref<Workspace | null>(null)
const membersLoading = ref(false)
const members = ref<WorkspaceMember[]>([])
const newLogin = ref('')
const newRole = ref<WorkspaceRole>('member')
const addingMember = ref(false)
const updatingUser = ref<number | null>(null)

async function loadMembers() {
  if (!membersWorkspace.value) return
  membersLoading.value = true
  try {
    members.value = await listWorkspaceMembers(membersWorkspace.value.id)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('加载工作区成员失败'))
  } finally {
    membersLoading.value = false
  }
}

function openMembers(ws: Workspace) {
  membersWorkspace.value = ws
  members.value = []
  newLogin.value = ''
  newRole.value = 'member'
  membersVisible.value = true
  void loadMembers()
}

async function handleAddMember() {
  if (!membersWorkspace.value) return
  const login = newLogin.value.trim()
  if (!login) {
    ElMessage.warning(t('请输入管理员的用户名或邮箱'))
    return
  }
  addingMember.value = true
  try {
    await addWorkspaceMember(membersWorkspace.value.id, login, newRole.value)
    ElMessage.success(t('成员已添加'))
    newLogin.value = ''
    await Promise.all([loadMembers(), refresh()])
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('添加成员失败'))
  } finally {
    addingMember.value = false
  }
}

async function handleRoleChange(member: WorkspaceMember, role: string) {
  if (!membersWorkspace.value) return
  updatingUser.value = member.user_id
  try {
    await updateWorkspaceMember(membersWorkspace.value.id, member.user_id, role as WorkspaceRole)
    ElMessage.success(t('成员角色已更新'))
    await loadMembers()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('更新角色失败'))
    await loadMembers()
  } finally {
    updatingUser.value = null
  }
}

async function handleRemoveMember(member: WorkspaceMember) {
  if (!membersWorkspace.value) return
  const who = member.display_name || member.username || `#${member.user_id}`
  try {
    await confirmDanger(
      t('确定将「{name}」移出工作区「{ws}」吗？移出后该管理员将无法再访问此工作区的数据。', {
        name: who,
        ws: membersWorkspace.value.name
      }),
      t('移除成员'),
      { confirmButtonText: t('移除成员') }
    )
  } catch {
    return
  }
  try {
    await removeWorkspaceMember(membersWorkspace.value.id, member.user_id)
    ElMessage.success(t('成员已移除'))
    await Promise.all([loadMembers(), refresh()])
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('移除成员失败'))
  }
}

onMounted(() => {
  void refresh()
})
</script>

<template>
  <div class="app-page workspaces-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('工作区') }}</h1>
        <p class="app-page__desc">
          {{ t('按团队或业务隔离短链、域名、API 密钥与 Webhook；切换工作区后，列表与统计只展示该工作区内的数据。') }}
        </p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" :loading="loading" @click="refresh">{{ t('刷新') }}</el-button>
        <el-button
          v-if="!isDemoReadonly"
          type="primary"
          :icon="Plus"
          data-testid="workspace-create"
          @click="openCreate"
        >
          {{ t('新建工作区') }}
        </el-button>
      </div>
    </div>

    <div v-if="loading && !rows.length" class="ws-grid">
      <div v-for="i in 3" :key="i" class="ws-card ws-card--skeleton" />
    </div>
    <div v-else-if="rows.length" class="ws-grid">
      <section
        v-for="ws in rows"
        :key="ws.id"
        class="ws-card app-card"
        :class="{ 'ws-card--current': ws.id === wsStore.currentId }"
        data-testid="workspace-card"
      >
        <header class="ws-card__head">
          <span class="ws-card__icon" aria-hidden="true"
            ><el-icon :size="18"><OfficeBuilding /></el-icon
          ></span>
          <div class="ws-card__title-wrap">
            <h2 class="ws-card__title">
              {{ ws.name }}
              <span
                v-if="ws.id === wsStore.currentId"
                class="ws-badge ws-badge--current"
                data-testid="workspace-current-badge"
              >
                {{ t('当前工作区') }}
              </span>
            </h2>
            <p class="ws-card__meta">
              {{ roleLabel(ws.my_role) }} · {{ t('{n} 位成员', { n: ws.member_count ?? 0 }) }}
              <template v-if="ws.created_at">
                · {{ t('创建于 {date}', { date: dayjs(ws.created_at).format('YYYY-MM-DD') }) }}</template
              >
            </p>
          </div>
        </header>
        <p class="ws-card__desc">{{ ws.description || t('暂无说明') }}</p>
        <div class="ws-card__ops">
          <el-button
            v-if="ws.id !== wsStore.currentId"
            size="small"
            type="primary"
            plain
            :icon="SwitchButton"
            data-testid="workspace-switch"
            @click="handleSwitch(ws)"
            >{{ t('切换到此工作区') }}</el-button
          >
          <el-tag v-else size="small" effect="plain" round>{{ t('正在使用') }}</el-tag>
          <el-button size="small" :icon="UserFilled" data-testid="workspace-members-open" @click="openMembers(ws)">
            {{ t('成员') }}（{{ ws.member_count ?? 0 }}）
          </el-button>
          <el-button v-if="canManage(ws)" size="small" :icon="EditPen" @click="openEdit(ws)">{{ t('编辑') }}</el-button>
          <el-button
            v-if="canDelete(ws)"
            size="small"
            type="danger"
            plain
            :icon="Delete"
            data-testid="workspace-delete"
            @click="handleDelete(ws)"
            >{{ t('删除') }}</el-button
          >
        </div>
      </section>
    </div>
    <el-empty v-else :description="t('暂无可访问的工作区')" />

    <!-- 新建 / 编辑工作区 -->
    <el-dialog
      v-model="formVisible"
      :title="editingId ? t('编辑工作区') : t('新建工作区')"
      width="min(520px, 94vw)"
      append-to-body
      :close-on-click-modal="false"
    >
      <el-form label-position="top" @submit.prevent="submitWorkspace">
        <el-form-item :label="t('工作区名称')">
          <el-input
            v-model="form.name"
            maxlength="64"
            show-word-limit
            :placeholder="t('例如：市场部 / 品牌 A')"
            data-testid="workspace-name-input"
          />
        </el-form-item>
        <el-form-item :label="t('说明（可选）')">
          <el-input
            v-model="form.description"
            type="textarea"
            :rows="3"
            maxlength="255"
            show-word-limit
            :placeholder="t('用于说明该工作区的用途或归属团队')"
            data-testid="workspace-desc-input"
          />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="formVisible = false">{{ t('取消') }}</el-button>
        <el-button type="primary" :loading="saving" data-testid="workspace-save" @click="submitWorkspace">
          {{ editingId ? t('保存修改') : t('创建工作区') }}
        </el-button>
      </template>
    </el-dialog>

    <!-- 成员管理 -->
    <el-dialog
      v-model="membersVisible"
      :title="t('工作区成员 · {name}', { name: membersWorkspace?.name ?? '' })"
      width="min(660px, 94vw)"
      append-to-body
    >
      <div class="member-add" v-if="membersWorkspace && canManage(membersWorkspace)">
        <el-input
          v-model="newLogin"
          :placeholder="t('管理员用户名或邮箱')"
          clearable
          data-testid="member-login-input"
          @keyup.enter="handleAddMember"
        />
        <el-select v-model="newRole" class="member-add__role" data-testid="member-role-select">
          <el-option :label="t('成员')" value="member" />
          <el-option :label="t('管理员')" value="admin" />
          <el-option :label="t('所有者')" value="owner" />
        </el-select>
        <el-button type="primary" :loading="addingMember" data-testid="member-add-btn" @click="handleAddMember">
          {{ t('添加成员') }}
        </el-button>
      </div>
      <div v-loading="membersLoading" class="member-list">
        <div v-for="m in members" :key="m.user_id" class="member-row" data-testid="member-row">
          <div class="member-main">
            <span class="member-name">{{ m.display_name || m.username || `#${m.user_id}` }}</span>
            <span class="member-sub">{{ m.username }} · {{ m.email }}</span>
          </div>
          <div class="member-ops">
            <el-select
              v-if="membersWorkspace && canManage(membersWorkspace)"
              :model-value="m.role"
              size="small"
              class="member-role"
              :loading="updatingUser === m.user_id"
              :aria-label="t('成员角色')"
              @change="(v: string) => handleRoleChange(m, v)"
            >
              <el-option :label="t('所有者')" value="owner" />
              <el-option :label="t('管理员')" value="admin" />
              <el-option :label="t('成员')" value="member" />
            </el-select>
            <el-tag v-else size="small" effect="plain" round>{{ roleLabel(m.role) }}</el-tag>
            <el-button
              v-if="membersWorkspace && canManage(membersWorkspace)"
              size="small"
              type="danger"
              plain
              data-testid="member-remove-btn"
              @click="handleRemoveMember(m)"
              >{{ t('移除') }}</el-button
            >
          </div>
        </div>
        <el-empty v-if="!membersLoading && !members.length" :description="t('暂无成员')" :image-size="56" />
      </div>
      <template #footer>
        <el-button @click="membersVisible = false">{{ t('关闭') }}</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.ws-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
  gap: 16px;
}

.ws-card {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 18px 20px;
  border: 1px solid var(--dwz-line);
  border-radius: var(--dwz-radius-lg, 12px);
  background: var(--dwz-surface);
}

.ws-card--current {
  border-color: var(--dwz-petrol);
  box-shadow: 0 0 0 1px color-mix(in srgb, var(--dwz-petrol) 28%, transparent);
}

.ws-card--skeleton {
  min-height: 152px;
  background: linear-gradient(90deg, var(--dwz-surface-2) 25%, var(--dwz-surface) 50%, var(--dwz-surface-2) 75%);
  background-size: 200% 100%;
  animation: shimmer 1.3s infinite;
}

.ws-card__head {
  display: flex;
  align-items: flex-start;
  gap: 12px;
}

.ws-card__icon {
  width: 36px;
  height: 36px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border-radius: 10px;
  background: color-mix(in srgb, var(--dwz-petrol) 12%, transparent);
  color: var(--dwz-petrol);
}

.ws-card__title-wrap {
  min-width: 0;
}

.ws-card__title {
  margin: 0;
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 16px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.ws-card__meta {
  margin: 3px 0 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.ws-badge {
  font-size: 11px;
  font-weight: 600;
  padding: 1px 8px;
  border-radius: 999px;
  line-height: 1.7;
}

.ws-badge--current {
  color: var(--dwz-petrol);
  border: 1px solid var(--dwz-petrol);
}

.ws-card__desc {
  margin: 0;
  font-size: 13px;
  line-height: 1.6;
  color: var(--dwz-text-dim);
  min-height: 40px;
  overflow-wrap: anywhere;
}

.ws-card__ops {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: auto;
  padding-top: 4px;
}

.member-add {
  display: flex;
  gap: 8px;
  margin-bottom: 14px;
  flex-wrap: wrap;
}

.member-add__role {
  width: 120px;
}

.member-list {
  min-height: 80px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.member-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
  background: var(--dwz-surface);
}

.member-main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.member-name {
  font-size: 13.5px;
  font-weight: 650;
  color: var(--dwz-ink);
}

.member-sub {
  font-size: 12px;
  color: var(--dwz-text-dim);
  overflow-wrap: anywhere;
}

.member-ops {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.member-role {
  width: 104px;
}

@media (max-width: 640px) {
  .ws-grid {
    grid-template-columns: 1fr;
  }
  .member-row {
    flex-direction: column;
    align-items: stretch;
  }
  .member-ops {
    justify-content: space-between;
  }
  .member-role {
    flex: 1;
  }
  .member-add__role {
    width: 100%;
  }
  .member-add :deep(.el-button) {
    width: 100%;
  }
}
</style>
