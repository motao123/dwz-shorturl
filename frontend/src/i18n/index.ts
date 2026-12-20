import { ref } from 'vue'

export type AppLocale = 'zh-CN' | 'en-US'

export const LOCALE_STORAGE_KEY = 'dwz_locale'

export const SUPPORTED_LOCALES: { value: AppLocale; label: string }[] = [
  { value: 'zh-CN', label: '简体中文' },
  { value: 'en-US', label: 'English' }
]

function readLocale(): AppLocale {
  try {
    const raw = localStorage.getItem(LOCALE_STORAGE_KEY)
    if (raw === 'en-US' || raw === 'zh-CN') return raw
  } catch {
    /* ignore */
  }
  return 'zh-CN'
}

export const locale = ref<AppLocale>(readLocale())

function syncDocumentLang() {
  try {
    document.documentElement.lang = locale.value
  } catch {
    /* ignore */
  }
}
syncDocumentLang()

export function setLocale(next: AppLocale): void {
  locale.value = next
  try {
    localStorage.setItem(LOCALE_STORAGE_KEY, next)
  } catch {
    /* ignore */
  }
  syncDocumentLang()
}

export function toggleLocale(): AppLocale {
  const next: AppLocale = locale.value === 'zh-CN' ? 'en-US' : 'zh-CN'
  setLocale(next)
  return next
}

function interpolate(template: string, vars?: Record<string, string | number>): string {
  if (!vars) return template
  return template.replace(/\{(\w+)\}/g, (_, key: string) =>
    vars[key] !== undefined && vars[key] !== null ? String(vars[key]) : `{${key}}`
  )
}

