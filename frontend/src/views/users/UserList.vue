<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Search, Plus, EditPen, ArrowDown, Lock } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import QRCode from 'qrcode'
import { t } from '@/i18n'
import { hasPermission } from '@/utils/permission'
import SectionTabs from '@/components/SectionTabs.vue'
import {
  listUsers,
  createUser,
  updateUser,
  removeUser,
  resetUserPassword,
  assignUserRoles,
  getTotpStatus,
  provisionTotp,
  enableTotp,
  disableTotp,
  listUserSessions,
  revokeUserSession,
  revokeAllUserSessions,
  type AdminUser,
  type UserPayload,
  type UserSession
} from '@/api/users'
import { listRoles, type Role } from '@/api/roles'
import { USER_STATUS } from '@/utils/constants'
import { useListPage } from '@/composables/useListPage'
import TableSkeleton from '@/components/TableSkeleton.vue'

const allRoles = ref<Role[]>([])
const accountTabs = computed(() => {
  const items: { label: string; to: string }[] = []
  if (hasPermission('users.read')) items.push({ label: t('管理员账号'), to: '/users' })
  if (hasPermission('roles.read')) items.push({ label: t('角色权限'), to: '/roles' })
  return items
})

/**
 * 列表骨架：分页 / 筛选 / 加载 / 竞态防护统一由 useListPage 提供。
 * keyword 变更（回车、清空、点查询）都走 `search()`，自动回到第 1 页。
 */
const page = useListPage<AdminUser>({
  perPage: 20,
  perPageOptions: [10, 20, 50],
  filters: { keyword: '' },
  fetcher: (params) => listUsers(params),
  errorMessage: '加载用户列表失败'
})

const keyword = page.filterRef<string>('keyword')
const {
  rows,
  total,
  loading,
  hasLoaded,
  refreshing,
  perPage,
  isMobile,
  pagerLayout,
  search: handleSearch,
  reload: loadData,
  handlePageChange,
  handleSizeChange
} = page

/** 首屏骨架：仅首次加载时展示，后续翻页/筛选保留旧内容（仅顶部细进度条） */
const showSkeleton = computed(() => loading.value && !hasLoaded.value)
/** 骨架行数取 page-size，尺寸与真实表格一致，避免 CLS */
const skeletonRows = computed(() => Math.min(perPage.value || 20, 20))
/** 骨架列宽与真实列（用户 / 邮箱 / 角色 / 状态 / 最近登录 / 操作）对齐 */
const skeletonWidths = ['minmax(170px, 1fr)', 'minmax(180px, 1fr)', '150px', '70px', '140px', '170px']

/* ---------------- 2FA (TOTP) 管理 ---------------- */

const totpVisible = ref(false)
const totpUser = ref<AdminUser | null>(null)
const totpEnabled = ref(false)
const totpSecret = ref('')
const totpUri = ref('')
const totpQr = ref('')
const totpCode = ref('')
const totpSubmitting = ref(false)

async function openTotp(row: AdminUser) {
  totpUser.value = row
  totpCode.value = ''
  totpQr.value = ''
  totpVisible.value = true
  totpSubmitting.value = true
  try {
    const status = await getTotpStatus(row.id)
    totpEnabled.value = status.enabled
    if (!status.enabled) {
      const prov = await provisionTotp(row.id)
      totpSecret.value = prov.secret
      totpUri.value = prov.uri
      totpQr.value = await QRCode.toDataURL(prov.uri, { width: 220, margin: 1 })
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载 2FA 状态失败')
    totpVisible.value = false
  } finally {
    totpSubmitting.value = false
  }
}

async function handleEnableTotp() {
  if (!totpUser.value || !/^\d{6}$/.test(totpCode.value.trim())) {
    ElMessage.warning('请输入 6 位验证码')
    return
  }
  totpSubmitting.value = true
  try {
    await enableTotp(totpUser.value.id, totpCode.value.trim(), totpSecret.value)
    ElMessage.success('两步验证已开启')
    totpVisible.value = false
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '启用失败')
  } finally {
    totpSubmitting.value = false
  }
}

