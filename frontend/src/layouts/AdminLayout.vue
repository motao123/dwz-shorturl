<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import {
  Odometer,
  Link,
  User,
  UserFilled,
  Stamp,
  TrendCharts,
  Monitor,
  Setting,
  Document,
  Key,
  Connection,
  WarningFilled,
  BellFilled,
  Expand,
  Fold,
  ArrowDown,
  SwitchButton,
  Sunny,
  Moon,
  Search,
  Plus
} from '@element-plus/icons-vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useThemeStore } from '@/stores/theme'
import { hasPermission } from '@/utils/permission'

const route = useRoute()
const router = useRouter()
const appVersion = typeof __APP_VERSION__ === 'string' ? __APP_VERSION__ : ''
const appStore = useAppStore()
const authStore = useAuthStore()
const themeStore = useThemeStore()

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
}

interface MenuGroup {
  title: string
  entries: MenuEntry[]
}

// 后台菜单按职能分组：总览 / 短链业务 / 用户与权限 / 系统运维 / 开放能力。
// perm 为该菜单项所需权限点，无权限时整项隐藏，分组内全部隐藏时整组隐藏。
const menuGroups: MenuGroup[] = [
  {
    title: '总览',
    entries: [{ path: '/dashboard', title: '仪表盘', icon: Odometer, perm: 'stats.read' }]
  },
  {
    title: '短链业务',
    entries: [
      { path: '/short-urls', title: '短链管理', icon: Link, perm: 'short_urls.read' },
      { path: '/domains', title: '域名管理', icon: Connection, perm: 'domains.read' },
      { path: '/stats', title: '统计分析', icon: TrendCharts, perm: 'stats.read' }
    ]
  },
  {
    title: '用户与权限',
    entries: [
      { path: '/users', title: '用户管理', icon: User, perm: 'users.read' },
      { path: '/members', title: '注册用户', icon: UserFilled, perm: 'members.read' },
      { path: '/roles', title: '角色管理', icon: Stamp, perm: 'roles.read' }
    ]
  },
  {
    title: '内容与安全',
    entries: [
      { path: '/violations', title: '违规审核', icon: WarningFilled, perm: 'violations.read' }
    ]
  },
  {
    title: '系统运维',
    entries: [
      { path: '/monitor', title: '系统监控', icon: Monitor, perm: 'monitor.read' },
      { path: '/configs', title: '系统配置', icon: Setting, perm: 'configs.read' },
      { path: '/audit-logs', title: '审计日志', icon: Document, perm: 'audit.read' }
    ]
  },
  {
    title: '开放能力',
    entries: [
      { path: '/api-keys', title: 'API 密钥', icon: Key, perm: 'api_keys.read' },
      { path: '/api-docs', title: 'API 文档', icon: Document, perm: 'api_keys.read' },
      { path: '/webhooks', title: 'Webhook 推送', icon: BellFilled, perm: 'webhooks.read' }
    ]
  }
]

const visibleMenus = computed(() =>
  menuGroups
    .map((group) => ({
      title: group.title,
      entries: group.entries.filter((m) => !m.perm || hasPermission(m.perm))
    }))
    .filter((group) => group.entries.length > 0)
)

const allMenus = computed(() =>
  visibleMenus.value.flatMap((g) => g.entries.map((entry) => ({ ...entry, group: g.title })))
)

const activeMenu = computed(() => '/' + (route.path.split('/')[1] || 'dashboard'))

const crumbs = computed(() => {
  const current = allMenus.value.find((m) => m.path === activeMenu.value)
  return [
    { title: '首页', path: '/dashboard' },
    ...(current ? [{ title: current.title, path: current.path }] : [])
  ]
})

watch(
  crumbs,
  (val) => appStore.setBreadcrumbs(val),
  { immediate: true }
)

const paletteOpen = ref(false)
const paletteQuery = ref('')
const paletteInput = ref<HTMLInputElement | null>(null)
const paletteResults = computed(() => {
  const q = paletteQuery.value.trim().toLowerCase()
  return allMenus.value.filter(
    (m) => !q || m.title.toLowerCase().includes(q) || m.group.toLowerCase().includes(q)
  )
})

