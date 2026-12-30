<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import dayjs from 'dayjs'
import QRCode from 'qrcode'
import {
  Odometer,
  Link,
  Postcard,
  UserFilled,
  Stamp,
  TrendCharts,
  Monitor,
  Setting,
  Document,
  Key,
  Connection,
  WarningFilled,
  Bell,
  BellFilled,
  Expand,
  Fold,
  ArrowDown,
  SwitchButton,
  Lock,
  OfficeBuilding,
  Sunny,
  Moon,
  Search,
  Plus
} from '@element-plus/icons-vue'
import { confirmDanger } from '@/utils/confirm'
import {
  getAdminTotp,
  provisionAdminTotp,
  enableAdminTotp,
  disableAdminTotp,
  listAdminSessions,
  revokeAdminSession,
  revokeOtherAdminSessions,
  type AdminSession
} from '@/api/auth'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useThemeStore } from '@/stores/theme'
import { useWorkspaceStore } from '@/stores/workspace'
import { locale, t, toggleLocale } from '@/i18n'
import { hasPermission } from '@/utils/permission'
import { searchAdmin, type SearchResult } from '@/api/search'
import { getNotifications, type NotificationItem } from '@/api/notifications'

const route = useRoute()
const router = useRouter()
const appVersion = typeof __APP_VERSION__ === 'string' ? __APP_VERSION__ : ''
const appStore = useAppStore()
const authStore = useAuthStore()
const themeStore = useThemeStore()
const workspaceStore = useWorkspaceStore()

// 窄屏（≤992px）自动折叠侧栏，宽屏时恢复展开（仅当用户此前未手动折叠）
let mediaQuery: MediaQueryList | null = null
function handleNarrowChange(e: MediaQueryListEvent | MediaQueryList) {
  if (e.matches && !appStore.sidebarCollapsed) {
    appStore.setSidebarCollapsed(true)
  } else if (!e.matches && appStore.sidebarCollapsed && !appStore.userCollapsed) {
    appStore.setSidebarCollapsed(false)
  }
}
onMounted(() => {
  mediaQuery = window.matchMedia('(max-width: 992px)')
  handleNarrowChange(mediaQuery)
  mediaQuery.addEventListener?.('change', handleNarrowChange)
})
onBeforeUnmount(() => {
  mediaQuery?.removeEventListener?.('change', handleNarrowChange)
})

interface MenuEntry {
  path: string
  title: string
  icon: typeof Odometer
  perm?: string
  /** 合并页面保留旧路由：这些路径也应激活本菜单并显示同一面包屑标题 */
  aliases?: string[]
}

interface MenuGroup {
  title: string
  entries: MenuEntry[]
}

// 后台菜单按职能分组：工作台 / 链接运营 / 团队与合规 / 系统 / 开发者（5 组 15 项）。
// perm 为该菜单项所需权限点，无权限时整项隐藏，分组内全部隐藏时整组隐藏。
const canAdminRoles = computed(() => hasPermission('users.read') || hasPermission('roles.read'))
const adminRolePath = computed(() => (hasPermission('users.read') ? '/users' : '/roles'))
const menuGroups = computed<MenuGroup[]>(() => [
  {
    title: t('工作台'),
    entries: [{ path: '/dashboard', title: t('仪表盘'), icon: Odometer, perm: 'stats.read' }]
  },
  {
    title: t('链接运营'),
    entries: [
      { path: '/short-urls', title: t('短链管理'), icon: Link, perm: 'short_urls.read' },
      {
        path: '/stats',
        title: t('数据分析'),
        icon: TrendCharts,
        perm: 'stats.read',
        aliases: ['/conversions']
      },
      { path: '/bio-pages', title: t('个人主页'), icon: Link, perm: 'short_urls.read' },
      { path: '/domains', title: t('域名管理'), icon: Connection, perm: 'domains.read' }
    ]
  },
  {
    title: t('团队与合规'),
    entries: [
      { path: '/members', title: t('会员'), icon: UserFilled, perm: 'members.read' },
      ...(canAdminRoles.value
        ? [
            {
              path: adminRolePath.value,
              title: t('管理员与角色'),
              icon: Stamp,
              aliases: ['/users', '/roles']
            }
          ]
        : []),
      { path: '/workspaces', title: t('工作区'), icon: OfficeBuilding },
      { path: '/violations', title: t('违规审核'), icon: WarningFilled, perm: 'violations.read' },
      { path: '/audit-logs', title: t('审计日志'), icon: Document, perm: 'audit.read' }
    ]
  },
  {
    title: t('系统'),
    entries: [
      { path: '/monitor', title: t('系统监控'), icon: Monitor, perm: 'monitor.read' },
      { path: '/configs', title: t('系统配置'), icon: Setting, perm: 'configs.read' },
      { path: '/notification-settings', title: t('通知设置'), icon: Bell, perm: 'configs.read' }
    ]
  },
  {
    title: t('开发者'),
    entries: [
      { path: '/api-keys', title: t('API 密钥'), icon: Key, perm: 'api_keys.read' },
      { path: '/webhooks', title: t('Webhook'), icon: BellFilled, perm: 'webhooks.read' }
    ]
  }
])
const visibleMenus = computed(() =>
  menuGroups.value
    .map((group) => ({
      title: group.title,
      entries: group.entries.filter((m) => !m.perm || hasPermission(m.perm))
    }))
    .filter((group) => group.entries.length > 0)
)

const allMenus = computed(() =>
  visibleMenus.value.flatMap((g) => g.entries.map((entry) => ({ ...entry, group: g.title })))
)

const routeSection = computed(() => '/' + (route.path.split('/')[1] || 'dashboard'))
const activeMenu = computed(() => {
  const section = routeSection.value
  return allMenus.value.find((m) => m.path === section || m.aliases?.includes(section))?.path ?? section
})

const crumbs = computed(() => {
  const section = routeSection.value
  const current = allMenus.value.find((m) => m.path === section || m.aliases?.includes(section))
  if (current) {
    return [
      { title: t('首页'), path: '/dashboard' },
      { title: current.title, path: current.path }
    ]
  }
  // 已移出侧栏但保留路由的页面（如 API 文档）也要有正确的面包屑标题
  const metaTitle = typeof route.meta.title === 'string' ? t(route.meta.title) : ''
  return [{ title: t('首页'), path: '/dashboard' }, ...(metaTitle ? [{ title: metaTitle, path: route.path }] : [])]
})

watch(crumbs, (val) => appStore.setBreadcrumbs(val), { immediate: true })