async function handleDisableTotp() {
  if (!totpUser.value) return
  try {
    await ElMessageBox.confirm(`确定关闭用户「${totpUser.value.username}」的两步验证吗？`, '关闭两步验证', {
      confirmButtonText: '关闭',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }
  try {
    await disableTotp(totpUser.value.id)
    ElMessage.success('两步验证已关闭')
    totpVisible.value = false
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '关闭失败')
  }
}

/* ---------------- 登录设备（会话） ---------------- */

const sessionsVisible = ref(false)
const sessionsUser = ref<AdminUser | null>(null)
const sessionsLoading = ref(false)
const userSessions = ref<UserSession[]>([])

async function loadUserSessions() {
  if (!sessionsUser.value) return
  sessionsLoading.value = true
  try {
    userSessions.value = await listUserSessions(sessionsUser.value.id)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载登录设备失败')
  } finally {
    sessionsLoading.value = false
  }
}

function openSessions(row: AdminUser) {
  sessionsUser.value = row
  userSessions.value = []
  sessionsVisible.value = true
  void loadUserSessions()
}

async function handleRevokeUserSession(row: UserSession) {
  if (!sessionsUser.value) return
  try {
    await confirmDanger(
      `确定强制退出「${sessionsUser.value.username}」在设备「${row.device || '未知设备'}」（${row.ip || '—'}）上的登录吗？该设备需重新登录。`,
      '强制下线设备',
      { confirmButtonText: '强制下线' }
    )
  } catch {
    return
  }
  try {
    await revokeUserSession(sessionsUser.value.id, row.id)
    ElMessage.success('该设备已强制下线')
    await loadUserSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '强制下线失败')
  }
}

