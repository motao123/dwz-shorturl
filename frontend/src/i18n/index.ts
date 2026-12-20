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
  '封邮件近 24 小时重试耗尽，请检查「系统监控 → 邮件投递」与 SMTP 配置': 'emails exhausted retries in the last 24 hours — check Monitoring → Mail deliveries and SMTP settings',
  // ---- Expanded console coverage (v1.19): tables, forms, dialogs, statuses ----
  '未知': 'Unknown',
  '禁用': 'Disable',
  '删除失败': 'Delete failed',
  '复制': 'Copy',
  '查询': 'Search',
  '次数': 'Count',
  '事件': 'Event',
  '操作失败': 'Operation failed',
  '未知设备': 'Unknown device',
  '重置密码': 'Reset password',
  '删除短链': 'Delete link',
  '1 年': '1 year',
  '从未登录': 'Never signed in',
  '创建密钥': 'Create key',
  '已归档': 'Archived',
  '强制下线': 'Force sign-out',
  '批量删除': 'Bulk delete',
  '投递中': 'Delivering',
  '永久有效': 'Never expires',
  '类型': 'Type',
  '重置': 'Reset',
  '优先级': 'Priority',
  '保存失败': 'Save failed',
  '全部强制下线': 'Sign out all devices',
  '其他设置': 'Other settings',
  '创建时间': 'Created at',
  '删除用户': 'Delete user',
  '删除角色': 'Delete role',
  '加载中': 'Loading',
  '加载登录设备失败': 'Failed to load devices',
  '吊销': 'Revoke',
  '吊销密钥': 'Revoke key',
  '否': 'No',
  '回填处理结果': 'Save handling result',
  '复制短链': 'Copy short link',
  '密码至少 6 位': 'Password must be at least 6 characters',
  '待审核': 'Pending review',
  '待投递': 'Pending',
  '按状态筛选': 'Filter by status',
  '无响应': 'No response',
  '无记录': 'No records',
  '时间': 'Time',
  '暂无数据': 'No data',
  '未巡检': 'Not checked',
  '未设置': 'Not set',
  '标记已审': 'Mark reviewed',
  '永久': 'Forever',
  '测试 Ping': 'Test ping',
  '添加域名': 'Add domain',
  '目标失效': 'Target broken',
  '目标正常': 'Target healthy',
  '直接访问': 'Direct',
  '编辑短链': 'Edit link',
  '轮换密钥': 'Rotate key',
  '邮箱已验证': 'Email verified',
  '1 天': '1 day',
  '180 天': '180 days',
  '90 天': '90 days',
  'Logo 读取失败': 'Failed to read logo',
  'URL 格式不正确': 'Invalid URL format',
  '不修改': 'Keep unchanged',
  '不可用': 'Unavailable',
  '不限制': 'Unlimited',
  '中国': 'China',
  '中国台湾': 'Taiwan, China',
  '中国澳门': 'Macao, China',
  '中国香港': 'Hong Kong, China',
  '丹麦': 'Denmark',
  '举报': 'Report',
  '乌克兰': 'Ukraine',
  '从未使用': 'Never used',
  '以色列': 'Israel',
  '便于识别的备注名': 'Optional note to recognise this link',
  '俄罗斯': 'Russia',
  '修改前': 'Before',
  '修改后': 'After',
  '关闭失败': 'Failed to close',
  '创建失败': 'Create failed',
  '创建用户': 'Create user',
  '创建角色': 'Create role',
  '删除域名': 'Delete domain',
  '前景色与背景色不能相同': 'Foreground and background colors must differ',
  '加拿大': 'Canada',
  '加载中…': 'Loading…',
  '协议': 'Protocol',
  '南非': 'South Africa',
  '印度': 'India',
  '印度尼西亚': 'Indonesia',
  '参数': 'Parameter',
  '双写对账': 'Dual-write reconciliation',
  '可选，访问此链接需输入密码': 'Optional — visitors must enter this password',
  '后端未返回该短链的完整地址，请刷新后重试': 'The server did not return the full short URL — refresh and try again',
  '哈萨克斯坦': 'Kazakhstan',
  '响应': 'Response',
  '回调 URL': 'Callback URL',
  '国家/地区': 'Country / Region',
  '土耳其': 'Türkiye',
  '地域分布': 'Geographic distribution',
  '埃及': 'Egypt',
  '墨西哥': 'Mexico',
  '备注': 'Note',
  '备注（可选）': 'Note (optional)',
  '复制失败': 'Copy failed',
  '复制失败，请手动选择复制': 'Copy failed — select and copy manually',
  '复制示例': 'Copy example',
  '奥地利': 'Austria',
  '密码已重置': 'Password reset',
  '导出': 'Export',
  '导出 CSV': 'Export CSV',
  '尚未检查': 'Not checked yet',
  '尝试': 'Attempts',
  '已设置访问密码': 'Password protected',
  '已送达': 'Delivered',
  '已验证': 'Verified',
  '巴基斯坦': 'Pakistan',
  '巴西': 'Brazil',
  '希腊': 'Greece',
  '平板': 'Tablet',
  '开始日期': 'Start date',
  '德国': 'Germany',
  '必填': 'Required',
  '恢复': 'Restore',
  '恢复此值': 'Restore this value',
  '恢复短链': 'Restore link',
  '意大利': 'Italy',
  '手动验证邮箱': 'Verify email manually',
  '批量删除失败': 'Bulk delete failed',
  '挪威': 'Norway',
  '捷克': 'Czechia',
  '描述': 'Description',
  '搜索引擎': 'Search engine',
  '搜索短码 / URL / 标题': 'Search code / URL / title',
  '新加坡': 'Singapore',
  '新增短链': 'New link',
  '新建 Webhook': 'New webhook',
  '新建用户': 'New user',
  '新建角色': 'New role',
  '新西兰': 'New Zealand',
  '日本': 'Japan',
  '是': 'Yes',
  '智利': 'Chile',
  '暂无 API 密钥，点击右上角创建': 'No API keys yet — create one from the top right',
  '暂无 Webhook，点击右上角创建': 'No webhooks yet — create one from the top right',
  '暂无地域数据': 'No geographic data yet',
  '暂无域名数据，点击右上角「添加域名」配置第一个域名': 'No domains yet — use “Add domain” to configure your first domain',
  '暂无审计日志': 'No audit logs yet',
  '暂无来源数据': 'No referrer data yet',
  '暂无注册用户': 'No registered members yet',
  '暂无用户数据': 'No users yet',
  '暂无短链数据，点击右上角「新建」创建第一条短链': 'No short links yet — click “New” to create the first one',
  '暂无角色数据': 'No roles yet',
  '暂无违规记录': 'No violation reports yet',
  '暂无配置变更记录': 'No config change history yet',
  '最近登录': 'Last sign-in',
  '未命名设置': 'Unnamed setting',
  '未回填处理结果': 'No handling result yet',
  '条件跳转规则': 'Conditional redirect rules',
  '来源类型': 'Referrer types',
  '沙特阿拉伯': 'Saudi Arabia',
  '澳大利亚': 'Australia',
  '目标 URL': 'Destination URL',
  '目标待观察': 'Target warning',
  '短码 uid': 'Short code (uid)',
  '短链健康巡检': 'Link health checks',
  '确认归档': 'Confirm archive',
  '确认轮换': 'Confirm rotation',
  '确认重置': 'Confirm reset',
  '社交媒体': 'Social media',
  '系统内置': 'Built-in',
  '系统内置角色不可删除': 'Built-in roles cannot be deleted',
  '结束日期': 'End date',
  '编辑 IP 白名单': 'Edit IP allow-list',
  '编辑域名': 'Edit domain',
  '编辑用户': 'Edit user',
  '补齐分区': 'Backfill partitions',
  '访问短链': 'Visit short link',
  '请求内容': 'Request body',
  '请求参数': 'Request parameters',
  '轮换失败': 'Rotation failed',
  '轮换签名密钥': 'Rotate signing secret',
  '运行正常': 'Healthy',
  '近 24 小时失败': 'Failed in last 24h',
  '近 30 天': 'Last 30 days',
  '邮件推送': 'Mail delivery',
  '邮箱验证': 'Email verification',
  '配置权限': 'Configure permissions',
  '重新投递': 'Redeliver',
  '重置两步验证': 'Reset 2FA',
  '重置密码失败': 'Failed to reset password',
  '重试失败': 'Retry failed',
  '错误': 'Error',
  '阿根廷': 'Argentina',
  '阿联酋': 'UAE',
  '韩国': 'South Korea',
  '项目': 'Item',
  '2FA 管理': '2FA management',
  'A/B 权重分流': 'A/B weighted split',
  'API 密钥卡片列表': 'API key cards',
  'API 密钥已吊销或过期': 'API key revoked or expired',
  'API 密钥（X-API-Key）': 'API key (X-API-Key)',
  'Bing 站长验证': 'Bing site verification',
  'Bitly 导出': 'Bitly export',
  'Docker 镜像部署': 'Docker image deployment',
  'Google 站长验证': 'Google site verification',
  'Goroutine 数': 'Goroutines',
  'ICP 备案号': 'ICP filing number',
  'IP 白名单': 'IP allow-list',
  'IP 白名单已更新': 'IP allow-list updated',
  'IP 白名单（可选）': 'IP allow-list (optional)',
  'Kutt 导出': 'Kutt export',
  'SEO 与分享': 'SEO & sharing',
  'SSL 加密': 'SSL encryption',
  'SSO 允许的邮箱域名': 'SSO allowed email domains',
  'SSO 按钮显示名': 'SSO button label',
  'SSO 自动建号默认角色': 'SSO default role for new accounts',
  'SSO 首次登录自动创建管理员': 'Auto-provision admin on first SSO login',
  'Shlink 导出': 'Shlink export',
  'TOTP 二维码': 'TOTP QR code',
  'Top 榜单加载失败': 'Failed to load top list',
  'URL 格式非法或包含违规内容': 'Invalid URL or contains restricted content',
  'Webhook 卡片列表': 'Webhook cards',
  'Webhook 已创建': 'Webhook created',
  'YOURLS 导出': 'YOURLS export',
  '上次运行': 'Last run',
  '不再提示': 'Don\'t show again',
  '不限设备': 'Any device',
  '不限语言（输入后回车，如 zh、en）': 'Any language (type and press Enter, e.g. zh, en)',
  '不限国家（两位代码，如 CN、US）': 'Any country (ISO code, e.g. CN, US)',
  '两步验证二维码': '2FA QR code',
  '两步验证未开启': '2FA is off',
  '中国 (CN)': 'China (CN)',
  '中国台湾 (TW)': 'Taiwan, China (TW)',
  '中国澳门 (MO)': 'Macao, China (MO)',
  '中国香港 (HK)': 'Hong Kong, China (HK)',
  '中心 Logo（可选）': 'Center logo (optional)',
  '中文 (zh)': 'Chinese (zh)',
  '今日调用': 'Today\'s calls',
  '从未运行': 'Never run',
  '任务执行失败': 'Task failed',
  '会员与接口': 'Members & API',
  '会员接口请求上限': 'Member API request limit',
  '会员接口限流窗口': 'Member API rate window',
  '会员接口限流统计窗口的长度（秒）': 'Member API rate limit window length (seconds)',
  '会员短链数量上限': 'Member link quota',
  '你没有访问该页面的权限': 'You do not have permission to view this page',
  '使用 SSL 加密连接': 'Use SSL',
  '例如 abc123': 'e.g. abc123',
  '例如：周报 / 双十二活动': 'e.g. Weekly / Campaign',
  '保存处理结果': 'Save handling result',
  '保存处理结果失败': 'Failed to save handling result',
  '保存更改': 'Save changes',
  '保存权限': 'Save permissions',
  '保存权限失败': 'Failed to save permissions',
  '保存筛选': 'Save filter',
  '保存规则': 'Save rules',
  '保存规则失败': 'Failed to save rules',
  '保存配置失败': 'Failed to save settings',
  '保留现有密码': 'Keep existing password',
  '修改时间': 'Updated at',
  '修改配置': 'Edit settings',
  '健康巡检执行失败': 'Health check failed',
  '允许自定义短码': 'Allow custom short codes',
  '全部下线': 'Sign out all',
  '全部删除': 'Delete all',
  '全部强制下线确认': 'Confirm sign out all',
  '全部权限': 'All permissions',
  '公安备案号': 'Public security filing number',
  '公开接口使用 API 密钥鉴权，通过请求头传递：': 'Public API uses API-key auth via request headers:',
  '关闭后，所有自定义短码的请求都会被拒绝': 'When disabled, all custom short-code requests are rejected',
  '写入目标 URL': 'Apply to destination URL',
  '分区维护': 'Partition maintenance',
  '分配权限': 'Assign permissions',
  '分配角色': 'Assign roles',
  '切换主题': 'Toggle theme',
  '创建 API 密钥': 'Create API key',
  '创建密钥失败': 'Failed to create key',
  '创建第一条短链': 'Create your first short link',
  '创建缺失的月度日志分区（幂等）': 'Create missing monthly log partitions (idempotent)',
  '初始密码': 'Initial password',
  '删除 Webhook': 'Delete webhook',
  '删除 Webhook 确认': 'Confirm webhook deletion',
  '删除会员': 'Delete member',
  '删除分流目标': 'Remove A/B target',
  '删除参数条件': 'Remove query condition',
  '删除域名确认': 'Confirm domain deletion',
  '删除成功': 'Deleted',
  '删除注册用户': 'Delete member',
  '删除注册用户确认': 'Confirm member deletion',
  '保存筛选 / 报表': 'Save filter / report',
  '快速上手': 'Getting started',
  '按下面几步完成初始化配置，让短链服务更安全、更顺手': 'Complete these steps to finish setup and make the service safer and smoother',
  '在短链管理生成短链，复制链接或下载二维码即可分享': 'Generate a link in Short Links, then copy it or download its QR code',
  '去创建': 'Create',
  '绑定自定义域名': 'Bind a custom domain',
  '使用自己的品牌域名提升信任度（支持 CNAME 校验与批量检测）': 'Use your own brand domain (CNAME verification and batch checks supported)',
  '配置域名': 'Configure domain',
  '开启管理员两步验证': 'Enable admin two-step verification',
  '右上角账号菜单 → 两步验证，绑定动态口令保护账号安全': 'Account menu (top right) → Two-step verification to bind a TOTP secret',
  '查看入口': 'Open menu',
  '配置邮件与通知': 'Configure email & notifications',
  '在系统配置填写 SMTP，启用注册验证、密码找回与告警通知': 'Fill in SMTP under System settings to enable verification, password reset and alerts',
  '去配置': 'Configure',
  '接入 API / SDK / CLI': 'Integrate API / SDK / CLI',
  '创建 API 密钥，通过开放 API、Python / Go SDK 或命令行批量管理短链': 'Create an API key and manage links via the public API, Python/Go SDK or CLI',
  '展示样例与校验规则，可选择是否向爬虫返回自定义预览页': 'Show preview metadata to crawlers',
  '查询参数透传': 'Forward query parameters',
  '开启后，访客访问短链时携带的 ? 参数会合并到跳转目标（目标已有同名参数时保留目标值）': 'When enabled, the visitor\'s query string is merged into the destination (existing destination params win)',
  '链接预览（Open Graph，可选）': 'Link preview (Open Graph, optional)',
  '预览标题，如：春季新品发布会（≤120 字）': 'Preview title (≤120 chars)',
  '预览描述（≤255 字）': 'Preview description (≤255 chars)',
  '预览图片地址 https://…（≤2048 字符）': 'Preview image URL https://… (≤2048 chars)',
  '配置后，聊天软件 / 搜索引擎的链接预览爬虫会抓取这些 Open Graph 信息；普通访客仍直接 302 跳转': 'Chat apps and search crawlers read these Open Graph tags; regular visitors still get a 302 redirect',
  '+ 添加 UTM 参数（来源 / 渠道 / 活动）': '+ Add UTM parameters (source / medium / campaign)',
  '收起 UTM 参数': 'Hide UTM parameters',
  '开始使用后台前，请先阅读并同意': 'Before using the console',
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