const paletteOpen = ref(false)
const paletteQuery = ref('')
const paletteInput = ref<HTMLInputElement | null>(null)
// 命令面板补充侧栏不再展示的入口；仍按权限过滤，且不与当前菜单路径重复。
const hiddenPages = computed(() => {
  const candidates: (MenuEntry & { group: string })[] = [
    { path: '/roles', title: t('角色权限'), icon: Stamp, group: t('团队与合规'), perm: 'roles.read' },
    {
      path: '/conversions',
      title: t('转化分析'),
      icon: TrendCharts,
      group: t('链接运营'),
      perm: 'stats.read'
    },
    { path: '/api-docs', title: t('API 文档'), icon: Document, group: t('开发者'), perm: 'api_keys.read' }
  ]
  return candidates.filter((p) => (!p.perm || hasPermission(p.perm)) && !allMenus.value.some((m) => m.path === p.path))
})
const paletteResults = computed(() => {
  const q = paletteQuery.value.trim().toLowerCase()
  return [...allMenus.value, ...hiddenPages.value].filter(
    (m) => !q || m.title.toLowerCase().includes(q) || m.group.toLowerCase().includes(q)
  )
})

// 业务数据搜索（P1-6）：输入 ≥2 个字符后防抖请求 /admin/api/search，
// 与本地页面匹配结果一起展示；结果按权限过滤由后端完成。
const paletteRemote = ref<SearchResult | null>(null)
const paletteLoading = ref(false)
let paletteTimer: ReturnType<typeof setTimeout> | null = null
let paletteSeq = 0
watch(paletteQuery, (raw) => {
  if (paletteTimer) clearTimeout(paletteTimer)
  const query = raw.trim()
  if (query.length < 2) {
    paletteSeq++
    paletteLoading.value = false
    paletteRemote.value = null
    return
  }
  paletteLoading.value = true
  const seq = ++paletteSeq
  paletteTimer = setTimeout(async () => {
    try {
      const res = await searchAdmin(query)
      if (seq !== paletteSeq) return
      paletteRemote.value = res
    } catch {
      if (seq !== paletteSeq) return
      paletteRemote.value = null
    } finally {
      if (seq === paletteSeq) paletteLoading.value = false
    }
  }, 220)
})
const firstRemotePath = computed(() => paletteRemote.value?.groups?.[0]?.items?.[0]?.path ?? '')
function onPaletteEnter() {
  if (paletteResults.value.length) {
    goFromPalette(paletteResults.value[0].path)
  } else if (firstRemotePath.value) {
    goFromPalette(firstRemotePath.value)
  }
}

function openPalette() {
  paletteQuery.value = ''
  paletteRemote.value = null
  paletteLoading.value = false
  paletteOpen.value = true
  nextTick(() => paletteInput.value?.focus())
}
function closePalette() {
  paletteOpen.value = false
  if (paletteTimer) clearTimeout(paletteTimer)
  paletteQuery.value = ''
  paletteRemote.value = null
  paletteLoading.value = false
}
// 同页仅查询参数变化时（例如已在短链列表，再用命令面板/通知中心带筛选跳转），
// Vue Router 会复用列表组件实例，而列表页的「URL → 筛选」还原只在挂载时执行。
// 此时整页跳转到解析后的地址，确保 URL 上的关键词 / 健康状态立即作用到列表。
function navigateAdmin(path: string) {
  const target = router.resolve(path)
  if (target.path === router.currentRoute.value.path) {
    window.location.assign(target.href)
    return
  }
  router.push(target)
}
function goFromPalette(path: string) {
  closePalette()
  navigateAdmin(path)
}

// 通知中心（P1-6）：聚合违规审核 / 证书 / Webhook / 会员 / 失效短链 / 邮件失败，
// 仅展示当前管理员有权限且数量 > 0 的条目；已读状态以「key:数量」签名存于本地，
// 数量变化后会重新出现未读角标。
const notifications = ref<NotificationItem[]>([])
const notifOpen = ref(false)
const NOTIF_SEEN_KEY = 'dwz_notif_seen_v1'
function readSeenNotifications(): string[] {
  try {
    const raw = localStorage.getItem(NOTIF_SEEN_KEY)
    const arr = raw ? JSON.parse(raw) : []
    return Array.isArray(arr) ? arr.filter((x): x is string => typeof x === 'string') : []
  } catch {
    return []
  }
}
const seenSignatures = ref<string[]>(readSeenNotifications())
const pendingNotifications = computed(() => notifications.value.filter((n) => n.count > 0 && n.severity !== 'ok'))
function notifSignature(n: NotificationItem): string {
  return `${n.key}:${n.count}`
}
const unseenNotifications = computed(() =>
  pendingNotifications.value.filter((n) => !seenSignatures.value.includes(notifSignature(n)))
)
async function loadNotifications() {
  try {
    const res = await getNotifications()
    notifications.value = res?.items ?? []
  } catch {
    // 通知中心失败不影响后台主操作，保留上次结果
  }
}
function persistSeen(next: string[]) {
  seenSignatures.value = next
  try {
    localStorage.setItem(NOTIF_SEEN_KEY, JSON.stringify(next))
  } catch {
    /* localStorage 不可用时只影响角标记忆 */
  }
}
function markAllNotificationsRead() {
  persistSeen(Array.from(new Set([...seenSignatures.value, ...pendingNotifications.value.map(notifSignature)])))
}
function openNotification(n: NotificationItem) {
  persistSeen(Array.from(new Set([...seenSignatures.value, notifSignature(n)])))
  notifOpen.value = false
  navigateAdmin(n.link)
}
// 移动端抽屉式侧栏：选中菜单后自动收起，避免遮住内容区
function handleMenuSelect() {
  if (typeof window !== 'undefined' && window.matchMedia('(max-width: 640px)').matches) {
    appStore.setSidebarCollapsed(true)
  }
}
function onGlobalKeydown(e: KeyboardEvent) {
  if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
    e.preventDefault()
    openPalette()
  } else if (e.key === 'Escape' && paletteOpen.value) {
    closePalette()
  }
}
onMounted(() => {
  window.addEventListener('keydown', onGlobalKeydown)
  void loadNotifications()
})
onBeforeUnmount(() => {
  window.removeEventListener('keydown', onGlobalKeydown)
  if (paletteTimer) clearTimeout(paletteTimer)
})
watch(
  () => route.path,
  () => {
    void loadNotifications()
  }
)

const roleLabel = computed(() => {
  const map: Record<string, string> = {
    super_admin: t('超级管理员'),
    admin: t('管理员'),
    operator: t('运营'),
    viewer: t('只读'),
    demo_readonly: t('只读演示')
  }
  const first = authStore.roles[0]
  return first ? (map[first] ?? first) : '—'
})

/* ---------------- 工作区切换 / 语言切换 ---------------- */
function handleWorkspaceCommand(cmd: string) {
  if (cmd === 'manage') {
    router.push('/workspaces')
    return
  }
  if (cmd.startsWith('switch:')) {
    const id = Number(cmd.slice('switch:'.length))
    if (!id || id === workspaceStore.currentId) return
    workspaceStore.setCurrent(id)
    window.location.reload()
  }
}