function openPalette() {
  paletteQuery.value = ''
  paletteOpen.value = true
  nextTick(() => paletteInput.value?.focus())
}
function closePalette() {
  paletteOpen.value = false
}
function goFromPalette(path: string) {
  closePalette()
  router.push(path)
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
onMounted(() => window.addEventListener('keydown', onGlobalKeydown))
onBeforeUnmount(() => window.removeEventListener('keydown', onGlobalKeydown))

const roleLabel = computed(() => {
  const map: Record<string, string> = {
    super_admin: '超级管理员',
    admin: '管理员',
    operator: '运营',
    viewer: '只读'
  }
  const first = authStore.roles[0]
  return first ? map[first] ?? first : '—'
})

async function handleLogout() {
  try {
    await ElMessageBox.confirm('确定要退出登录吗？', '提示', {
      confirmButtonText: '退出登录',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }
  await authStore.logout()
  ElMessage.success('已退出登录')
  router.push('/login')
}
</script>

<template>
  <el-container class="layout" :class="{ 'layout--sidebar-open': !appStore.sidebarCollapsed }">
    <a class="skip-link" href="#main-content">跳到主内容</a>
    <!-- 移动端侧栏展开时的遮罩；桌面端由 CSS 隐藏 -->
    <div v-if="!appStore.sidebarCollapsed" class="layout__scrim" aria-hidden="true" @click="appStore.setSidebarCollapsed(true)"></div>
    <!-- 侧栏 -->
    <el-aside :width="`${appStore.sidebarWidth}px`" class="layout__aside">
      <div class="brand" :class="{ 'brand--mini': appStore.sidebarCollapsed }">
        <div class="brand__mark" aria-hidden="true">↗</div>
        <transition name="brand-text">
          <div v-show="!appStore.sidebarCollapsed" class="brand__text">
            <span class="brand__name">DWZ 短网址</span>
            <span class="brand__sub">管理后台</span>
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
             （aria-required-children / aria-required-parent，各 1+14 个节点）。
             改成把分组标题作为 role=presentation 的兄弟节点，菜单项直接挂在 menubar 下。 -->
        <template v-for="group in visibleMenus" :key="group.title">
          <li v-if="!appStore.sidebarCollapsed" class="layout__menu-group" role="presentation">
            {{ group.title }}
          </li>
          <el-menu-item v-for="item in group.entries" :key="item.path" :index="item.path">
            <el-icon><component :is="item.icon" /></el-icon>
            <template #title><span>{{ item.title }}</span></template>
          </el-menu-item>
        </template>
      </el-menu>

      <div v-show="!appStore.sidebarCollapsed" class="aside-foot">
        <span class="aside-foot__dot" aria-hidden="true"></span> v{{ appVersion }} · 服务运行中
      </div>
    </el-aside>

    <el-container class="layout__body">
      <!-- 顶栏 -->
      <el-header class="layout__header" height="58px">
        <div class="header-left">
          <button class="icon-btn" aria-label="切换侧栏" :title="appStore.sidebarCollapsed ? '展开菜单' : '收起菜单'" @click="appStore.toggleSidebar()">
            <el-icon :size="17"><component :is="appStore.sidebarCollapsed ? Expand : Fold" /></el-icon>
          </button>
          <el-breadcrumb separator="/" class="crumbs">
            <el-breadcrumb-item v-for="(c, i) in crumbs" :key="c.path ?? i" :to="c.path ? { path: c.path } : undefined">
              {{ c.title }}
            </el-breadcrumb-item>
          </el-breadcrumb>
        </div>

        <div class="header-right">
          <button class="search-trigger" type="button" aria-label="搜索功能 ⌘K" @click="openPalette">
            <el-icon :size="15"><Search /></el-icon>
            <span class="search-trigger__text">搜索功能</span>
            <kbd>⌘K</kbd>
          </button>
          <button class="quick-btn" type="button" @click="router.push('/short-urls')">
            <el-icon :size="14"><Plus /></el-icon><span>短链管理</span>
          </button>
          <el-dropdown trigger="click" @command="(cmd: string) => cmd === 'logout' && handleLogout()">
            <div class="user-chip">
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
                  <span class="user-handle">当前账号：{{ authStore.userInfo?.username }}</span>
                </el-dropdown-item>
                <el-dropdown-item divided command="logout">
                  <el-icon><SwitchButton /></el-icon>退出登录
                </el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>

          <button class="icon-btn" aria-label="切换主题" :title="themeStore.dark ? '切换到浅色' : '切换到深色'" @click="themeStore.toggle()">
            <el-icon :size="17"><component :is="themeStore.dark ? Sunny : Moon" /></el-icon>
          </button>
        </div>
      </el-header>

      <!-- 内容区 -->
      <el-main id="main-content" tabindex="-1" class="layout__main">
        <router-view v-slot="{ Component }">
          <transition name="dwz-fade" mode="out-in">
            <component :is="Component" />
          </transition>
        </router-view>
      </el-main>
    </el-container>

    <!-- 命令面板 -->
    <div v-if="paletteOpen" class="palette-backdrop" role="dialog" aria-modal="true" aria-label="快速导航" @click.self="closePalette">
      <section class="palette">
        <div class="palette__search">
          <el-icon :size="16"><Search /></el-icon>
          <input ref="paletteInput" v-model="paletteQuery" placeholder="搜索功能…" aria-label="搜索功能" @keyup.enter="paletteResults[0] && goFromPalette(paletteResults[0].path)" />
          <kbd>ESC</kbd>
        </div>
        <ul class="palette__list">
          <li v-for="item in paletteResults" :key="item.path">
            <button type="button" @click="goFromPalette(item.path)">
              <el-icon :size="15"><component :is="item.icon" /></el-icon>
              <span>{{ item.title }}</span>
              <span class="palette__group">{{ item.group }}</span>
            </button>
          </li>
          <li v-if="!paletteResults.length" class="palette__empty">没有匹配的功能</li>
        </ul>
      </section>
    </div>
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
html.dark .layout__aside { background: var(--dwz-surface); }

.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  height: 58px;
  padding: 0 16px;
  flex-shrink: 0;
  border-bottom: 1px solid var(--dwz-line);
}
.brand--mini { justify-content: center; padding: 0; }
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
.brand__text { display: flex; flex-direction: column; line-height: 1.3; white-space: nowrap; }
.brand__name { color: var(--dwz-text); font-weight: 700; font-size: 14.5px; letter-spacing: -0.01em; }
.brand__sub { font-size: 11px; color: var(--dwz-text-dim); }
.brand-text-enter-active, .brand-text-leave-active { transition: opacity 0.16s ease; }
.brand-text-enter-from, .brand-text-leave-to { opacity: 0; }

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
  transition: background-color 0.16s ease, color 0.16s ease;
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
.layout__menu :deep(.el-menu-item.is-active .el-icon) { color: var(--dwz-petrol); }
.layout__menu :deep(.el-menu-item .el-icon) { font-size: 16px; }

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
.aside-foot__dot { width: 6px; height: 6px; border-radius: 50%; background: var(--dwz-good); }

/* ---------------- 顶栏 ---------------- */
.layout__body { min-width: 0; }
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
.header-left, .header-right { display: flex; align-items: center; gap: 10px; min-width: 0; }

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
  transition: border-color 0.16s ease, color 0.16s ease;
}
.icon-btn:hover { border-color: var(--dwz-petrol); color: var(--dwz-petrol); }
.icon-btn:focus-visible { outline: 2px solid var(--dwz-petrol); outline-offset: 2px; }

.crumbs :deep(.el-breadcrumb__inner) { font-weight: 600; color: var(--dwz-text-dim); }
.crumbs :deep(.el-breadcrumb__item:last-child .el-breadcrumb__inner) { color: var(--dwz-ink); }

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
  transition: border-color 0.16s ease, color 0.16s ease, background-color 0.16s ease;
}
.search-trigger:hover { border-color: var(--dwz-petrol); color: var(--dwz-petrol); background: var(--dwz-surface); }
.search-trigger__text { flex: 1; text-align: left; }
.search-trigger kbd, .palette kbd {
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
.quick-btn:hover { background: var(--dwz-petrol-strong); border-color: var(--dwz-petrol-strong); }
html.dark .quick-btn { background: var(--dwz-petrol); border-color: var(--dwz-petrol); }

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
.user-chip:hover { background: var(--dwz-surface-2); }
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
html.dark .user-chip__avatar { background: var(--dwz-text); color: var(--dwz-paper); }
.user-chip__meta { display: flex; flex-direction: column; line-height: 1.25; }
.user-chip__name { font-size: 12.5px; font-weight: 600; color: var(--dwz-text); }
.user-chip__role { font-size: 11px; color: var(--dwz-text-dim); }
.user-chip__caret { color: var(--dwz-text-dim); font-size: 12px; }
.user-handle { font-size: 12px; color: var(--dwz-text-dim); }

/* ---------------- 内容区 ---------------- */
.layout__main {
  padding: 0;
  background: var(--dwz-paper);
  overflow-y: auto;
  height: calc(100vh - 58px);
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
.palette__list { max-height: 320px; margin: 0; padding: 6px; overflow-y: auto; list-style: none; }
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
.palette__list li button:hover { background: var(--dwz-brand-soft); color: var(--dwz-petrol-strong); }
.palette__group { margin-left: auto; font-size: 11px; color: var(--dwz-text-dim); }
.palette__empty { padding: 18px; text-align: center; color: var(--dwz-text-dim); font-size: 12px; list-style: none; }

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
.skip-link:focus { top: 10px; }
.layout__scrim { display: none; }

@media (max-width: 992px) {
  .layout__header { padding: 0 12px; }
  .crumbs, .user-chip__meta, .user-chip__caret, .search-trigger__text, .search-trigger kbd, .quick-btn span { display: none; }
  .search-trigger { min-width: 34px; width: 34px; padding: 0; justify-content: center; }
  .user-chip { padding: 2px; }
}
@media (max-width: 640px) {
  .brand__sub { display: none; }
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
  .layout--sidebar-open .layout__aside { transform: translateX(0); }
  .layout--sidebar-open .layout__scrim {
    display: block;
    position: fixed;
    inset: 0;
    z-index: 900;
    background: rgba(11, 18, 32, 0.44);
  }
  .layout__main { height: calc(100vh - 58px); }
  .app-page { padding: 14px 12px 22px; }
  .app-page__title { font-size: 22px; }
  .head-actions { flex-wrap: wrap; }
}
</style>