// English dictionary keyed by the Simplified Chinese source string. Keeping the
// Chinese string as the key makes zh-CN the zero-cost fallback: any string not
// wrapped in t() (or missing from the dictionary) still renders readable text.
// Scope: admin console shell, login, account-security dialogs, workspaces and
// the dashboard; additional pages can be added incrementally by extending this
// table without touching existing call sites.
const EN: Record<string, string> = {
  // Shell / navigation
  '总览': 'Overview',
  '短链业务': 'Short Links',
  '用户与权限': 'Users & Access',
  '内容与安全': 'Content & Safety',
  '系统运维': 'Operations',
  '开放能力': 'Integrations',
  '仪表盘': 'Dashboard',
  '短链管理': 'Short Links',
  '域名管理': 'Domains',
  '统计分析': 'Analytics',
  '用户管理': 'Users',
  '注册用户': 'Members',
  '角色管理': 'Roles',
  '违规审核': 'Review queue',
  '系统监控': 'Monitoring',
  '系统配置': 'Settings',
  '审计日志': 'Audit Logs',
  'API 密钥': 'API Keys',
  'API 文档': 'API Docs',
  'Webhook 推送': 'Webhooks',
  '工作区': 'Workspaces',
  '管理工作区': 'Manage workspaces',
  '首页': 'Home',
  '跳到主内容': 'Skip to main content',
  '切换侧栏': 'Toggle sidebar',
  '展开菜单': 'Expand menu',
  '收起菜单': 'Collapse menu',
  '搜索功能 / 数据 ⌘K': 'Search pages / data ⌘K',
  '搜索功能 / 数据': 'Search pages / data',
  '搜索功能与业务数据': 'Search pages and business data',
  '正在搜索业务数据…': 'Searching business data…',
  '没有匹配的业务数据': 'No matching business data',
  '没有匹配的功能': 'No matching pages',
  '功能页面': 'Pages',
  '快速导航': 'Quick navigation',
  '通知中心': 'Notifications',
  '暂无待办通知': 'No notifications',
  '全部已读': 'Mark all read',
  '当前账号：{name}': 'Signed in as {name}',
  '登录设备': 'Signed-in devices',
  '两步验证': 'Two-factor auth',
  '退出登录': 'Sign out',
  '确定要退出登录吗？': 'Sign out of the admin console?',
  '提示': 'Confirm',
  '取消': 'Cancel',
  '已退出登录': 'Signed out',
  '切换到浅色': 'Switch to light theme',
  '切换到深色': 'Switch to dark theme',
  '切换语言': 'Switch language',
  '服务运行中': 'Service running',
  '管理后台': 'Admin Console',
  'DWZ 短网址': 'DWZ ShortURL',
  '超级管理员': 'Super admin',
  '管理员': 'Admin',
  '运营': 'Operator',
  '只读': 'Viewer',
  // Session / TOTP dialogs
  '共 {n} 台活跃设备。退出后该设备上的登录状态立即失效。': '{n} active device(s). Signing a device out revokes its session immediately.',
  '刷新': 'Refresh',
  '退出其他设备': 'Sign out other devices',
  '当前设备': 'This device',
  '暂无登录设备': 'No signed-in devices',
  '关闭': 'Close',
  '退出': 'Sign out',
  '已退出 {n} 台其他设备': 'Signed out {n} other device(s)',
  '没有其他登录设备需要退出': 'No other devices to sign out',
  '当前账号已开启两步验证（TOTP）。': 'Two-factor authentication (TOTP) is enabled for this account.',
  '登录时需要输入 6 位动态验证码；开启「强制管理员两步验证」或「高风险操作二次验证」后，关闭入口会被锁定。': 'Signing in requires a 6-digit code. While the mandatory 2FA or high-risk step-up policy is enabled, disabling is locked.',
  '如需关闭，请输入身份验证器当前显示的 6 位动态验证码：': 'To disable it, enter the current 6-digit code from your authenticator:',
  '6 位动态验证码': '6-digit code',
  '关闭两步验证': 'Disable two-factor auth',
  '1. 使用身份验证器 App（Google Authenticator 等）扫描二维码，或手动输入密钥：': '1. Scan the QR code with an authenticator app (Google Authenticator, etc.) or enter the secret manually:',
  '2. 输入 App 显示的 6 位动态验证码完成绑定：': '2. Enter the 6-digit code shown in the app to finish:',
  '确认并开启': 'Confirm & enable',
  '请输入身份验证器显示的 6 位数字验证码': 'Enter the 6-digit code from your authenticator app',
  '两步验证已开启': 'Two-factor authentication enabled',
  '请输入当前动态验证码后再关闭': 'Enter the current 6-digit code to disable',
  '关闭后登录只需密码，目标设备上的敏感操作也不再要求动态码二次确认。确定关闭吗？': 'After disabling, sign-in only needs the password and sensitive actions no longer ask for a code. Disable anyway?',
  '两步验证已关闭': 'Two-factor authentication disabled',
  // Login page
  '让每一条短链都清晰可控。': 'Every short link, clear and under control.',
  '创建短链、查看访问趋势、管理域名与权限，日常运营所需的操作都集中在一个工作台里。': 'Create links, track traffic, manage domains and roles — daily operations in one console.',
  '短链创建、分组与批量管理': 'Create, group and bulk-manage short links',
  '点击趋势、来源与地域统计': 'Click trends, referrers and geo stats',
  '角色权限、操作审计与安全防护': 'Role-based access, audit trail and security',
  '简单、稳健、专注于短网址管理': 'Simple, reliable, focused on short links',
  'DWZ 短网址 · 管理后台': 'DWZ ShortURL · Admin Console',
  '登录管理后台': 'Sign in to Admin Console',
  '请输入管理员账号和密码': 'Enter your administrator username and password',
  '用户名': 'Username',
  '密码': 'Password',
  '登录': 'Sign in',
  '仅限授权管理员访问 · 所有操作都会被审计记录': 'Authorized administrators only · All actions are audited',
  '请输入用户名': 'Please enter your username',
  '用户名长度为 2 - 32 个字符': 'Username must be 2–32 characters',
  '请输入密码': 'Please enter your password',
  '密码长度至少 6 位': 'Password must be at least 6 characters',
  '请输入 6 位验证码': 'Please enter the 6-digit code',
  '验证码为 6 位数字': 'The code must be 6 digits',
  '登录成功，欢迎回来': 'Signed in successfully',
  '或': 'or',
  '使用 {name} 登录': 'Sign in with {name}',
  '该账号已开启两步验证，请输入验证码': 'Two-factor authentication is enabled. Enter your code.',
  '登录失败，请检查用户名或密码': 'Sign-in failed. Check your username and password.',
  // Dashboard
  '刷新数据': 'Refresh data',
  '短链总数': 'Total links',
  '今日新增': 'New today',
  '今日点击': 'Clicks today',
  '活跃率': 'Active rate',
  '待办工作台': 'Action items',
  '需要关注和处理的异常与待办': 'Issues and items that need attention',
  '全部正常': 'All clear',
  '{n} 项待处理': '{n} pending',
  '暂无待处理事项': 'Nothing pending',
  '待办数据加载失败': 'Failed to load action items',
  '近 7 日点击趋势': '7-day click trend',
  '最近 7 天每日点击量': 'Daily clicks over the last 7 days',
  '点击量': 'Clicks',
  '暂无趋势数据': 'No trend data yet',
  '概览数据加载失败': 'Failed to load overview',
  '趋势数据加载失败': 'Failed to load trend',
  // Workspaces
  '所有者': 'Owner',
  '成员': 'Member',
  '已切换到工作区「{name}」，正在刷新页面…': 'Switched to workspace “{name}”, reloading…',
  '请填写工作区名称': 'Please enter a workspace name',
  '工作区已更新': 'Workspace updated',
  '工作区已创建': 'Workspace created',
  '保存工作区失败': 'Failed to save workspace',
  '确定删除工作区「{name}」吗？该工作区停用后，其中的短链、域名、API 密钥、Webhook 与审计日志将无法再通过控制台访问（数据仍保留在数据库）。': 'Delete workspace “{name}”? Its short links, domains, API keys, webhooks and audit logs will no longer be accessible from the console (data remains in the database).',
  '删除工作区': 'Delete workspace',
  '工作区已删除': 'Workspace deleted',
  '删除工作区失败': 'Failed to delete workspace',
  '加载工作区成员失败': 'Failed to load workspace members',
  '请输入管理员的用户名或邮箱': 'Enter an administrator username or email',
  '成员已添加': 'Member added',
  '添加成员失败': 'Failed to add member',
  '成员角色已更新': 'Member role updated',
  '更新角色失败': 'Failed to update role',
  '确定将「{name}」移出工作区「{ws}」吗？移出后该管理员将无法再访问此工作区的数据。': 'Remove “{name}” from workspace “{ws}”? They will lose access to its data.',
  '移除成员': 'Remove member',
  '成员已移除': 'Member removed',
  '移除成员失败': 'Failed to remove member',
  '按团队或业务隔离短链、域名、API 密钥与 Webhook；切换工作区后，列表与统计只展示该工作区内的数据。': 'Isolate short links, domains, API keys and webhooks per team or brand. Lists and stats only show data in the active workspace.',
  '新建工作区': 'New workspace',
  '当前工作区': 'Active workspace',
  '{n} 位成员': '{n} member(s)',
  '创建于 {date}': 'Created {date}',
  '暂无说明': 'No description',
  '切换到此工作区': 'Switch to this workspace',
  '正在使用': 'In use',
  '编辑': 'Edit',
  '删除': 'Delete',
  '暂无可访问的工作区': 'No workspaces available',
  '编辑工作区': 'Edit workspace',
  '工作区名称': 'Workspace name',
  '例如：市场部 / 品牌 A': 'e.g. Marketing / Brand A',
  '说明（可选）': 'Description (optional)',
  '用于说明该工作区的用途或归属团队': 'Explain what this workspace is for or which team owns it',
  '保存修改': 'Save changes',
  '创建工作区': 'Create workspace',
  '工作区成员 · {name}': 'Workspace members · {name}',
  '管理员用户名或邮箱': 'Admin username or email',
  '添加成员': 'Add member',
  '成员角色': 'Member role',
  '移除': 'Remove',
  '暂无成员': 'No members',
  // Todo items (fallback labels from the API)
  '域名证书': 'Domain certificates',
  'Webhook 投递失败': 'Webhook deliveries',
  'Webhook 投递队列失败': 'Webhook queue failures',
  '待验证会员': 'Unverified members',
  '已过期短链': 'Expired links',
  '失效短链': 'Broken links',
  '邮件投递失败': 'Mail delivery failures',
  '条链接等待人工复核': 'links waiting for manual review',
  '个域名证书已过期或 30 天内到期': 'domain certificates expired or expiring within 30 days',
  '条投递在近 24 小时内失败': 'deliveries failed in the last 24 hours',
  '个 Webhook 投递任务重试耗尽，可在「Webhook 推送 → 投递队列」手动重试': 'webhook jobs exhausted retries — retry them in Webhooks → Delivery queue',
  '位注册用户尚未验证邮箱': 'members have not verified their email',
  '条短链已过有效期，可清理或续期': 'links are past expiry and can be cleaned up or renewed',
  '条启用中的短链目标地址巡检异常（已连续失败），请复核后决定停用或修复': 'active links failed repeated destination checks — review and disable or fix',
  '封邮件近 24 小时重试耗尽，请检查「系统监控 → 邮件投递」与 SMTP 配置': 'emails exhausted retries in the last 24 hours — check Monitoring → Mail deliveries and SMTP settings'
}

export function t(zh: string, vars?: Record<string, string | number>): string {
  const template = locale.value === 'en-US' ? EN[zh] ?? zh : zh
  return interpolate(template, vars)
}

/** Translate a todo item label/description returned by the backend. */
export function todoText(key: string, chinese: string): string {
  if (locale.value !== 'en-US') return chinese
  if (key === 'violations') return EN['违规审核'] ?? chinese
  return EN[chinese] ?? chinese
}