function handleLocaleToggle() {
  toggleLocale()
  window.location.reload()
}

/* ---------------- 顶栏：新建入口 / 外观 ---------------- */
const appearanceOpen = ref(false)
function handleAppearanceTheme() {
  themeStore.toggle()
  appearanceOpen.value = false
}

const createActions = computed(() => {
  const items: { path: string; label: string; icon: typeof Odometer }[] = []
  if (hasPermission('short_urls.create')) {
    items.push({ path: '/short-urls?new=1', label: t('新建短链'), icon: Link })
    items.push({ path: '/bio-pages?new=1', label: t('新建个人主页'), icon: Postcard })
  }
  if (hasPermission('webhooks.create')) {
    items.push({ path: '/webhooks?new=1', label: t('新建 Webhook'), icon: BellFilled })
  }
  return items
})

function handleCreateCommand(path: string) {
  navigateAdmin(path)
}

async function handleLogout() {
  try {
    await ElMessageBox.confirm(t('确定要退出登录吗？'), t('提示'), {
      confirmButtonText: t('退出登录'),
      cancelButtonText: t('取消'),
      type: 'warning'
    })
  } catch {
    return
  }
  await authStore.logout()
  ElMessage.success(t('已退出登录'))
  router.push('/login')
}

/* ---------------- 当前账号：登录设备 ---------------- */
const sessionsVisible = ref(false)
const sessionsLoading = ref(false)
const sessions = ref<AdminSession[]>([])

async function loadSessions() {
  sessionsLoading.value = true
  try {
    sessions.value = await listAdminSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载登录设备失败')
  } finally {
    sessionsLoading.value = false
  }
}

function openSessions() {
  sessionsVisible.value = true
  void loadSessions()
}

async function handleRevokeSession(s: AdminSession) {
  try {
    await confirmDanger(
      `确定退出设备「${s.device || '未知设备'}」（${s.ip || '—'}）上的登录吗？该设备需要重新登录。`,
      '退出该设备',
      { confirmButtonText: '退出设备' }
    )
  } catch {
    return
  }
  try {
    await revokeAdminSession(s.id)
    ElMessage.success('该设备已退出登录')
    await loadSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '退出设备失败')
  }
}

async function handleRevokeOthers() {
  try {
    await confirmDanger(
      '确定退出除当前设备外的全部登录设备吗？其他设备上的登录状态会立即失效，需要重新登录。',
      '退出其他设备',
      { confirmButtonText: '退出其他设备' }
    )
  } catch {
    return
  }
  try {
    const res = await revokeOtherAdminSessions()
    ElMessage.success(res.revoked > 0 ? t('已退出 {n} 台其他设备', { n: res.revoked }) : t('没有其他登录设备需要退出'))
    await loadSessions()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '操作失败')
  }
}

/* ---------------- 当前账号：两步验证 ---------------- */
const totpVisible = ref(false)
const totpLoading = ref(false)
const totpEnabled = ref(false)
const totpSecret = ref('')
const totpQr = ref('')
const totpCode = ref('')
const totpDisableCode = ref('')
const totpSubmitting = ref(false)

async function openTotp() {
  totpVisible.value = true
  totpLoading.value = true
  totpCode.value = ''
  totpDisableCode.value = ''
  totpSecret.value = ''
  totpQr.value = ''
  try {
    const st = await getAdminTotp()
    totpEnabled.value = st.enabled
    if (!st.enabled) {
      const prov = await provisionAdminTotp()
      totpSecret.value = prov.secret
      totpQr.value = await QRCode.toDataURL(prov.uri, { width: 200, margin: 1 })
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载两步验证状态失败')
    totpVisible.value = false
  } finally {
    totpLoading.value = false
  }
}

async function handleEnableTotp() {
  const code = totpCode.value.trim()
  if (!/^\d{6}$/.test(code)) {
    ElMessage.warning(t('请输入身份验证器显示的 6 位数字验证码'))
    return
  }
  totpSubmitting.value = true
  try {
    await enableAdminTotp(code, totpSecret.value)
    ElMessage.success(t('两步验证已开启'))
    totpVisible.value = false
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '开启失败')
  } finally {
    totpSubmitting.value = false
  }
}

async function handleDisableTotp() {
  const code = totpDisableCode.value.trim()
  if (!/^\d{6}$/.test(code)) {
    ElMessage.warning(t('请输入当前动态验证码后再关闭'))
    return
  }
  try {
    await confirmDanger(
      t('关闭后登录只需密码，目标设备上的敏感操作也不再要求动态码二次确认。确定关闭吗？'),
      t('关闭两步验证'),
      {
        confirmButtonText: t('关闭两步验证')
      }
    )
  } catch {
    return
  }
  totpSubmitting.value = true
  try {
    await disableAdminTotp(code)
    ElMessage.success(t('两步验证已关闭'))
    totpVisible.value = false
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '关闭失败')
  } finally {
    totpSubmitting.value = false
  }
}

function handleUserCommand(cmd: string) {
  if (cmd === 'logout') void handleLogout()
  else if (cmd === 'sessions') openSessions()
  else if (cmd === 'totp') void openTotp()
}
</script>