async function handleRevokeAllUserSessions() {
  if (!sessionsUser.value) return
  try {
    await confirmDanger(
      `确定强制退出「${sessionsUser.value.username}」的所有登录设备吗？该用户的全部登录状态将立即失效，需要重新登录。`,
      '强制下线全部设备',
      { confirmButtonText: '全部下线' }
    )
  } catch {
    return
  }
  try {
    const res = await revokeAllUserSessions(sessionsUser.value.id)
    ElMessage.success(res.revoked > 0 ? `已强制下线 ${res.revoked} 台设备` : '该用户当前没有活跃设备')
    await loadUserSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

/* ---------------- 弹窗 ---------------- */

const dialogVisible = ref(false)
const submitting = ref(false)
const editingRow = ref<AdminUser | null>(null)
const isEdit = ref(false)

const formRef = ref()
const form = reactive({
  username: '',
  email: '',
  display_name: '',
  password: '',
  status: 1 as 0 | 1,
  role_ids: [] as number[]
})

const rules = reactive({
  username: [
    { required: true, message: '请输入用户名', trigger: 'blur' },
    { pattern: /^[a-zA-Z][a-zA-Z0-9_]{1,31}$/, message: '字母开头，2-32 位字母数字下划线', trigger: 'blur' }
  ],
  email: [
    { required: true, message: '请输入邮箱', trigger: 'blur' },
    { type: 'email' as const, message: '邮箱格式不正确', trigger: 'blur' }
  ],
  password: [
    {
      validator: (_: unknown, value: string, cb: (e?: Error) => void) => {
        if (!isEdit.value && !value) return cb(new Error('请设置初始密码'))
        if (value && value.length < 6) return cb(new Error('密码至少 6 位'))
        cb()
      },
      trigger: 'blur'
    }
  ]
})

async function loadRoles() {
  try {
    const res = await listRoles()
    allRoles.value = Array.isArray(res) ? res : ((res as unknown as { list: Role[] })?.list ?? [])
  } catch {
    allRoles.value = []
  }
}

function openCreate() {
  editingRow.value = null
  isEdit.value = false
  Object.assign(form, { username: '', email: '', display_name: '', password: '', status: 1, role_ids: [] })
  dialogVisible.value = true
}

function openEdit(row: AdminUser) {
  editingRow.value = row
  isEdit.value = true
  Object.assign(form, {
    username: row.username,
    email: row.email,
    display_name: row.display_name ?? '',
    password: '',
    status: row.status,
    role_ids: row.role_ids ?? []
  })
  dialogVisible.value = true
}

async function handleSubmit() {
  if (!formRef.value) return
  try {
    await formRef.value.validate()
  } catch {
    return
  }

  submitting.value = true
  try {
    let userId: number
    if (isEdit.value && editingRow.value) {
      const payload: Partial<UserPayload> = {
        email: form.email,
        display_name: form.display_name || undefined,
        status: form.status
      }
      if (form.password) payload.password = form.password
      await updateUser(editingRow.value.id, payload)
      userId = editingRow.value.id
    } else {
      const created = await createUser({
        username: form.username.trim(),
        email: form.email.trim(),
        password: form.password,
        display_name: form.display_name || undefined,
        status: form.status
      })
      userId = created?.id ?? 0
    }

    // 同步角色；新建用户时角色绑定失败则回滚删除已创建的用户，避免孤儿账号。
    //
    // P0 #1：编辑时绝不能无条件提交 role_ids。列表接口曾经不返回角色，
    // 编辑弹窗因此永远以空角色集起编，保存时把该账号的角色全部删掉；
    // 若目标是最后一个超管，后台会直接锁死。现在只在角色集合真正发生
    // 变化时才调用分配接口，未变则完全跳过。
    if (userId) {
      const original = [...(editingRow.value?.role_ids ?? [])].sort((a, b) => a - b)
      const next = [...form.role_ids].sort((a, b) => a - b)
      const rolesChanged = !isEdit.value || original.length !== next.length || original.some((v, i) => v !== next[i])

      if (rolesChanged) {
        try {
          await assignUserRoles(userId, form.role_ids)
        } catch (roleErr) {
          if (!isEdit.value && userId) {
            try {
              await removeUser(userId)
            } catch {
              /* 回滚失败仅提示，不掩盖原始错误 */
            }
          }
          throw roleErr
        }
      }
    }

    ElMessage.success(isEdit.value ? '用户已更新' : '用户创建成功')
    dialogVisible.value = false
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存失败')
  } finally {
    submitting.value = false
  }
}

async function handleResetPassword(row: AdminUser) {
  let newPassword: string
  try {
    const { value } = await ElMessageBox.prompt(`为用户「${row.username}」设置新密码`, '重置密码', {
      confirmButtonText: '确认重置',
      cancelButtonText: '取消',
      inputType: 'password',
      inputPlaceholder: '至少 6 位',
      inputValidator: (v: string) => (v && v.length >= 6 ? true : '密码至少 6 位')
    })
    newPassword = value
  } catch {
    return
  }
  try {
    await resetUserPassword(row.id, newPassword)
    ElMessage.success('密码已重置')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '重置密码失败')
  }
}

async function handleRemove(row: AdminUser) {
  try {
    await confirmDanger(
      `确定删除用户「${row.username}」吗？该用户将立即失去后台访问权限，且此操作不可撤销。`,
      '删除用户确认',
      { confirmButtonText: '删除用户' }
    )
  } catch {
    return
  }
  try {
    await removeUser(row.id)
    ElMessage.success('用户已删除')
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

function roleDisplayName(name: string): string {
  const map: Record<string, string> = {
    super_admin: '超级管理员',
    admin: '管理员',
    operator: '运营',
    viewer: '只读'
  }
  return allRoles.value.find((r) => r.name === name)?.display_name || map[name] || name
}

/** 行内「更多」下拉命令分发：桌面与移动端共用，均复用原处理函数与确认流程。 */
function handleUserCommand(command: string, row: AdminUser) {
  switch (command) {
    case 'reset-password':
      void handleResetPassword(row)
      break
    case 'totp':
      void openTotp(row)
      break
    case 'sessions':
      openSessions(row)
      break
    case 'remove':
      void handleRemove(row)
      break
  }
}

onMounted(() => {
  loadRoles()
  // loadData 由 useListPage 在 onMounted 中按 URL 还原后的条件自动触发
})
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('管理员与角色') }}</h1>
        <p class="app-page__desc">{{ t('共 {n} 个管理员账户', { n: total }) }}</p>
      </div>
      <el-button type="primary" :icon="Plus" @click="openCreate">新建管理员</el-button>
    </div>

    <SectionTabs :items="accountTabs" aria-label="管理员与角色分区" />

    <section class="app-card">
      <div class="app-toolbar">
        <el-input
          v-model="keyword"
          placeholder="搜索用户名 / 邮箱 / 昵称"
          :prefix-icon="Search"
          clearable
          class="toolbar-search"
          @keyup.enter="handleSearch"
          @clear="handleSearch"
        />
        <el-button type="primary" :icon="Search" @click="handleSearch">查询</el-button>
      </div>

      <div v-if="!isMobile" class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
        <el-table v-show="!showSkeleton" :data="rows" row-key="id" stripe>
          <el-table-column label="用户" min-width="190">
            <template #default="{ row }">
              <div class="user-cell">
                <span class="user-cell__avatar">{{
                  (row.display_name || row.username).slice(0, 1).toUpperCase()
                }}</span>
                <span>
                  <div class="user-cell__name">{{ row.username }}</div>
                  <div class="user-cell__sub">{{ row.display_name || '—' }}</div>
                </span>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="email" label="邮箱" min-width="210">
            <template #default="{ row }">
              <span class="mono row-mail">{{ row.email }}</span>
            </template>
          </el-table-column>
          <el-table-column label="角色" min-width="180">
            <template #default="{ row }">
              <template v-if="row.roles?.length">
                <el-tag
                  v-for="r in row.roles"
                  :key="r"
                  size="small"
                  effect="plain"
                  round
                  class="role-tag"
                  :class="{ 'role-tag--super': r === 'super_admin' }"
                >
                  {{ roleDisplayName(r) }}
                </el-tag>
              </template>
              <span v-else class="user-cell__sub">未分配</span>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="88" align="center">
            <template #default="{ row }">
              <el-tag :type="USER_STATUS[row.status as 0 | 1]?.type ?? 'info'" size="small" round>
                {{ USER_STATUS[row.status as 0 | 1]?.label ?? '未知' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="最近登录" width="165">
            <template #default="{ row }">
              <span v-if="row.last_login_at" class="mono user-cell__sub">
                {{ dayjs(row.last_login_at).format('YYYY-MM-DD HH:mm') }}
              </span>
              <span v-else class="user-cell__sub">从未登录</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="140" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip content="编辑" placement="top">
                  <button class="mini-btn" aria-label="编辑管理员" @click="openEdit(row as AdminUser)">
                    <el-icon :size="13"><EditPen /></el-icon>
                  </button>
                </el-tooltip>
                <el-dropdown trigger="click" @command="(cmd: string) => handleUserCommand(cmd, row as AdminUser)">
                  <el-button size="small" class="more-btn" aria-label="更多操作">
                    更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="reset-password">重置密码</el-dropdown-item>
                      <el-dropdown-item command="totp">{{
                        (row as AdminUser).totp_enabled ? '2FA 管理' : '开启 2FA'
                      }}</el-dropdown-item>
                      <el-dropdown-item command="sessions">登录设备</el-dropdown-item>
                      <el-dropdown-item divided command="remove" class="menu-danger">删除</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="暂无管理员数据" />
          </template>
        </el-table>
      </div>

      <!-- 移动端卡片（≤640px）：保留账号信息、角色与全部行操作 -->
      <div v-if="isMobile" class="mobile-cards user-mobile dwz-silent" aria-label="用户卡片列表">
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <TableSkeleton v-if="showSkeleton" :rows="4" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card user-card">
            <div class="mobile-card__head">
              <span class="user-cell__avatar">{{ (row.display_name || row.username).slice(0, 1).toUpperCase() }}</span>
              <span class="user-cell__name">{{ row.username }}</span>
              <span class="spacer"></span>
              <el-tag :type="USER_STATUS[row.status as 0 | 1]?.type ?? 'info'" size="small" round>
                {{ USER_STATUS[row.status as 0 | 1]?.label ?? '未知' }}
              </el-tag>
            </div>
            <div class="mobile-card__title">{{ row.display_name || '—' }}</div>
            <div class="mobile-card__url mono">{{ row.email }}</div>
            <div class="mobile-card__meta">
              <template v-if="row.roles?.length">
                <el-tag
                  v-for="r in row.roles"
                  :key="r"
                  size="small"
                  effect="plain"
                  round
                  class="role-tag"
                  :class="{ 'role-tag--super': r === 'super_admin' }"
                >
                  {{ roleDisplayName(r) }}
                </el-tag>
              </template>
              <span v-else>未分配角色</span>
              <span v-if="row.last_login_at" class="mono"
                >最近登录 {{ dayjs(row.last_login_at).format('YYYY-MM-DD HH:mm') }}</span
              >
              <span v-else>从未登录</span>
            </div>
            <div class="mobile-card__ops">
              <el-button size="small" @click="openEdit(row as AdminUser)">编辑</el-button>
              <el-dropdown trigger="click" @command="(cmd: string) => handleUserCommand(cmd, row as AdminUser)">
                <el-button size="small" class="more-btn" aria-label="更多操作">
                  更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="reset-password">重置密码</el-dropdown-item>
                    <el-dropdown-item command="totp">{{ row.totp_enabled ? '2FA 管理' : '开启 2FA' }}</el-dropdown-item>
                    <el-dropdown-item command="sessions">登录设备</el-dropdown-item>
                    <el-dropdown-item divided command="remove" class="menu-danger">删除</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>
          <el-empty v-if="!loading && !rows.length" description="暂无管理员数据" />
        </template>
      </div>

      <div class="app-pager">
        <el-pagination
          :current-page="page.page.value"
          :page-size="page.perPage.value"
          :total="total"
          :page-sizes="page.perPageOptions"
          :layout="pagerLayout"
          :disabled="loading || refreshing"
          background
          @current-change="handlePageChange"
          @size-change="handleSizeChange"
        />
      </div>
    </section>

    <!-- 新建 / 编辑弹窗 -->
    <el-dialog
      v-model="dialogVisible"
      :title="isEdit ? t('编辑管理员 · {name}', { name: form.username }) : t('新建管理员')"
      width="540px"
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-form ref="formRef" :model="form" :rules="rules" label-position="top">
        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="用户名" prop="username">
              <el-input v-model="form.username" :disabled="isEdit" placeholder="如 zhangsan" class="mono" />
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="显示名称">
              <el-input v-model="form.display_name" placeholder="如 张三" clearable />
            </el-form-item>
          </el-col>
        </el-row>

        <el-form-item label="邮箱" prop="email">
          <el-input v-model="form.email" placeholder="user@example.com" clearable />
        </el-form-item>

        <el-form-item :label="isEdit ? '新密码（留空则不修改）' : '初始密码'" prop="password">
          <el-input v-model="form.password" type="password" show-password placeholder="至少 6 位" />
        </el-form-item>

        <el-row :gutter="16">
          <el-col :span="12">
            <el-form-item label="状态">
              <el-radio-group v-model="form.status">
                <el-radio :value="1">正常</el-radio>
                <el-radio :value="0">禁用</el-radio>
              </el-radio-group>
            </el-form-item>
          </el-col>
          <el-col :span="12">
            <el-form-item label="角色">
              <el-select v-model="form.role_ids" multiple placeholder="选择角色" class="u-w-full">
                <el-option v-for="r in allRoles" :key="r.id" :label="r.display_name" :value="r.id" />
              </el-select>
            </el-form-item>
          </el-col>
        </el-row>
      </el-form>

      <template #footer>
        <el-button @click="dialogVisible = false">取消</el-button>
        <el-button type="primary" :loading="submitting" @click="handleSubmit">
          {{ isEdit ? '保存修改' : '创建用户' }}
        </el-button>
      </template>
    </el-dialog>

    <!-- 两步验证 (2FA) 管理弹窗 -->
    <el-dialog
      v-model="totpVisible"
      :title="
        totpEnabled
          ? t('两步验证 · {name}', { name: totpUser?.username ?? '' })
          : t('开启两步验证 · {name}', { name: totpUser?.username ?? '' })
      "
      width="460px"
      :close-on-click-modal="false"
    >
      <div v-loading="totpSubmitting" class="totp-body">
        <template v-if="totpEnabled">
          <div class="totp-enabled">
            <el-icon :size="40" color="#6ea0ff"><Lock /></el-icon>
            <p>该账号已开启两步验证（TOTP）。</p>
            <p class="totp-hint">登录时需同时输入动态验证码。关闭后账号将回到仅密码验证。</p>
            <el-button type="danger" plain :loading="totpSubmitting" @click="handleDisableTotp">关闭两步验证</el-button>
          </div>
        </template>
        <template v-else>
          <p class="totp-step">1. 使用身份验证器 App（Google Authenticator 等）扫描二维码，或手动输入密钥：</p>
          <div class="totp-qr">
            <img v-if="totpQr" :src="totpQr" alt="TOTP 二维码" width="220" height="220" />
          </div>
          <div class="totp-secret mono">{{ totpSecret }}</div>
          <p class="totp-step">2. 输入 App 显示的 6 位动态验证码完成绑定：</p>
          <el-input v-model="totpCode" placeholder="6 位验证码" :maxlength="6" inputmode="numeric" class="totp-code" />
          <el-button type="primary" class="totp-submit" :loading="totpSubmitting" @click="handleEnableTotp">
            确认并开启
          </el-button>
        </template>
      </div>
    </el-dialog>

    <!-- 登录设备（会话）管理弹窗 -->
    <el-dialog
      v-model="sessionsVisible"
      :title="t('登录设备 · {name}', { name: sessionsUser?.username ?? '' })"
      width="580px"
      append-to-body
      data-testid="user-sessions-dialog"
    >
      <div class="session-bar">
        <span class="session-bar__hint"
          >共 {{ userSessions.length }} 台活跃设备。强制下线后该设备上的登录状态立即失效。</span
        >
        <div class="session-bar__ops">
          <el-button size="small" :loading="sessionsLoading" @click="loadUserSessions">刷新</el-button>
          <el-button
            size="small"
            type="danger"
            plain
            :disabled="!userSessions.length"
            :loading="sessionsLoading"
            data-testid="user-sessions-revoke-all"
            @click="handleRevokeAllUserSessions"
            >全部强制下线</el-button
          >
        </div>
      </div>
      <div v-loading="sessionsLoading" class="session-list">
        <div v-for="s in userSessions" :key="s.id" class="session-item" data-testid="user-session-item">
          <div class="session-main">
            <div class="session-title">{{ s.device || '未知设备' }}</div>
            <span class="mono session-ip">{{ s.ip || '—' }}</span>
            <small v-if="s.user_agent" class="session-ua" :title="s.user_agent">{{ s.user_agent }}</small>
            <small class="session-time">
              最近活动 {{ dayjs(s.last_active_at).format('MM-DD HH:mm') }} · 登录于
              {{ dayjs(s.created_at).format('YYYY-MM-DD HH:mm') }}
            </small>
          </div>
          <el-button
            size="small"
            type="danger"
            plain
            data-testid="user-session-revoke"
            @click="handleRevokeUserSession(s)"
            >强制下线</el-button
          >
        </div>
        <el-empty
          v-if="!sessionsLoading && !userSessions.length"
          description="该用户暂无活跃登录设备"
          :image-size="56"
        />
      </div>
      <template #footer>
        <el-button @click="sessionsVisible = false">关闭</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.user-cell {
  display: flex;
  align-items: center;
  gap: 11px;
}

.user-cell__avatar {
  width: 34px;
  height: 34px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border-radius: 9px;
  background: linear-gradient(135deg, var(--dwz-petrol), var(--dwz-ink-block));
  color: #fff;
  font-weight: 800;
  font-size: 14px;
}

.user-cell__name {
  font-weight: 700;
  color: var(--dwz-ink);
  font-size: 13.5px;
}

.user-cell__sub {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.row-mail {
  font-size: 12.5px;
  color: var(--dwz-text);
}

.role-tag {
  margin-right: 5px;
}

.role-tag--super {
  color: var(--dwz-amber-deep);
  border-color: rgba(240, 85, 61, 0.4);
  background: rgba(240, 85, 61, 0.08);
}

.mini-btn {
  display: inline-grid;
  place-items: center;
  width: 26px;
  height: 26px;
  border: 1px solid var(--dwz-line);
  border-radius: 7px;
  background: var(--el-bg-color);
  color: var(--dwz-text-dim);
  cursor: pointer;
  transition: all 0.15s ease;
}

.mini-btn:hover {
  color: var(--dwz-petrol);
  border-color: var(--dwz-petrol);
  transform: translateY(-1px);
  box-shadow: 0 3px 8px rgba(21, 94, 239, 0.15);
}

.mini-btn--danger:hover {
  color: var(--dwz-bad);
  border-color: var(--dwz-bad);
  box-shadow: 0 3px 8px rgba(220, 38, 38, 0.14);
}

.ops {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  justify-content: center;
}

.more-btn {
  margin-left: 0;
}

.el-dropdown-menu__item.menu-danger:not(.is-disabled),
.el-dropdown-menu__item.menu-danger:not(.is-disabled):hover {
  color: var(--dwz-bad);
}

:deep(.el-form-item__label) {
  font-weight: 700;
  color: var(--dwz-ink);
}

.totp-body {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
}

.totp-enabled {
  text-align: center;
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 8px;
  padding: 12px 0;
}

.totp-hint {
  color: var(--dwz-text-dim);
  font-size: 13px;
  margin: 0 0 8px;
}

.totp-step {
  width: 100%;
  font-size: 13px;
  color: var(--dwz-text);
  margin: 4px 0;
}

.totp-qr {
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  padding: 10px;
  background: #fff;
}

.totp-secret {
  font-size: 12px;
  word-break: break-all;
  color: var(--dwz-text-dim);
  background: var(--dwz-paper);
  padding: 6px 10px;
  border-radius: 6px;
  width: 100%;
  text-align: center;
}

.totp-code {
  width: 180px;
}

.totp-submit {
  width: 100%;
}

/* 登录设备（会话）弹窗 */
.session-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.session-bar__hint {
  font-size: 13px;
  color: var(--dwz-text-dim);
}

.session-bar__ops {
  display: flex;
  gap: 8px;
}

.session-list {
  min-height: 90px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.session-item {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
  background: var(--dwz-surface);
}

.session-main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.session-title {
  font-size: 13.5px;
  font-weight: 650;
  color: var(--dwz-ink);
}

.session-ip {
  font-size: 12px;
  color: var(--dwz-text);
}

.session-ua {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 380px;
}

.session-time {
  font-size: 11px;
  color: var(--dwz-text-dim);
}
</style>
