import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import NProgress from 'nprogress'
import { useAuthStore } from '@/stores/auth'
import { useWorkspaceStore } from '@/stores/workspace'
import { t } from '@/i18n'
import { hasPermission } from '@/utils/permission'

NProgress.configure({ showSpinner: false, easing: 'ease', speed: 500 })

const routes: RouteRecordRaw[] = [
  {
    path: '/login',
    name: 'Login',
    component: () => import('@/views/login/LoginView.vue'),
    meta: { title: '登录', public: true }
  },
  {
    path: '/403',
    name: 'Forbidden',
    component: () => import('@/views/error/ForbiddenView.vue'),
    meta: { title: '无权限', public: true }
  },
  {
    path: '/',
    component: () => import('@/layouts/AdminLayout.vue'),
    redirect: '/dashboard',
    children: [
      {
        path: 'dashboard',
        name: 'Dashboard',
        component: () => import('@/views/dashboard/DashboardView.vue'),
        meta: { title: '仪表盘', icon: 'Odometer', perm: 'stats.read' }
      },
      {
        path: 'short-urls',
        name: 'ShortUrls',
        component: () => import('@/views/short-urls/ShortUrlList.vue'),
        meta: { title: '短链管理', icon: 'Link', perm: 'short_urls.read' }
      },
      {
        path: 'domains',
        name: 'Domains',
        component: () => import('@/views/domains/DomainList.vue'),
        meta: { title: '域名管理', icon: 'Connection', perm: 'domains.read' }
      },
      {
        path: 'users',
        name: 'Users',
        component: () => import('@/views/users/UserList.vue'),
        meta: { title: '管理员与角色', icon: 'User', perm: 'users.read' }
      },
      {
        path: 'members',
        name: 'Members',
        component: () => import('@/views/members/MemberList.vue'),
        meta: { title: '会员', icon: 'UserFilled', perm: 'members.read' }
      },
      {
        path: 'roles',
        name: 'Roles',
        component: () => import('@/views/roles/RoleList.vue'),
        meta: { title: '管理员与角色', icon: 'Stamp', perm: 'roles.read' }
      },
      {
        path: 'bio-pages',
        name: 'BioPages',
        component: () => import('@/views/bio/BioPagesView.vue'),
        meta: { title: '个人主页', icon: 'Postcard', perm: 'short_urls.read' }
      },
      {
        path: 'conversions',
        name: 'Conversions',
        component: () => import('@/views/conversions/ConversionsView.vue'),
        meta: { title: '数据分析', icon: 'Aim', perm: 'stats.read' }
      },
      {
        path: 'stats',
        name: 'Stats',
        component: () => import('@/views/stats/StatsView.vue'),
        meta: { title: '数据分析', icon: 'TrendCharts', perm: 'stats.read' }
      },
      {
        path: 'monitor',
        name: 'Monitor',
        component: () => import('@/views/monitor/MonitorView.vue'),
        meta: { title: '系统监控', icon: 'Monitor', perm: 'monitor.read' }
      },
      {
        path: 'configs',
        name: 'Configs',
        component: () => import('@/views/configs/ConfigView.vue'),
        meta: { title: '系统配置', icon: 'Setting', perm: 'configs.read' }
      },
      {
        path: 'notification-settings',
        name: 'NotificationSettings',
        component: () => import('@/views/notifications/NotificationSettingsView.vue'),
        meta: { title: '通知设置', icon: 'Bell', perm: 'configs.read' }
      },
      {
        path: 'audit-logs',
        name: 'AuditLogs',
        component: () => import('@/views/audit/AuditLogList.vue'),
        meta: { title: '审计日志', icon: 'Document', perm: 'audit.read' }
      },
      {
        path: 'violations',
        name: 'Violations',
        component: () => import('@/views/violations/ViolationReviewList.vue'),
        meta: { title: '违规审核', icon: 'WarningFilled', perm: 'violations.read' }
      },
      {
        path: 'api-keys',
        name: 'ApiKeys',
        component: () => import('@/views/api-keys/ApiKeyList.vue'),
        meta: { title: 'API 密钥', icon: 'Key', perm: 'api_keys.read' }
      },
      {
        path: 'api-docs',
        name: 'ApiDocs',
        component: () => import('@/views/api-docs/ApiDocsView.vue'),
        meta: { title: 'API 文档', icon: 'Document', perm: 'api_keys.read' }
      },
      {
        path: 'webhooks',
        name: 'Webhooks',
        component: () => import('@/views/webhooks/WebhookList.vue'),
        meta: { title: 'Webhook', icon: 'BellFilled', perm: 'webhooks.read' }
      },
      {
        path: 'workspaces',
        name: 'Workspaces',
        component: () => import('@/views/workspaces/WorkspacesView.vue'),
        meta: { title: '工作区', icon: 'OfficeBuilding' }
      }
    ]
  },
  {
    path: '/:pathMatch(.*)*',
    redirect: '/dashboard'
  }
]

const router = createRouter({
  history: createWebHistory('/admin/'),
  routes
})

router.beforeEach(async (to) => {
  NProgress.start()
  document.title = to.meta.title ? `${t(to.meta.title as string)} · ${t('管理后台')}` : t('管理后台')

  const auth = useAuthStore()

  // 会话凭证在 HttpOnly Cookie 里，前端看不到；每次新页面加载都要用 /auth/me
  // 确认一次，不能靠 localStorage 里的旧用户信息判断登录态。
  if (!auth.sessionReady) {
    await auth.ensureSession()
  }

  if (to.meta.public) {
    // 已登录用户访问登录页时直接回仪表盘
    if (auth.isLoggedIn && to.path === '/login') {
      return { path: '/dashboard' }
    }
    return true
  }

  if (!auth.isLoggedIn) {
    return { path: '/login', query: { redirect: to.fullPath } }
  }

  // P1: 路由级权限校验，防止低权限用户直接改 URL 进入无权限页面
  if (to.meta.perm && !hasPermission(to.meta.perm as string)) {
    return { path: '/403' }
  }

  // 进入管理台前先确认工作区列表：记住的 id 失效时立即回退到可用工作区，
  // 避免页面带着越权/已停用的 X-Workspace-Id 发出首批请求。
  const workspace = useWorkspaceStore()
  if (!workspace.loaded) {
    await workspace.load()
  }

  return true
})

router.afterEach(() => {
  NProgress.done()
})

export default router