<template>
  <el-container class="layout" :class="{ 'layout--sidebar-open': !appStore.sidebarCollapsed }">
    <a class="skip-link" href="#main-content">{{ t('跳到主内容') }}</a>
    <!-- 移动端侧栏展开时的遮罩；桌面端由 CSS 隐藏 -->
    <div
      v-if="!appStore.sidebarCollapsed"
      class="layout__scrim"
      aria-hidden="true"
      @click="appStore.setSidebarCollapsed(true)"
    ></div>
    <!-- 侧栏 -->
    <el-aside :width="`${appStore.sidebarWidth}px`" class="layout__aside">
      <div class="brand" :class="{ 'brand--mini': appStore.sidebarCollapsed }">
        <div class="brand__mark" aria-hidden="true">↗</div>
        <transition name="brand-text">
          <div v-show="!appStore.sidebarCollapsed" class="brand__text">
            <span class="brand__name">{{ t('DWZ 短网址') }}</span>
            <span class="brand__sub">{{ t('管理后台') }}</span>
          </div>
        </transition>
      </div>

      <el-menu
        :default-active="activeMenu"
        :collapse="appStore.sidebarCollapsed"
        :collapse-transition="false"
        router
        aria-label="后台主导航"
        class="layout__menu"
        @select="handleMenuSelect"
      >
        <!-- 分组标题不再用 el-menu-item-group：它渲染 <li><div/><ul><li role=menuitem>，
             直接嵌在 el-menu 的 <ul role=menubar> 里立刻构成两处 axe 违规
             （aria-required-children / aria-required-parent，各 1+15 个节点）。
             改成把分组标题作为 role=presentation 的兄弟节点，菜单项直接挂在 menubar 下。 -->
        <template v-for="group in visibleMenus" :key="group.title">
          <li v-if="!appStore.sidebarCollapsed" class="layout__menu-group" role="presentation">
            {{ group.title }}
          </li>
          <el-menu-item v-for="item in group.entries" :key="item.path" :index="item.path">
            <el-icon><component :is="item.icon" /></el-icon>
            <template #title
              ><span>{{ item.title }}</span></template
            >
          </el-menu-item>
        </template>
      </el-menu>

      <div v-show="!appStore.sidebarCollapsed" class="aside-foot">
        <span class="aside-foot__dot" aria-hidden="true"></span> v{{ appVersion }} · {{ t('服务运行中') }}
      </div>
    </el-aside>

    <el-container class="layout__body">
      <!-- 顶栏 -->
      <el-header class="layout__header" height="58px">
        <div class="header-left">
          <button
            class="icon-btn"
            aria-label="切换侧栏"
            :title="appStore.sidebarCollapsed ? t('展开菜单') : t('收起菜单')"
            @click="appStore.toggleSidebar()"
          >
            <el-icon :size="17"><component :is="appStore.sidebarCollapsed ? Expand : Fold" /></el-icon>
          </button>
          <el-breadcrumb separator="/" class="crumbs">
            <el-breadcrumb-item v-for="(c, i) in crumbs" :key="c.path ?? i" :to="c.path ? { path: c.path } : undefined">
              {{ c.title }}
            </el-breadcrumb-item>
          </el-breadcrumb>
          <el-dropdown trigger="click" @command="handleWorkspaceCommand">
            <button class="workspace-chip" type="button" data-testid="workspace-switcher">
              <el-icon :size="14"><OfficeBuilding /></el-icon>
              <span class="workspace-chip__name">{{ workspaceStore.current?.name || t('工作区') }}</span>
              <el-icon :size="11"><ArrowDown /></el-icon>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-for="w in workspaceStore.workspaces" :key="w.id" :command="`switch:${w.id}`">
                  <span class="ws-menu-item">
                    <span>{{ w.name }}</span>
                    <span v-if="w.id === workspaceStore.currentId" class="ws-menu-current">{{ t('当前工作区') }}</span>
                  </span>
                </el-dropdown-item>
                <el-dropdown-item divided command="manage">
                  <el-icon><Setting /></el-icon>{{ t('管理工作区') }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </div>

        <div class="header-right">
          <el-popover
            v-model:visible="notifOpen"
            placement="bottom-end"
            :width="350"
            trigger="click"
            popper-class="notif-popover"
            @show="loadNotifications"
          >
            <template #reference>
              <button
                class="icon-btn notif-trigger"
                type="button"
                :aria-label="
                  unseenNotifications.length
                    ? t('通知中心，{n} 项未读', { n: unseenNotifications.length })
                    : t('通知中心')
                "
                title="通知中心"
                data-testid="notif-trigger"
              >
                <el-icon :size="17"><Bell /></el-icon>
                <span
                  v-if="unseenNotifications.length"
                  class="notif-badge"
                  data-testid="notif-badge"
                  :aria-label="t('{n} 项新通知', { n: unseenNotifications.length })"
                >
                  {{ unseenNotifications.length }}
                </span>
              </button>
            </template>
            <div class="notif-panel" data-testid="notif-panel">
              <div class="notif-panel__head">
                <strong>{{ t('通知中心') }}</strong>
                <button
                  v-if="pendingNotifications.length"
                  type="button"
                  class="notif-read-all"
                  data-testid="notif-read-all"
                  @click="markAllNotificationsRead"
                >
                  {{ t('全部已读') }}
                </button>
              </div>
              <ul v-if="pendingNotifications.length" class="notif-list">
                <li
                  v-for="n in pendingNotifications"
                  :key="n.key"
                  class="notif-item"
                  :class="`notif-item--${n.severity}`"
                >
                  <button
                    type="button"
                    class="notif-item__btn"
                    :data-testid="`notif-item-${n.key}`"
                    @click="openNotification(n)"
                  >
                    <span class="notif-item__dot" aria-hidden="true"></span>
                    <span class="notif-item__body">
                      <span class="notif-item__title">
                        {{ n.label }}
                        <b class="notif-item__count">{{ n.count }}</b>
                      </span>
                      <span class="notif-item__desc">{{ n.description }}</span>
                    </span>
                  </button>
                </li>
              </ul>
              <p v-else class="notif-empty">{{ t('暂无待办通知') }}</p>
            </div>
          </el-popover>
          <button class="search-trigger" type="button" :aria-label="t('搜索功能 / 数据 ⌘K')" @click="openPalette">
            <el-icon :size="15"><Search /></el-icon>
            <span class="search-trigger__text">{{ t('搜索功能 / 数据') }}</span>
            <kbd>⌘K</kbd>
          </button>
          <el-dropdown v-if="createActions.length" trigger="click" @command="handleCreateCommand">
            <button class="quick-btn" type="button" data-testid="global-create" aria-label="新建">
              <el-icon :size="14"><Plus /></el-icon><span>{{ t('新建') }}</span>
              <el-icon :size="11" class="quick-btn__caret"><ArrowDown /></el-icon>
            </button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item v-for="item in createActions" :key="item.path" :command="item.path">
                  <el-icon><component :is="item.icon" /></el-icon>{{ item.label }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
          <el-dropdown trigger="click" @command="handleUserCommand">
            <div class="user-chip" data-testid="user-menu-trigger">
              <span class="user-chip__avatar">{{ authStore.displayName.slice(0, 1).toUpperCase() }}</span>
              <span class="user-chip__meta">
                <span class="user-chip__name">{{ authStore.displayName }}</span>
                <span class="user-chip__role">{{ roleLabel }}</span>
              </span>
              <el-icon class="user-chip__caret"><ArrowDown /></el-icon>
            </div>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item disabled>
                  <span class="user-handle">{{
                    t('当前账号：{name}', { name: authStore.userInfo?.username ?? '' })
                  }}</span>
                </el-dropdown-item>
                <el-dropdown-item v-if="!authStore.isDemoReadonly" command="sessions">
                  <el-icon><Monitor /></el-icon>{{ t('登录设备') }}
                </el-dropdown-item>
                <el-dropdown-item v-if="!authStore.isDemoReadonly" command="totp">
                  <el-icon><Lock /></el-icon>{{ t('两步验证') }}
                </el-dropdown-item>
                <el-dropdown-item divided command="logout">
                  <el-icon><SwitchButton /></el-icon>{{ t('退出登录') }}
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>

          <el-popover
            v-model:visible="appearanceOpen"
            placement="bottom-end"
            :width="250"
            trigger="click"
            popper-class="appearance-popover"
          >
            <template #reference>
              <button
                class="icon-btn appearance-trigger"
                type="button"
                data-testid="appearance-trigger"
                :aria-label="t('外观与语言')"
                :title="t('外观与语言')"
              >
                <el-icon :size="17"><Setting /></el-icon>
                <span class="appearance-trigger__text">{{ t('外观') }}</span>
              </button>
            </template>
            <div class="appearance-panel">
              <p class="appearance-panel__title">{{ t('外观与语言') }}</p>
              <div class="appearance-row">
                <span class="appearance-row__label">{{ t('界面语言') }}</span>
                <span class="appearance-row__value">{{ locale === 'zh-CN' ? '简体中文' : 'English' }}</span>
                <button
                  class="appearance-mini-btn"
                  type="button"
                  data-testid="locale-toggle"
                  :aria-label="`${locale === 'zh-CN' ? 'EN' : '中'} · ${t('切换语言')}`"
                  :title="t('切换语言')"
                  @click="handleLocaleToggle"
                >
                  {{ locale === 'zh-CN' ? 'EN' : '中' }}
                </button>
              </div>
              <div class="appearance-row">
                <span class="appearance-row__label">{{ t('主题') }}</span>
                <span class="appearance-row__value">{{ themeStore.dark ? t('深色') : t('浅色') }}</span>
                <button
                  class="appearance-mini-btn"
                  type="button"
                  aria-label="切换主题"
                  :title="themeStore.dark ? t('切换到浅色') : t('切换到深色')"
                  @click="handleAppearanceTheme"
                >
                  <el-icon :size="14"><component :is="themeStore.dark ? Sunny : Moon" /></el-icon>
                </button>
              </div>
            </div>
          </el-popover>
        </div>
      </el-header>

      <!-- 内容区 -->
      <el-main id="main-content" tabindex="-1" class="layout__main">
        <div v-if="authStore.isDemoReadonly" class="demo-banner" role="status" data-testid="demo-readonly-banner">
          <el-icon :size="15"><Lock /></el-icon>
          <span>{{ t('只读演示环境：可浏览示例数据，所有写操作均已禁用') }}</span>
        </div>
        <router-view v-slot="{ Component }">
          <transition name="dwz-fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </el-main>
    </el-container>

    <!-- 命令面板 -->
    <div
      v-if="paletteOpen"
      class="palette-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="快速导航"
      @click.self="closePalette"
    >
      <section class="palette">
        <div class="palette__search">
          <el-icon :size="16"><Search /></el-icon>
          <input
            ref="paletteInput"
            v-model="paletteQuery"
            :placeholder="t('搜索功能与业务数据')"
            :aria-label="t('搜索功能与业务数据')"
            @keyup.enter="onPaletteEnter"
          />
          <kbd>ESC</kbd>
        </div>
        <ul class="palette__list">
          <template v-if="paletteResults.length">
            <li class="palette__section">{{ t('功能页面') }}</li>
            <li v-for="item in paletteResults" :key="item.path">
              <button type="button" @click="goFromPalette(item.path)">
                <el-icon :size="15"><component :is="item.icon" /></el-icon>
                <span>{{ item.title }}</span>
                <span class="palette__group">{{ item.group }}</span>
              </button>
            </li>
          </template>
          <template v-if="paletteQuery.trim().length >= 2">
            <li v-if="paletteLoading" class="palette__empty">{{ t('正在搜索业务数据…') }}</li>
            <template v-else-if="paletteRemote && paletteRemote.groups.length">
              <template v-for="group in paletteRemote.groups" :key="group.key">
                <li class="palette__section">{{ group.label }}</li>
                <li v-for="it in group.items" :key="group.key + '-' + it.id">
                  <button type="button" class="palette__remote" @click="goFromPalette(it.path)">
                    <span class="palette__remote-main">
                      <span class="palette__remote-title">{{ it.title }}</span>
                      <span class="palette__sub">{{ it.subtitle }}</span>
                    </span>
                    <span v-if="it.badge" class="palette__badge">{{ it.badge }}</span>
                  </button>
                </li>
              </template>
            </template>
            <li v-else-if="!paletteLoading" class="palette__empty">{{ t('没有匹配的业务数据') }}</li>
          </template>
          <li v-if="!paletteResults.length && paletteQuery.trim().length < 2" class="palette__empty">
            {{ t('没有匹配的功能') }}
          </li>
        </ul>
      </section>
    </div>

    <!-- 当前账号：登录设备 -->
    <el-dialog
      v-model="sessionsVisible"
      :title="t('登录设备')"
      width="min(580px, 94vw)"
      append-to-body
      data-testid="sessions-dialog"
    >
      <div class="session-bar">
        <span class="session-bar__hint">{{
          t('共 {n} 台活跃设备。退出后该设备上的登录状态立即失效。', { n: sessions.length })
        }}</span>
        <div class="session-bar__ops">
          <el-button size="small" :loading="sessionsLoading" @click="loadSessions">{{ t('刷新') }}</el-button>
          <el-button
            size="small"
            type="danger"
            plain
            :disabled="!sessions.some((s) => !s.current)"
            :loading="sessionsLoading"
            data-testid="sessions-revoke-others"
            @click="handleRevokeOthers"
            >{{ t('退出其他设备') }}</el-button
          >
        </div>
      </div>
      <div v-loading="sessionsLoading" class="session-list">
        <div v-for="s in sessions" :key="s.id" class="session-item" data-testid="session-item">
          <div class="session-main">
            <div class="session-title">
              {{ s.device || '未知设备' }}
              <span v-if="s.current" class="session-current">{{ t('当前设备') }}</span>
            </div>
            <span class="mono session-ip">{{ s.ip || '—' }}</span>
            <small v-if="s.user_agent" class="session-ua" :title="s.user_agent">{{ s.user_agent }}</small>
            <small class="session-time">
              最近活动 {{ dayjs(s.last_active_at).format('MM-DD HH:mm') }} · 登录于
              {{ dayjs(s.created_at).format('YYYY-MM-DD HH:mm') }}
            </small>
          </div>
          <el-button
            v-if="!s.current"
            size="small"
            type="danger"
            plain
            data-testid="session-revoke"
            @click="handleRevokeSession(s)"
            >{{ t('退出') }}</el-button
          >
        </div>
        <el-empty v-if="!sessionsLoading && !sessions.length" :description="t('暂无登录设备')" :image-size="56" />
      </div>
      <template #footer>
        <el-button @click="sessionsVisible = false">{{ t('关闭') }}</el-button>
      </template>
    </el-dialog>

    <!-- 当前账号：两步验证 -->
    <el-dialog
      v-model="totpVisible"
      :title="t('两步验证')"
      width="min(480px, 94vw)"
      append-to-body
      data-testid="totp-dialog"
    >
      <div v-loading="totpLoading" class="totp-body">
        <template v-if="totpEnabled">
          <div class="totp-enabled">
            <el-icon :size="40" color="#6ea0ff"><Lock /></el-icon>
            <p>{{ t('当前账号已开启两步验证（TOTP）。') }}</p>
            <p class="totp-hint">
              {{
                t(
                  '登录时需要输入 6 位动态验证码；开启「强制管理员两步验证」或「高风险操作二次验证」后，关闭入口会被锁定。'
                )
              }}
            </p>
          </div>
          <p class="totp-step">{{ t('如需关闭，请输入身份验证器当前显示的 6 位动态验证码：') }}</p>
          <el-input
            v-model="totpDisableCode"
            :placeholder="t('6 位动态验证码')"
            :maxlength="6"
            inputmode="numeric"
            data-testid="totp-disable-code"
          />
          <el-button
            type="danger"
            plain
            class="totp-action"
            :loading="totpSubmitting"
            data-testid="totp-disable"
            @click="handleDisableTotp"
            >{{ t('关闭两步验证') }}</el-button
          >
        </template>
        <template v-else>
          <p class="totp-step">
            {{ t('1. 使用身份验证器 App（Google Authenticator 等）扫描二维码，或手动输入密钥：') }}
          </p>
          <div class="totp-qr">
            <img v-if="totpQr" :src="totpQr" alt="两步验证二维码" width="200" height="200" />
          </div>
          <div class="totp-secret mono" data-testid="totp-secret">{{ totpSecret }}</div>
          <p class="totp-step">{{ t('2. 输入 App 显示的 6 位动态验证码完成绑定：') }}</p>
          <el-input
            v-model="totpCode"
            :placeholder="t('6 位动态验证码')"
            :maxlength="6"
            inputmode="numeric"
            data-testid="totp-code"
          />
          <el-button
            type="primary"
            class="totp-action"
            :loading="totpSubmitting"
            data-testid="totp-enable"
            @click="handleEnableTotp"
            >{{ t('确认并开启') }}</el-button
          >
        </template>
      </div>
      <template #footer>
        <el-button @click="totpVisible = false">{{ t('关闭') }}</el-button>
      </template>
    </el-dialog>
  </el-container>
</template>

<style scoped>
.layout {
  height: 100vh;
  background: var(--dwz-paper);
}

/* ---------------- 侧栏 ---------------- */
.layout__aside {
  display: flex;
  flex-direction: column;
  background: var(--dwz-surface);
  border-right: 1px solid var(--dwz-line);
  transition: width 0.24s cubic-bezier(0.22, 1, 0.36, 1);
  overflow: hidden;
}
html.dark .layout__aside {
  background: var(--dwz-surface);
}

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 58px;
  padding: 0 16px;
  flex-shrink: 0;
  border-bottom: 1px solid var(--dwz-line);
}
.brand--mini {
  justify-content: center;
  padding: 0;
}
.brand__mark {
  width: 32px;
  height: 32px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border-radius: 9px;
  background: var(--dwz-petrol);
  color: var(--el-color-white, #fff);
  font-family: var(--dwz-font-body);
  font-size: 17px;
  font-weight: 700;
  line-height: 1;
}
.brand__text {
  display: flex;
  flex-direction: column;
  line-height: 1.3;
  white-space: nowrap;
}
.brand__name {
  color: var(--dwz-text);
  font-weight: 700;
  font-size: 14.5px;
  letter-spacing: -0.01em;
}
.brand__sub {
  font-size: 11px;
  color: var(--dwz-text-dim);
}
.brand-text-enter-active,
.brand-text-leave-active {
  transition: opacity 0.16s ease;
}
.brand-text-enter-from,
.brand-text-leave-to {
  opacity: 0;
}

.layout__menu {
  flex: 1;
  border-right: none !important;
  padding: 10px 8px;
  overflow-y: auto;
  overflow-x: hidden;
  background: transparent !important;
  --el-menu-bg-color: transparent;
  --el-menu-text-color: var(--dwz-text-dim);
  --el-menu-hover-bg-color: color-mix(in srgb, var(--dwz-ink) 5%, transparent);
  --el-menu-active-color: var(--dwz-petrol);
  --el-menu-item-height: 40px;
}
.layout__menu-group {
  padding: 14px 12px 6px;
  font-size: 11px;
  font-weight: 600;
  color: var(--dwz-text-dim);
  list-style: none;
}
.layout__menu :deep(.el-menu-item) {
  border-radius: 8px;
  margin-bottom: 2px;
  font-size: 13px;
  font-weight: 500;
  color: var(--dwz-text-dim) !important;
  transition:
    background-color 0.16s ease,
    color 0.16s ease;
}
.layout__menu :deep(.el-menu-item:hover) {
  background: color-mix(in srgb, var(--dwz-ink) 5%, transparent) !important;
  color: var(--dwz-ink) !important;
}
.layout__menu :deep(.el-menu-item.is-active) {
  background: var(--dwz-brand-soft) !important;
  color: var(--dwz-petrol-strong) !important;
  font-weight: 600;
}
.layout__menu :deep(.el-menu-item.is-active .el-icon) {
  color: var(--dwz-petrol);
}
.layout__menu :deep(.el-menu-item .el-icon) {
  font-size: 16px;
}

.aside-foot {
  flex-shrink: 0;
  display: flex;
  align-items: center;
  gap: 7px;
  padding: 13px 16px;
  font-size: 11px;
  color: var(--dwz-text-dim);
  border-top: 1px solid var(--dwz-line);
  white-space: nowrap;
}
.aside-foot__dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--dwz-good);
}

