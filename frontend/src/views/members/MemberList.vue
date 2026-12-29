<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Search, CircleCheck, CircleClose, ArrowDown } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { t } from '@/i18n'
import {
  listMembers,
  updateMemberStatus,
  verifyMemberEmail,
  resetMemberPassword,
  removeMember,
  listMemberSessions,
  revokeMemberSession,
  revokeAllMemberSessions,
  resetMemberTotp,
  type Member,
  type MemberSession,
  type MemberStatus
} from '@/api/members'
import { USER_STATUS } from '@/utils/constants'
import TableSkeleton from '@/components/TableSkeleton.vue'
import { useResponsive } from '@/composables/useResponsive'

const { isMobile, isCompact, isNarrow } = useResponsive()

/** 首屏加载：仅此时展示骨架屏 */
const loading = ref(false)
/** 静默刷新：翻页/筛选时不遮罩，仅顶部细进度条 */
const refreshing = ref(false)
/** 首次加载是否完成，作为骨架屏与内容的切换开关 */
const initialized = ref(false)
const rows = ref<Member[]>([])
const total = ref(0)

/** 手机号注册的会员邮箱列存的是合成地址（@phone.invalid），列表展示时换成手机号 */
const PHONE_EMAIL_DOMAIN = '@phone.invalid'
function displayContact(row: Member): string {
  const email = (row.email || '').trim()
  if (email && !email.toLowerCase().endsWith(PHONE_EMAIL_DOMAIN)) return email
  return row.phone || '—'
}

/** 骨架行数取 page-size，尺寸与真实表格一致，避免 CLS */
const skeletonRows = computed(() => Math.min(query.per_page || 20, 20))
/** 骨架列宽与真实列（用户 / 邮箱 / 验证 / 状态 / 两步验证 / 最近登录 / 注册 / 操作）对齐 */
const skeletonWidths = computed(() =>
  isNarrow.value
    ? ['minmax(142px, 1fr)', 'minmax(160px, 1fr)', '84px', '74px', '84px', '142px', '130px']
    : ['minmax(142px, 1fr)', 'minmax(160px, 1fr)', '84px', '74px', '84px', '142px', '142px', '130px']
)

const showSkeleton = computed(() => loading.value && !initialized.value)
const isBusy = computed(() => loading.value || refreshing.value)

const query = reactive({ page: 1, per_page: 20, keyword: '', status: '' as MemberStatus | '' })

// 全局搜索/通知中心跳转会带 ?keyword=…：首次进入与同页跳转都从地址栏还原关键词
const route = useRoute()
function routeKeyword(): string {
  const k = route.query.keyword
  return typeof k === 'string' ? k : ''
}
if (routeKeyword()) query.keyword = routeKeyword()
watch(
  () => route.query.keyword,
  (k) => {
    const next = typeof k === 'string' ? k : ''
    if (next === query.keyword) return
    query.keyword = next
    query.page = 1
    void loadData()
  }
)

/**
 * 加载注册用户列表。
 * @param silent 静默模式：已有数据时不再遮罩整表
 */