// ---- Runtime DOM translation (v1.19) ----
// The console has 17+ views; the shell/login/dashboard/workspaces use t() directly
// while the remaining views render hard-coded Simplified Chinese. For en-US we
// translate their text nodes and common attributes at the DOM level with the same
// EN dictionary, skipping code/pre/script/style/textarea and [data-no-i18n].
// zh-CN stays zero-cost; new strings only need a dictionary entry. Views can opt
// out per node with data-no-i18n or rely on t() for reactive switches.
const SKIP_SELECTOR = 'script, style, noscript, code, pre, textarea, [data-no-i18n], [contenteditable="true"]'
const TRANSLATE_ATTRS = ['placeholder', 'title', 'aria-label', 'alt'] as const

function lookupTranslation(raw: string): string | null {
  if (!raw) return null
  const trimmed = raw.trim()
  if (!trimmed) return null
  const hit = EN[trimmed]
  if (!hit) return null
  const start = raw.indexOf(trimmed)
  return raw.slice(0, start) + hit + raw.slice(start + trimmed.length)
}

export function translateDomNode(node: Node): void {
  if (locale.value !== 'en-US' || typeof document === 'undefined') return
  if (node.nodeType === Node.TEXT_NODE) {
    const parent = node.parentNode as Element | null
    if (parent && parent.nodeType === Node.ELEMENT_NODE && parent.matches(SKIP_SELECTOR)) return
    const text = node.nodeValue || ''
    const translated = lookupTranslation(text)
    if (translated && translated !== text) node.nodeValue = translated
    return
  }
  if (node.nodeType !== Node.ELEMENT_NODE) return
  const el = node as Element
  if (el.matches(SKIP_SELECTOR)) return
  for (const attr of TRANSLATE_ATTRS) {
    const value = el.getAttribute(attr)
    if (value) {
      const translated = lookupTranslation(value)
      if (translated && translated !== value) el.setAttribute(attr, translated)
    }
  }
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT)
  let current: Node | null
  while ((current = walker.nextNode())) {
    const parent = current.parentNode as Element | null
    if (parent && parent.nodeType === Node.ELEMENT_NODE && parent.matches(SKIP_SELECTOR)) continue
    const text = current.nodeValue || ''
    const translated = lookupTranslation(text)
    if (translated && translated !== text) current.nodeValue = translated
  }
}

let domObserver: MutationObserver | null = null
let pendingDomNodes = new Set<Node>()
let domFlushScheduled = false

function flushDomTranslations(): void {
  domFlushScheduled = false
  const nodes = pendingDomNodes
  pendingDomNodes = new Set()
  nodes.forEach((n) => {
    if (n.isConnected) translateDomNode(n)
  })
}

export function installDomTranslator(): void {
  if (locale.value !== 'en-US' || typeof document === 'undefined' || !document.body) return
  translateDomNode(document.body)
  if (domObserver) return
  domObserver = new MutationObserver((mutations) => {
    for (const m of mutations) {
      if (m.type === 'characterData') pendingDomNodes.add(m.target)
      else if (m.type === 'childList') m.addedNodes.forEach((n) => pendingDomNodes.add(n))
    }
    if (!pendingDomNodes.size) return
    if (!domFlushScheduled) {
      domFlushScheduled = true
      queueMicrotask(flushDomTranslations)
    }
  })
  domObserver.observe(document.body, { childList: true, subtree: true, characterData: true })
}

export function stopDomTranslator(): void {
  domObserver?.disconnect()
  domObserver = null
  pendingDomNodes = new Set()
  domFlushScheduled = false
}