/* ---------------- 顶栏 ---------------- */
.layout__body {
  min-width: 0;
}
.layout__header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  background: color-mix(in srgb, var(--dwz-surface) 88%, transparent);
  backdrop-filter: blur(12px);
  border-bottom: 1px solid var(--dwz-line);
  padding: 0 20px;
  position: sticky;
  top: 0;
  z-index: 20;
}
.header-left,
.header-right {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.icon-btn {
  width: 34px;
  height: 34px;
  display: grid;
  place-items: center;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  background: var(--dwz-surface);
  color: var(--dwz-text);
  cursor: pointer;
  transition:
    border-color 0.16s ease,
    color 0.16s ease;
}
.icon-btn:hover {
  border-color: var(--dwz-petrol);
  color: var(--dwz-petrol);
}
.icon-btn:focus-visible {
  outline: 2px solid var(--dwz-petrol);
  outline-offset: 2px;
}

.crumbs :deep(.el-breadcrumb__inner) {
  font-weight: 600;
  color: var(--dwz-text-dim);
}
.crumbs :deep(.el-breadcrumb__item:last-child .el-breadcrumb__inner) {
  color: var(--dwz-ink);
}

.search-trigger {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 34px;
  min-width: 200px;
  padding: 0 9px 0 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  background: var(--dwz-surface-2);
  color: var(--dwz-text-dim);
  font-size: 12.5px;
  cursor: pointer;
  transition:
    border-color 0.16s ease,
    color 0.16s ease,
    background-color 0.16s ease;
}
.search-trigger:hover {
  border-color: var(--dwz-petrol);
  color: var(--dwz-petrol);
  background: var(--dwz-surface);
}
.search-trigger__text {
  flex: 1;
  text-align: left;
}
.search-trigger kbd,
.palette kbd {
  padding: 1px 6px;
  border: 1px solid var(--dwz-line);
  border-radius: 5px;
  background: var(--dwz-surface);
  color: var(--dwz-text-dim);
  font-family: var(--dwz-font-body);
  font-size: 10.5px;
}
.quick-btn {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 34px;
  padding: 0 12px;
  border: 1px solid var(--dwz-petrol);
  border-radius: 8px;
  background: var(--dwz-petrol);
  /* 前景跟着 --el-color-white 走：亮色是白（#155eef 上 5.41:1），
     暗色下令牌把它改成深墨（#6ea0ff 上 7.25:1）—— 浅色主色配白字只有 2.58:1。 */
  color: var(--el-color-white, #fff);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
}
.quick-btn:hover {
  background: var(--dwz-petrol-strong);
  border-color: var(--dwz-petrol-strong);
}
html.dark .quick-btn {
  background: var(--dwz-petrol);
  border-color: var(--dwz-petrol);
}
.quick-btn__caret {
  margin-left: 1px;
}

/* 顶栏「外观」入口：语言与主题收进同一个弹层，减少常驻图标 */
.appearance-trigger {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  width: auto;
  min-width: 34px;
  padding: 0 9px;
  color: var(--dwz-text-dim);
  font-size: 12.5px;
  font-weight: 600;
}
.appearance-trigger__text {
  line-height: 1;
}
.appearance-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
  padding: 2px 2px 4px;
}
.appearance-panel__title {
  margin: 0;
  font-size: 12px;
  font-weight: 700;
  color: var(--dwz-text-dim);
}
.appearance-row {
  display: flex;
  align-items: center;
  gap: 8px;
  min-height: 30px;
}
.appearance-row__label {
  font-size: 12.5px;
  color: var(--dwz-text);
}
.appearance-row__value {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  color: var(--dwz-text-dim);
  font-size: 12px;
  text-align: right;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.appearance-mini-btn {
  display: inline-grid;
  place-items: center;
  min-width: 28px;
  height: 26px;
  padding: 0 7px;
  border: 1px solid var(--dwz-line);
  border-radius: 7px;
  background: var(--dwz-surface);
  color: var(--dwz-text);
  font-size: 11.5px;
  font-weight: 650;
  cursor: pointer;
}
.appearance-mini-btn:hover {
  border-color: var(--dwz-petrol);
  color: var(--dwz-petrol);
}
.appearance-mini-btn:focus-visible {
  outline: 2px solid var(--dwz-petrol);
  outline-offset: 2px;
}

.user-chip {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 9px 4px 4px;
  border-radius: 999px;
  cursor: pointer;
  outline: none;
  transition: background-color 0.16s ease;
}
.user-chip:hover {
  background: var(--dwz-surface-2);
}
.user-chip__avatar {
  width: 30px;
  height: 30px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: #0b1220;
  color: #fff;
  font-weight: 800;
  font-size: 12px;
}
html.dark .user-chip__avatar {
  background: var(--dwz-text);
  color: var(--dwz-paper);
}
.user-chip__meta {
  display: flex;
  flex-direction: column;
  line-height: 1.25;
}
.user-chip__name {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--dwz-text);
}
.user-chip__role {
  font-size: 11px;
  color: var(--dwz-text-dim);
}
.user-chip__caret {
  color: var(--dwz-text-dim);
  font-size: 12px;
}
.user-handle {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

/* ---------------- 内容区 ---------------- */
.layout__main {
  padding: 0;
  background: var(--dwz-paper);
  overflow-y: auto;
  height: calc(100vh - 58px);
}

.demo-banner {
  display: flex;
  align-items: center;
  gap: 8px;
  box-sizing: border-box;
  width: calc(100% - 52px);
  max-width: 1628px;
  margin: 16px auto 0;
  padding: 9px 14px;
  border: 1px solid color-mix(in srgb, var(--el-color-warning) 40%, transparent);
  border-radius: 10px;
  background: color-mix(in srgb, var(--el-color-warning) 11%, var(--dwz-paper));
  color: var(--el-color-warning-dark-2);
  font-size: 13px;
  line-height: 1.5;
}

.demo-banner .el-icon {
  flex: 0 0 auto;
}

/* ---------------- 命令面板 ---------------- */
.palette-backdrop {
  position: fixed;
  inset: 0;
  z-index: 3000;
  display: flex;
  justify-content: center;
  align-items: flex-start;
  padding-top: 12vh;
  background: rgba(11, 18, 32, 0.48);
  backdrop-filter: blur(3px);
}
.palette {
  width: min(520px, calc(100vw - 28px));
  background: var(--dwz-surface);
  border: 1px solid var(--dwz-line);
  border-radius: 14px;
  box-shadow: var(--dwz-shadow-lg, 0 24px 64px rgba(16, 24, 40, 0.18));
  overflow: hidden;
}
.palette__search {
  display: flex;
  align-items: center;
  gap: 9px;
  padding: 12px 14px;
  border-bottom: 1px solid var(--dwz-line);
  color: var(--dwz-text-dim);
}
.palette__search input {
  flex: 1;
  min-width: 0;
  border: 0;
  outline: none;
  background: transparent;
  color: var(--dwz-ink);
  font-size: 14px;
}
.palette__list {
  max-height: 320px;
  margin: 0;
  padding: 6px;
  overflow-y: auto;
  list-style: none;
}
.palette__list li button {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 9px;
  height: 38px;
  padding: 0 10px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--dwz-text);
  font-size: 13px;
  font-weight: 600;
  cursor: pointer;
  text-align: left;
}
.palette__list li button:hover {
  background: var(--dwz-brand-soft);
  color: var(--dwz-petrol-strong);
}
.palette__group {
  margin-left: auto;
  font-size: 11px;
  color: var(--dwz-text-dim);
}
.palette__empty {
  padding: 18px;
  text-align: center;
  color: var(--dwz-text-dim);
  font-size: 12px;
  list-style: none;
}

.notif-trigger {
  position: relative;
}
.notif-badge {
  position: absolute;
  top: 3px;
  right: 3px;
  min-width: 15px;
  height: 15px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--dwz-amber-deep, #c2571a);
  color: #fff;
  font-size: 9.5px;
  font-weight: 700;
  line-height: 15px;
  text-align: center;
  font-variant-numeric: tabular-nums;
}
.notif-panel {
  min-width: 0;
}
.notif-panel__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding-bottom: 8px;
  margin-bottom: 6px;
  border-bottom: 1px solid var(--dwz-line);
  font-size: 13px;
  color: var(--dwz-ink);
}
.notif-read-all {
  border: 0;
  background: transparent;
  color: var(--dwz-petrol);
  font-size: 12px;
  cursor: pointer;
  padding: 2px 4px;
  border-radius: 4px;
}
.notif-read-all:hover {
  background: var(--dwz-brand-soft);
}
.notif-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 4px;
  max-height: 320px;
  overflow-y: auto;
}
.notif-item__btn {
  width: 100%;
  display: flex;
  align-items: flex-start;
  gap: 8px;
  padding: 8px 8px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  text-align: left;
  cursor: pointer;
  color: var(--dwz-text);
}
.notif-item__btn:hover {
  background: var(--dwz-surface-2);
}
.notif-item__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  margin-top: 5px;
  flex-shrink: 0;
  background: var(--dwz-amber-deep, #c2571a);
}
.notif-item--bad .notif-item__dot {
  background: var(--dwz-bad, #d64545);
}
.notif-item__body {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.notif-item__title {
  display: flex;
  align-items: center;
  gap: 6px;
  font-size: 12.5px;
  font-weight: 650;
  color: var(--dwz-ink);
}
.notif-item__count {
  font-size: 11px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--dwz-surface-2);
  color: var(--dwz-text);
  font-weight: 700;
}
.notif-item__desc {
  font-size: 11.5px;
  line-height: 1.45;
  color: var(--dwz-text-dim);
  overflow-wrap: anywhere;
}
.notif-empty {
  margin: 14px 0 6px;
  text-align: center;
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.palette__section {
  list-style: none;
  padding: 8px 10px 4px;
  font-size: 10.5px;
  font-weight: 700;
  letter-spacing: 0.04em;
  color: var(--dwz-text-dim);
}
.palette__remote {
  height: auto !important;
  padding: 7px 10px !important;
  align-items: flex-start !important;
}
.palette__remote-main {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
  flex: 1;
}
.palette__remote-title {
  font-size: 13px;
  font-weight: 650;
  color: var(--dwz-text);
  overflow-wrap: anywhere;
}
.palette__sub {
  font-size: 11px;
  font-weight: 400;
  color: var(--dwz-text-dim);
  overflow-wrap: anywhere;
}
.palette__badge {
  flex-shrink: 0;
  padding: 1px 6px;
  border-radius: 999px;
  background: var(--dwz-surface-2);
  color: var(--dwz-text-dim);
  font-size: 10px;
  font-weight: 600;
}

.workspace-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 32px;
  margin-left: 12px;
  padding: 0 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  background: var(--dwz-surface);
  color: var(--dwz-text);
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  max-width: 220px;
}
.workspace-chip:hover {
  border-color: var(--dwz-petrol);
  color: var(--dwz-ink);
}
.workspace-chip__name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 150px;
}
.ws-menu-item {
  display: inline-flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  min-width: 150px;
}
.ws-menu-current {
  font-size: 11px;
  color: var(--dwz-petrol);
}
.locale-toggle {
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.02em;
}