async function loadData(silent = initialized.value) {
  if (silent) {
    refreshing.value = true
  } else {
    loading.value = true
  }
  try {
    const res = await listMembers({ ...query })
    if (Array.isArray(res)) {
      rows.value = res
      total.value = res.length
    } else {
      rows.value = res?.list ?? []
      total.value = res?.total ?? 0
    }
    initialized.value = true
  } catch (err) {
    if (!silent) {
      rows.value = []
      total.value = 0
    }
    ElMessage.error(err instanceof Error ? err.message : '加载注册用户失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

async function handleToggleStatus(row: Member) {
  const next = row.status === 1 ? 0 : 1
  const label = next === 1 ? '启用' : '禁用'
  try {
    await ElMessageBox.confirm(
      next === 1
        ? `确定启用用户「${row.username}」吗？启用后该用户可正常登录。`
        : `确定禁用用户「${row.username}」吗？禁用后该用户将无法登录。`,
      `${label}确认`,
      { confirmButtonText: label, cancelButtonText: '取消', type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await updateMemberStatus(row.id, next as MemberStatus)
    ElMessage.success(`已${label}`)
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : `${label}失败`)
  }
}

async function handleVerifyEmail(row: Member) {
  if (row.email_verified === 1) {
    ElMessage.info('该会员邮箱已验证')
    return
  }
  try {
    await ElMessageBox.confirm(
      `确定将「${row.username}」的邮箱标记为已验证吗？仅在无法发送验证邮件（未配置 SMTP）的自建部署中使用；请已通过其他方式核实其邮箱归属。`,
      '手动验证邮箱',
      { confirmButtonText: '确认验证', cancelButtonText: '取消', type: 'warning' }
    )
  } catch {
    return
  }
  try {
    await verifyMemberEmail(row.id)
    ElMessage.success('邮箱已验证，该会员可使用批量生成')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '验证失败')
  }
}

async function handleResetPassword(row: Member) {
  let newPassword: string
  try {
    const { value } = await ElMessageBox.prompt(`为注册用户「${row.username}」设置新密码`, '重置密码', {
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
    await resetMemberPassword(row.id, newPassword)
    ElMessage.success('密码已重置')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '重置密码失败')
  }
}

async function handleRemove(row: Member) {
  try {
    // 删除是级联的（服务端 member pur）：文案必须说清会连带处理其短链与
    // 点击明细，否则管理员以为只删了账号，事后发现短链全 410 会当成故障。
    await confirmDanger(
      `确定删除注册用户「${row.username}」吗？该操作不可撤销。` +
        '删除后该用户的短链将全部停止跳转，其点击明细中的访问者信息会被匿名化。',
      '删除注册用户确认',
      { confirmButtonText: '删除注册用户' }
    )
  } catch {
    return
  }
  try {
    await removeMember(row.id)
    ElMessage.success('注册用户已删除，其短链已停用')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

/* ---------------- 登录设备 / 两步验证 ---------------- */

const sessionsVisible = ref(false)
const sessionsMember = ref<Member | null>(null)
const sessionsLoading = ref(false)
const sessions = ref<MemberSession[]>([])

async function loadSessions() {
  if (!sessionsMember.value) return
  sessionsLoading.value = true
  try {
    const res = await listMemberSessions(sessionsMember.value.id)
    sessions.value = res.sessions ?? []
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载登录设备失败')
  } finally {
    sessionsLoading.value = false
  }
}

async function openSessions(row: Member) {
  sessionsMember.value = row
  sessions.value = []
  sessionsVisible.value = true
  await loadSessions()
}

async function handleRevokeSession(row: MemberSession) {
  if (!sessionsMember.value) return
  try {
    await confirmDanger(
      `确定强制退出「${sessionsMember.value.username}」在设备「${row.device || '未知设备'}」（${row.ip || '—'}）上的登录吗？`,
      '强制下线确认',
      { confirmButtonText: '强制下线' }
    )
  } catch {
    return
  }
  try {
    await revokeMemberSession(sessionsMember.value.id, row.id)
    ElMessage.success('已强制下线该设备')
    await loadSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

async function handleRevokeAllSessions() {
  if (!sessionsMember.value) return
  try {
    await confirmDanger(
      `确定强制退出「${sessionsMember.value.username}」的所有登录设备吗？该会员的所有令牌将立即失效，需要重新登录。`,
      '全部强制下线确认',
      { confirmButtonText: '全部强制下线' }
    )
  } catch {
    return
  }
  try {
    await revokeAllMemberSessions(sessionsMember.value.id)
    ElMessage.success('已强制下线该会员的全部设备')
    await loadSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

async function handleResetTotp(row: Member) {
  try {
    await confirmDanger(
      `确定重置「${row.username}」的两步验证吗？重置后该会员的两步验证将关闭，恢复码全部失效，下次登录只需密码。仅在会员丢失验证器且无法使用恢复码时使用。`,
      '重置两步验证确认',
      { confirmButtonText: '重置两步验证' }
    )
  } catch {
    return
  }
  try {
    await resetMemberTotp(row.id)
    ElMessage.success('已重置该会员的两步验证')
    loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

/**
 * 行内「更多」下拉命令分发：桌面表格与移动端卡片共用。
 * 所有动作仍复用原处理函数（含二次确认、禁用条件与登录设备弹窗）。
 */
function handleMemberCommand(command: string, row: Member) {
  switch (command) {
    case 'sessions':
      void openSessions(row)
      break
    case 'reset-password':
      void handleResetPassword(row)
      break
    case 'verify-email':
      void handleVerifyEmail(row)
      break
    case 'reset-totp':
      void handleResetTotp(row)
      break
    case 'remove':
      void handleRemove(row)
      break
  }
}

onMounted(() => loadData(false))
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('会员') }}</h1>
        <p class="app-page__desc">{{ t('共 {n} 个会员', { n: total }) }}</p>
      </div>
    </div>

    <section class="app-card">
      <div class="app-toolbar">
        <el-input
          v-model="query.keyword"
          placeholder="搜索用户名 / 邮箱"
          :prefix-icon="Search"
          clearable
          class="toolbar-search"
          @keyup.enter="
            () => {
              query.page = 1
              loadData()
            }
          "
          @clear="
            () => {
              query.page = 1
              loadData()
            }
          "
        />
        <el-select
          v-model="query.status"
          placeholder="状态"
          aria-label="按状态筛选"
          clearable
          class="toolbar-select"
          @change="
            () => {
              query.page = 1
              loadData()
            }
          "
        >
          <el-option label="正常" :value="1" />
          <el-option label="禁用" :value="0" />
        </el-select>
        <el-button
          type="primary"
          :icon="Search"
          @click="
            () => {
              query.page = 1
              loadData()
            }
          "
          >查询</el-button
        >
      </div>

      <div v-if="!isCompact" class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
        <!-- 首屏骨架：行数取 page-size，尺寸与真实表格一致，避免 CLS -->
        <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
        <!-- 静默刷新指示：翻页/筛选不再整表遮罩 -->
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <el-table v-show="!showSkeleton" :data="rows" row-key="id" stripe>
          <el-table-column label="用户" min-width="142">
            <template #default="{ row }">
              <div class="user-cell">
                <span class="user-cell__avatar">{{ row.username.slice(0, 1).toUpperCase() }}</span>
                <span>
                  <div class="user-cell__name">{{ row.username }}</div>
                  <div class="user-cell__sub mono">#{{ row.id }}</div>
                </span>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="email" label="邮箱" min-width="160">
            <template #default="{ row }">
              <span class="mono row-mail">{{ displayContact(row as Member) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="邮箱验证" width="84" align="center">
            <template #default="{ row }">
              <el-tag
                :type="row.email_verified === 1 || row.phone_verified === 1 ? 'success' : 'info'"
                size="small"
                effect="light"
                round
              >
                {{ row.email_verified === 1 || row.phone_verified === 1 ? '已验证' : '未验证' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="74" align="center">
            <template #default="{ row }">
              <el-tag :type="USER_STATUS[row.status as 0 | 1]?.type ?? 'info'" size="small" round>
                {{ USER_STATUS[row.status as 0 | 1]?.label ?? '未知' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="两步验证" width="84" align="center">
            <template #default="{ row }">
              <el-tag :type="row.totp_enabled === 1 ? 'success' : 'info'" size="small" effect="light" round>
                {{ row.totp_enabled === 1 ? '已开启' : '未开启' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column label="最近登录" width="142">
            <template #default="{ row }">
              <span v-if="row.last_login_at" class="mono user-cell__sub">
                {{ dayjs(row.last_login_at).format('YYYY-MM-DD HH:mm') }}
              </span>
              <span v-else class="user-cell__sub">从未登录</span>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" label="注册时间" width="142">
            <template #default="{ row }">
              <span class="mono user-cell__sub">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="130" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip :content="row.status === 1 ? '禁用' : '启用'" placement="top">
                  <button
                    class="mini-btn"
                    :aria-label="row.status === 1 ? '禁用会员' : '启用会员'"
                    @click="handleToggleStatus(row as Member)"
                  >
                    <el-icon :size="13"><component :is="row.status === 1 ? CircleClose : CircleCheck" /></el-icon>
                  </button>
                </el-tooltip>
                <el-dropdown trigger="click" @command="(cmd: string) => handleMemberCommand(cmd, row as Member)">
                  <el-button size="small" class="more-btn" aria-label="更多操作">
                    更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="sessions">登录设备</el-dropdown-item>
                      <el-dropdown-item command="reset-password">重置密码</el-dropdown-item>
                      <el-dropdown-item command="verify-email" :disabled="row.email_verified === 1"
                        >手动验证邮箱</el-dropdown-item
                      >
                      <el-dropdown-item v-if="row.totp_enabled === 1" command="reset-totp">重置 2FA</el-dropdown-item>
                      <el-dropdown-item divided command="remove" class="menu-danger">删除</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="暂无会员" />
          </template>
        </el-table>
      </div>

      <!-- 窄屏卡片（≤1200px）：保留会员信息、验证状态与全部行操作 -->
      <div v-if="isCompact" class="mobile-cards member-mobile dwz-silent" aria-label="注册用户卡片列表">
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <TableSkeleton v-if="showSkeleton" :rows="4" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card member-card">
            <div class="mobile-card__head">
              <span class="user-cell__avatar">{{ row.username.slice(0, 1).toUpperCase() }}</span>
              <span class="user-cell__name">{{ row.username }}</span>
              <span class="user-cell__sub mono">#{{ row.id }}</span>
              <span class="spacer"></span>
              <el-tag :type="USER_STATUS[row.status as 0 | 1]?.type ?? 'info'" size="small" round>
                {{ USER_STATUS[row.status as 0 | 1]?.label ?? '未知' }}
              </el-tag>
            </div>
            <div class="mobile-card__url mono">{{ displayContact(row as Member) }}</div>
            <div class="mobile-card__meta">
              <el-tag
                :type="row.email_verified === 1 || row.phone_verified === 1 ? 'success' : 'info'"
                size="small"
                effect="light"
                round
              >
                {{ row.email_verified === 1 ? '邮箱已验证' : row.phone_verified === 1 ? '手机号已验证' : '邮箱未验证' }}
              </el-tag>
              <el-tag :type="row.totp_enabled === 1 ? 'success' : 'info'" size="small" effect="light" round>
                {{ row.totp_enabled === 1 ? '两步验证已开启' : '两步验证未开启' }}
              </el-tag>
              <span v-if="row.last_login_at" class="mono"
                >最近登录 {{ dayjs(row.last_login_at).format('YYYY-MM-DD HH:mm') }}</span
              >
              <span v-else>从未登录</span>
              <span class="mono">注册 {{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
            </div>
            <div class="mobile-card__ops">
              <el-button size="small" @click="handleToggleStatus(row as Member)">{{
                row.status === 1 ? '禁用' : '启用'
              }}</el-button>
              <el-button size="small" @click="openSessions(row as Member)">登录设备</el-button>
              <el-dropdown trigger="click" @command="(cmd: string) => handleMemberCommand(cmd, row as Member)">
                <el-button size="small" class="more-btn" aria-label="更多操作">
                  更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="reset-password">重置密码</el-dropdown-item>
                    <el-dropdown-item command="verify-email" :disabled="row.email_verified === 1"
                      >手动验证邮箱</el-dropdown-item
                    >
                    <el-dropdown-item v-if="row.totp_enabled === 1" command="reset-totp">重置 2FA</el-dropdown-item>
                    <el-dropdown-item divided command="remove" class="menu-danger">删除</el-dropdown-item>
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>
          <el-empty v-if="!loading && !rows.length" description="暂无会员" />
        </template>
      </div>

      <div class="app-pager">
        <el-pagination
          v-model:current-page="query.page"
          v-model:page-size="query.per_page"
          :total="total"
          :page-sizes="[10, 20, 50]"
          :layout="isMobile ? 'prev, pager, next' : 'total, sizes, prev, pager, next'"
          :disabled="isBusy"
          background
          @current-change="() => loadData()"
          @size-change="
            () => {
              query.page = 1
              loadData()
            }
          "
        />
      </div>
    </section>

    <el-dialog
      v-model="sessionsVisible"
      :title="t('登录设备 · {name}', { name: sessionsMember?.username ?? '' })"
      width="600px"
      align-center
      :close-on-click-modal="false"
    >
      <div class="session-bar">
        <span class="session-bar__hint">
          共 {{ sessions.length }} 台活跃设备。强制下线后该设备上的会员令牌立即失效。
        </span>
        <div class="session-bar__ops">
          <el-button size="small" :loading="sessionsLoading" @click="loadSessions">刷新</el-button>
          <el-button
            size="small"
            type="danger"
            plain
            :disabled="!sessions.length"
            :loading="sessionsLoading"
            @click="handleRevokeAllSessions"
          >
            全部强制下线
          </el-button>
        </div>
      </div>
      <div v-loading="sessionsLoading" class="session-list">
        <div v-for="s in sessions" :key="s.id" class="session-item">
          <div class="session-main">
            <div class="session-title">
              <b>{{ s.device || '未知设备' }}</b>
              <span v-if="s.current" class="session-current">当前会话</span>
            </div>
            <span class="mono session-ip">{{ s.ip || '—' }}</span>
            <small
              >最近活跃 {{ dayjs(s.last_active_at).format('YYYY-MM-DD HH:mm') }} · 登录于
              {{ dayjs(s.created_at).format('YYYY-MM-DD HH:mm') }}</small
            >
            <small v-if="s.user_agent" class="session-ua" :title="s.user_agent">{{ s.user_agent }}</small>
          </div>
          <el-button size="small" type="danger" plain @click="handleRevokeSession(s)">强制下线</el-button>
        </div>
        <el-empty v-if="!sessionsLoading && !sessions.length" description="暂无活跃登录设备" :image-size="56" />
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
  gap: 4px;
  justify-content: center;
}

.more-btn {
  margin-left: 0;
}

/* 「更多」菜单里的删除项：保持与行内危险操作一致的语义色 */
.el-dropdown-menu__item.menu-danger:not(.is-disabled),
.el-dropdown-menu__item.menu-danger:not(.is-disabled):hover {
  color: var(--dwz-bad);
}

.session-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  flex-wrap: wrap;
  margin-bottom: 12px;
}

.session-bar__hint {
  font-size: 12.5px;
  color: var(--dwz-text-dim);
}

.session-bar__ops {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
}

.session-list {
  display: flex;
  flex-direction: column;
  gap: 10px;
  min-height: 80px;
}

.session-item {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 12px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
}

.session-main {
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 3px;
}

.session-title {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
  font-size: 13px;
  color: var(--dwz-ink);
}

.session-current {
  padding: 1px 7px;
  border-radius: 99px;
  background: var(--dwz-brand-soft, #e8f0ff);
  color: var(--dwz-petrol, #155eef);
  font-size: 11px;
}

.session-ip {
  font-size: 12px;
  color: var(--dwz-text);
}

.session-main small {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
  overflow-wrap: anywhere;
}

.session-ua {
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
}

@media (max-width: 640px) {
  .session-item {
    flex-direction: column;
  }
}
</style>