.skip-link {
  position: fixed;
  top: -48px;
  left: 12px;
  z-index: 4000;
  padding: 9px 14px;
  border-radius: 8px;
  background: var(--dwz-ink-bg);
  color: #fff;
  font-size: 13px;
  font-weight: 650;
  text-decoration: none;
  transition: top 0.15s ease;
}
.skip-link:focus {
  top: 10px;
}
.layout__scrim {
  display: none;
}

/* 当前账号：登录设备 / 两步验证弹窗 */
.session-bar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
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
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 13.5px;
  font-weight: 650;
  color: var(--dwz-ink);
}
.session-current {
  font-size: 11px;
  font-weight: 600;
  color: var(--dwz-petrol);
  border: 1px solid var(--dwz-petrol);
  border-radius: 999px;
  padding: 0 7px;
  line-height: 1.6;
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
.totp-body {
  min-height: 120px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.totp-enabled {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  text-align: center;
  padding-top: 4px;
}
.totp-enabled p {
  margin: 0;
  font-size: 13.5px;
  color: var(--dwz-ink);
}
.totp-hint {
  font-size: 12px !important;
  color: var(--dwz-text-dim) !important;
  line-height: 1.6;
  max-width: 380px;
}
.totp-step {
  margin: 0;
  font-size: 12.5px;
  color: var(--dwz-text-dim);
  line-height: 1.6;
}
.totp-qr {
  display: flex;
  justify-content: center;
  padding: 6px 0;
}
.totp-secret {
  text-align: center;
  font-size: 12.5px;
  padding: 6px 8px;
  background: var(--dwz-surface-2);
  border-radius: 8px;
  overflow-wrap: anywhere;
  user-select: all;
}
.totp-action {
  width: 100%;
}

@media (max-width: 992px) {
  .layout__header {
    padding: 0 12px;
  }
  .crumbs,
  .user-chip__meta,
  .user-chip__caret,
  .search-trigger__text,
  .search-trigger kbd,
  .appearance-trigger__text,
  .quick-btn span,
  .workspace-chip {
    display: none;
  }
  .appearance-trigger {
    width: 34px;
    padding: 0;
  }
  .search-trigger {
    min-width: 34px;
    width: 34px;
    padding: 0;
    justify-content: center;
  }
  .user-chip {
    padding: 2px;
  }
}
@media (max-width: 640px) {
  .brand__sub {
    display: none;
  }
  /* 移动端侧栏改为抽屉：默认收起后不再占用 64px 内容宽度；
     打开时覆盖在内容上方并带遮罩，点击遮罩或菜单项自动收起。 */
  .layout__aside {
    position: fixed;
    top: 0;
    bottom: 0;
    left: 0;
    z-index: 1000;
    width: 224px !important;
    transform: translateX(-100%);
    transition: transform 0.2s cubic-bezier(0.22, 1, 0.36, 1);
    box-shadow: 0 18px 48px rgba(16, 24, 40, 0.22);
  }
  .layout--sidebar-open .layout__aside {
    transform: translateX(0);
  }
  .layout--sidebar-open .layout__scrim {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 900;
    background: rgba(11, 18, 32, 0.44);
  }
  .layout__main {
    height: calc(100vh - 58px);
  }
  .demo-banner {
    width: calc(100% - 24px);
    margin-top: 12px;
  }
  .app-page {
    padding: 14px 12px 22px;
  }
  .app-page__title {
    font-size: 22px;
  }
  .head-actions {
    flex-wrap: wrap;
  }
}
</style>
