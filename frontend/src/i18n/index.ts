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
  总览: 'Overview',
  短链业务: 'Short Links',
  用户与权限: 'Users & Access',
  内容与安全: 'Content & Safety',
  系统运维: 'Operations',
  开放能力: 'Integrations',
  仪表盘: 'Dashboard',
  短链管理: 'Short Links',
  域名管理: 'Domains',
  统计分析: 'Analytics',
  用户管理: 'Users',
  注册用户: 'Members',
  角色管理: 'Roles',
  违规审核: 'Review queue',
  系统监控: 'Monitoring',
  系统配置: 'Settings',
  审计日志: 'Audit Logs',
  'API 密钥': 'API Keys',
  'API 文档': 'API Docs',
  'Webhook 推送': 'Webhooks',
  工作区: 'Workspaces',
  管理工作区: 'Manage workspaces',
  首页: 'Home',
  跳到主内容: 'Skip to main content',
  切换侧栏: 'Toggle sidebar',
  展开菜单: 'Expand menu',
  收起菜单: 'Collapse menu',
  '搜索功能 / 数据 ⌘K': 'Search pages / data ⌘K',
  '搜索功能 / 数据': 'Search pages / data',
  搜索功能与业务数据: 'Search pages and business data',
  '正在搜索业务数据…': 'Searching business data…',
  没有匹配的业务数据: 'No matching business data',
  没有匹配的功能: 'No matching pages',
  功能页面: 'Pages',
  快速导航: 'Quick navigation',
  通知中心: 'Notifications',
  暂无待办通知: 'No notifications',
  全部已读: 'Mark all read',
  '当前账号：{name}': 'Signed in as {name}',
  登录设备: 'Signed-in devices',
  两步验证: 'Two-factor auth',
  退出登录: 'Sign out',
  '确定要退出登录吗？': 'Sign out of the admin console?',
  提示: 'Confirm',
  取消: 'Cancel',
  已退出登录: 'Signed out',
  切换到浅色: 'Switch to light theme',
  切换到深色: 'Switch to dark theme',
  切换语言: 'Switch language',
  服务运行中: 'Service running',
  管理后台: 'Admin Console',
  'DWZ 短网址': 'DWZ ShortURL',
  超级管理员: 'Super admin',
  管理员: 'Admin',
  运营: 'Operator',
  只读: 'Viewer',
  // Session / TOTP dialogs
  '共 {n} 台活跃设备。退出后该设备上的登录状态立即失效。':
    '{n} active device(s). Signing a device out revokes its session immediately.',
  刷新: 'Refresh',
  退出其他设备: 'Sign out other devices',
  当前设备: 'This device',
  暂无登录设备: 'No signed-in devices',
  关闭: 'Close',
  退出: 'Sign out',
  '已退出 {n} 台其他设备': 'Signed out {n} other device(s)',
  没有其他登录设备需要退出: 'No other devices to sign out',
  '当前账号已开启两步验证（TOTP）。': 'Two-factor authentication (TOTP) is enabled for this account.',
  '登录时需要输入 6 位动态验证码；开启「强制管理员两步验证」或「高风险操作二次验证」后，关闭入口会被锁定。':
    'Signing in requires a 6-digit code. While the mandatory 2FA or high-risk step-up policy is enabled, disabling is locked.',
  '如需关闭，请输入身份验证器当前显示的 6 位动态验证码：':
    'To disable it, enter the current 6-digit code from your authenticator:',
  '6 位动态验证码': '6-digit code',
  关闭两步验证: 'Disable two-factor auth',
  '1. 使用身份验证器 App（Google Authenticator 等）扫描二维码，或手动输入密钥：':
    '1. Scan the QR code with an authenticator app (Google Authenticator, etc.) or enter the secret manually:',
  '2. 输入 App 显示的 6 位动态验证码完成绑定：': '2. Enter the 6-digit code shown in the app to finish:',
  确认并开启: 'Confirm & enable',
  '请输入身份验证器显示的 6 位数字验证码': 'Enter the 6-digit code from your authenticator app',
  两步验证已开启: 'Two-factor authentication enabled',
  请输入当前动态验证码后再关闭: 'Enter the current 6-digit code to disable',
  '关闭后登录只需密码，目标设备上的敏感操作也不再要求动态码二次确认。确定关闭吗？':
    'After disabling, sign-in only needs the password and sensitive actions no longer ask for a code. Disable anyway?',
  两步验证已关闭: 'Two-factor authentication disabled',
  // Login page
  '让每一条短链都清晰可控。': 'Every short link, clear and under control.',
  '创建短链、查看访问趋势、管理域名与权限，日常运营所需的操作都集中在一个工作台里。':
    'Create links, track traffic, manage domains and roles — daily operations in one console.',
  '短链创建、分组与批量管理': 'Create, group and bulk-manage short links',
  '点击趋势、来源与地域统计': 'Click trends, referrers and geo stats',
  '角色权限、操作审计与安全防护': 'Role-based access, audit trail and security',
  '简单、稳健、专注于短网址管理': 'Simple, reliable, focused on short links',
  'DWZ 短网址 · 管理后台': 'DWZ ShortURL · Admin Console',
  登录管理后台: 'Sign in to Admin Console',
  请输入管理员账号和密码: 'Enter your administrator username and password',
  用户名: 'Username',
  密码: 'Password',
  登录: 'Sign in',
  '仅限授权管理员访问 · 所有操作都会被审计记录': 'Authorized administrators only · All actions are audited',
  请输入用户名: 'Please enter your username',
  '用户名长度为 2 - 32 个字符': 'Username must be 2–32 characters',
  请输入密码: 'Please enter your password',
  '密码长度至少 6 位': 'Password must be at least 6 characters',
  '请输入 6 位验证码': 'Please enter the 6-digit code',
  '验证码为 6 位数字': 'The code must be 6 digits',
  '登录成功，欢迎回来': 'Signed in successfully',
  或: 'or',
  '使用 {name} 登录': 'Sign in with {name}',
  '该账号已开启两步验证，请输入验证码': 'Two-factor authentication is enabled. Enter your code.',
  '登录失败，请检查用户名或密码': 'Sign-in failed. Check your username and password.',
  // Dashboard
  刷新数据: 'Refresh data',
  短链总数: 'Total links',
  今日新增: 'New today',
  今日点击: 'Clicks today',
  活跃率: 'Active rate',
  待办工作台: 'Action items',
  需要关注和处理的异常与待办: 'Issues and items that need attention',
  全部正常: 'All clear',
  '{n} 项待处理': '{n} pending',
  暂无待处理事项: 'Nothing pending',
  待办数据加载失败: 'Failed to load action items',
  '近 7 日点击趋势': '7-day click trend',
  '最近 7 天每日点击量': 'Daily clicks over the last 7 days',
  点击量: 'Clicks',
  暂无趋势数据: 'No trend data yet',
  概览数据加载失败: 'Failed to load overview',
  趋势数据加载失败: 'Failed to load trend',
  // Workspaces
  所有者: 'Owner',
  成员: 'Member',
  '已切换到工作区「{name}」，正在刷新页面…': 'Switched to workspace “{name}”, reloading…',
  请填写工作区名称: 'Please enter a workspace name',
  工作区已更新: 'Workspace updated',
  工作区已创建: 'Workspace created',
  保存工作区失败: 'Failed to save workspace',
  '确定删除工作区「{name}」吗？该工作区停用后，其中的短链、域名、API 密钥、Webhook 与审计日志将无法再通过控制台访问（数据仍保留在数据库）。':
    'Delete workspace “{name}”? Its short links, domains, API keys, webhooks and audit logs will no longer be accessible from the console (data remains in the database).',
  删除工作区: 'Delete workspace',
  工作区已删除: 'Workspace deleted',
  删除工作区失败: 'Failed to delete workspace',
  加载工作区成员失败: 'Failed to load workspace members',
  请输入管理员的用户名或邮箱: 'Enter an administrator username or email',
  成员已添加: 'Member added',
  添加成员失败: 'Failed to add member',
  成员角色已更新: 'Member role updated',
  更新角色失败: 'Failed to update role',
  '确定将「{name}」移出工作区「{ws}」吗？移出后该管理员将无法再访问此工作区的数据。':
    'Remove “{name}” from workspace “{ws}”? They will lose access to its data.',
  移除成员: 'Remove member',
  成员已移除: 'Member removed',
  移除成员失败: 'Failed to remove member',
  '按团队或业务隔离短链、域名、API 密钥与 Webhook；切换工作区后，列表与统计只展示该工作区内的数据。':
    'Isolate short links, domains, API keys and webhooks per team or brand. Lists and stats only show data in the active workspace.',
  新建工作区: 'New workspace',
  当前工作区: 'Active workspace',
  '{n} 位成员': '{n} member(s)',
  '创建于 {date}': 'Created {date}',
  暂无说明: 'No description',
  切换到此工作区: 'Switch to this workspace',
  正在使用: 'In use',
  编辑: 'Edit',
  删除: 'Delete',
  暂无可访问的工作区: 'No workspaces available',
  编辑工作区: 'Edit workspace',
  工作区名称: 'Workspace name',
  '例如：市场部 / 品牌 A': 'e.g. Marketing / Brand A',
  '说明（可选）': 'Description (optional)',
  用于说明该工作区的用途或归属团队: 'Explain what this workspace is for or which team owns it',
  保存修改: 'Save changes',
  创建工作区: 'Create workspace',
  '工作区成员 · {name}': 'Workspace members · {name}',
  管理员用户名或邮箱: 'Admin username or email',
  添加成员: 'Add member',
  成员角色: 'Member role',
  移除: 'Remove',
  暂无成员: 'No members',
  // Todo items (fallback labels from the API)
  域名证书: 'Domain certificates',
  'Webhook 投递失败': 'Webhook deliveries',
  'Webhook 投递队列失败': 'Webhook queue failures',
  待验证会员: 'Unverified members',
  已过期短链: 'Expired links',
  失效短链: 'Broken links',
  邮件投递失败: 'Mail delivery failures',
  条链接等待人工复核: 'links waiting for manual review',
  '个域名证书已过期或 30 天内到期': 'domain certificates expired or expiring within 30 days',
  '条投递在近 24 小时内失败': 'deliveries failed in the last 24 hours',
  '个 Webhook 投递任务重试耗尽，可在「Webhook 推送 → 投递队列」手动重试':
    'webhook jobs exhausted retries — retry them in Webhooks → Delivery queue',
  位注册用户尚未验证邮箱: 'members have not verified their email',
  '条短链已过有效期，可清理或续期': 'links are past expiry and can be cleaned up or renewed',
  '条启用中的短链目标地址巡检异常（已连续失败），请复核后决定停用或修复':
    'active links failed repeated destination checks — review and disable or fix',
  '封邮件近 24 小时重试耗尽，请检查「系统监控 → 邮件投递」与 SMTP 配置':
    'emails exhausted retries in the last 24 hours — check Monitoring → Mail deliveries and SMTP settings',
  // ---- Expanded console coverage (v1.19): tables, forms, dialogs, statuses ----
  未知: 'Unknown',
  禁用: 'Disable',
  删除失败: 'Delete failed',
  复制: 'Copy',
  查询: 'Search',
  次数: 'Count',
  事件: 'Event',
  操作失败: 'Operation failed',
  未知设备: 'Unknown device',
  重置密码: 'Reset password',
  删除短链: 'Delete link',
  '1 年': '1 year',
  从未登录: 'Never signed in',
  创建密钥: 'Create key',
  已归档: 'Archived',
  强制下线: 'Force sign-out',
  批量删除: 'Bulk delete',
  投递中: 'Delivering',
  永久有效: 'Never expires',
  类型: 'Type',
  重置: 'Reset',
  优先级: 'Priority',
  保存失败: 'Save failed',
  全部强制下线: 'Sign out all devices',
  其他设置: 'Other settings',
  创建时间: 'Created at',
  删除用户: 'Delete user',
  删除角色: 'Delete role',
  加载中: 'Loading',
  加载登录设备失败: 'Failed to load devices',
  吊销: 'Revoke',
  吊销密钥: 'Revoke key',
  否: 'No',
  回填处理结果: 'Save handling result',
  复制短链: 'Copy short link',
  '密码至少 6 位': 'Password must be at least 6 characters',
  待审核: 'Pending review',
  待投递: 'Pending',
  按状态筛选: 'Filter by status',
  无响应: 'No response',
  无记录: 'No records',
  时间: 'Time',
  暂无数据: 'No data',
  未巡检: 'Not checked',
  未设置: 'Not set',
  标记已审: 'Mark reviewed',
  永久: 'Forever',
  '测试 Ping': 'Test ping',
  添加域名: 'Add domain',
  目标失效: 'Target broken',
  目标正常: 'Target healthy',
  直接访问: 'Direct',
  编辑短链: 'Edit link',
  轮换密钥: 'Rotate key',
  邮箱已验证: 'Email verified',
  '1 天': '1 day',
  '180 天': '180 days',
  '90 天': '90 days',
  'Logo 读取失败': 'Failed to read logo',
  'URL 格式不正确': 'Invalid URL format',
  不修改: 'Keep unchanged',
  不可用: 'Unavailable',
  不限制: 'Unlimited',
  中国: 'China',
  中国台湾: 'Taiwan, China',
  中国澳门: 'Macao, China',
  中国香港: 'Hong Kong, China',
  丹麦: 'Denmark',
  举报: 'Report',
  乌克兰: 'Ukraine',
  从未使用: 'Never used',
  以色列: 'Israel',
  便于识别的备注名: 'Optional note to recognise this link',
  俄罗斯: 'Russia',
  修改前: 'Before',
  修改后: 'After',
  关闭失败: 'Failed to close',
  创建失败: 'Create failed',
  创建用户: 'Create user',
  创建角色: 'Create role',
  删除域名: 'Delete domain',
  前景色与背景色不能相同: 'Foreground and background colors must differ',
  加拿大: 'Canada',
  '加载中…': 'Loading…',
  协议: 'Protocol',
  南非: 'South Africa',
  印度: 'India',
  印度尼西亚: 'Indonesia',
  参数: 'Parameter',
  双写对账: 'Dual-write reconciliation',
  '可选，访问此链接需输入密码': 'Optional — visitors must enter this password',
  '后端未返回该短链的完整地址，请刷新后重试': 'The server did not return the full short URL — refresh and try again',
  哈萨克斯坦: 'Kazakhstan',
  响应: 'Response',
  '回调 URL': 'Callback URL',
  '国家/地区': 'Country / Region',
  土耳其: 'Türkiye',
  地域分布: 'Geographic distribution',
  埃及: 'Egypt',
  墨西哥: 'Mexico',
  备注: 'Note',
  '备注（可选）': 'Note (optional)',
  复制失败: 'Copy failed',
  '复制失败，请手动选择复制': 'Copy failed — select and copy manually',
  复制示例: 'Copy example',
  奥地利: 'Austria',
  密码已重置: 'Password reset',
  导出: 'Export',
  '导出 CSV': 'Export CSV',
  尚未检查: 'Not checked yet',
  尝试: 'Attempts',
  已设置访问密码: 'Password protected',
  已送达: 'Delivered',
  已验证: 'Verified',
  巴基斯坦: 'Pakistan',
  巴西: 'Brazil',
  希腊: 'Greece',
  平板: 'Tablet',
  开始日期: 'Start date',
  德国: 'Germany',
  必填: 'Required',
  恢复: 'Restore',
  恢复此值: 'Restore this value',
  恢复短链: 'Restore link',
  意大利: 'Italy',
  手动验证邮箱: 'Verify email manually',
  批量删除失败: 'Bulk delete failed',
  挪威: 'Norway',
  捷克: 'Czechia',
  描述: 'Description',
  搜索引擎: 'Search engine',
  '搜索短码 / URL / 标题': 'Search code / URL / title',
  新加坡: 'Singapore',
  新增短链: 'New link',
  '新建 Webhook': 'New webhook',
  新建用户: 'New user',
  新建角色: 'New role',
  新西兰: 'New Zealand',
  日本: 'Japan',
  是: 'Yes',
  智利: 'Chile',
  '暂无 API 密钥，点击右上角创建': 'No API keys yet — create one from the top right',
  '暂无 Webhook，点击右上角创建': 'No webhooks yet — create one from the top right',
  暂无地域数据: 'No geographic data yet',
  '暂无域名数据，点击右上角「添加域名」配置第一个域名':
    'No domains yet — use “Add domain” to configure your first domain',
  暂无审计日志: 'No audit logs yet',
  暂无来源数据: 'No referrer data yet',
  暂无注册用户: 'No registered members yet',
  暂无用户数据: 'No users yet',
  '暂无短链数据，点击右上角「新建」创建第一条短链': 'No short links yet — click “New” to create the first one',
  暂无角色数据: 'No roles yet',
  暂无违规记录: 'No violation reports yet',
  暂无配置变更记录: 'No config change history yet',
  最近登录: 'Last sign-in',
  未命名设置: 'Unnamed setting',
  未回填处理结果: 'No handling result yet',
  条件跳转规则: 'Conditional redirect rules',
  来源类型: 'Referrer types',
  沙特阿拉伯: 'Saudi Arabia',
  澳大利亚: 'Australia',
  '目标 URL': 'Destination URL',
  目标待观察: 'Target warning',
  '短码 uid': 'Short code (uid)',
  短链健康巡检: 'Link health checks',
  确认归档: 'Confirm archive',
  确认轮换: 'Confirm rotation',
  确认重置: 'Confirm reset',
  社交媒体: 'Social media',
  系统内置: 'Built-in',
  系统内置角色不可删除: 'Built-in roles cannot be deleted',
  结束日期: 'End date',
  '编辑 IP 白名单': 'Edit IP allow-list',
  编辑域名: 'Edit domain',
  编辑用户: 'Edit user',
  补齐分区: 'Backfill partitions',
  访问短链: 'Visit short link',
  请求内容: 'Request body',
  请求参数: 'Request parameters',
  轮换失败: 'Rotation failed',
  轮换签名密钥: 'Rotate signing secret',
  运行正常: 'Healthy',
  '近 24 小时失败': 'Failed in last 24h',
  '近 30 天': 'Last 30 days',
  邮件推送: 'Mail delivery',
  邮箱验证: 'Email verification',
  配置权限: 'Configure permissions',
  重新投递: 'Redeliver',
  重置两步验证: 'Reset 2FA',
  重置密码失败: 'Failed to reset password',
  重试失败: 'Retry failed',
  错误: 'Error',
  阿根廷: 'Argentina',
  阿联酋: 'UAE',
  韩国: 'South Korea',
  项目: 'Item',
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
  上次运行: 'Last run',
  不再提示: "Don't show again",
  不限设备: 'Any device',
  '不限语言（输入后回车，如 zh、en）': 'Any language (type and press Enter, e.g. zh, en)',
  '不限国家（两位代码，如 CN、US）': 'Any country (ISO code, e.g. CN, US)',
  两步验证二维码: '2FA QR code',
  两步验证未开启: '2FA is off',
  '中国 (CN)': 'China (CN)',
  '中国台湾 (TW)': 'Taiwan, China (TW)',
  '中国澳门 (MO)': 'Macao, China (MO)',
  '中国香港 (HK)': 'Hong Kong, China (HK)',
  '中心 Logo（可选）': 'Center logo (optional)',
  '中文 (zh)': 'Chinese (zh)',
  今日调用: "Today's calls",
  从未运行: 'Never run',
  任务执行失败: 'Task failed',
  会员与接口: 'Members & API',
  会员接口请求上限: 'Member API request limit',
  会员接口限流窗口: 'Member API rate window',
  '会员接口限流统计窗口的长度（秒）': 'Member API rate limit window length (seconds)',
  会员短链数量上限: 'Member link quota',
  你没有访问该页面的权限: 'You do not have permission to view this page',
  '使用 SSL 加密连接': 'Use SSL',
  '例如 abc123': 'e.g. abc123',
  '例如：周报 / 双十二活动': 'e.g. Weekly / Campaign',
  保存处理结果: 'Save handling result',
  保存处理结果失败: 'Failed to save handling result',
  保存更改: 'Save changes',
  保存权限: 'Save permissions',
  保存权限失败: 'Failed to save permissions',
  保存筛选: 'Save filter',
  保存规则: 'Save rules',
  保存规则失败: 'Failed to save rules',
  保存配置失败: 'Failed to save settings',
  保留现有密码: 'Keep existing password',
  修改时间: 'Updated at',
  修改配置: 'Edit settings',
  健康巡检执行失败: 'Health check failed',
  允许自定义短码: 'Allow custom short codes',
  全部下线: 'Sign out all',
  全部删除: 'Delete all',
  全部强制下线确认: 'Confirm sign out all',
  全部权限: 'All permissions',
  公安备案号: 'Public security filing number',
  '公开接口使用 API 密钥鉴权，通过请求头传递：': 'Public API uses API-key auth via request headers:',
  '关闭后，所有自定义短码的请求都会被拒绝': 'When disabled, all custom short-code requests are rejected',
  '写入目标 URL': 'Apply to destination URL',
  分区维护: 'Partition maintenance',
  分配权限: 'Assign permissions',
  分配角色: 'Assign roles',
  切换主题: 'Toggle theme',
  '创建 API 密钥': 'Create API key',
  创建密钥失败: 'Failed to create key',
  创建第一条短链: 'Create your first short link',
  '创建缺失的月度日志分区（幂等）': 'Create missing monthly log partitions (idempotent)',
  初始密码: 'Initial password',
  '删除 Webhook': 'Delete webhook',
  '删除 Webhook 确认': 'Confirm webhook deletion',
  删除会员: 'Delete member',
  删除分流目标: 'Remove A/B target',
  删除参数条件: 'Remove query condition',
  删除域名确认: 'Confirm domain deletion',
  删除成功: 'Deleted',
  删除注册用户: 'Delete member',
  删除注册用户确认: 'Confirm member deletion',
  '保存筛选 / 报表': 'Save filter / report',
  快速上手: 'Getting started',
  '按下面几步完成初始化配置，让短链服务更安全、更顺手':
    'Complete these steps to finish setup and make the service safer and smoother',
  '在短链管理生成短链，复制链接或下载二维码即可分享':
    'Generate a link in Short Links, then copy it or download its QR code',
  去创建: 'Create',
  绑定自定义域名: 'Bind a custom domain',
  '使用自己的品牌域名提升信任度（支持 CNAME 校验与批量检测）':
    'Use your own brand domain (CNAME verification and batch checks supported)',
  配置域名: 'Configure domain',
  开启管理员两步验证: 'Enable admin two-step verification',
  '右上角账号菜单 → 两步验证，绑定动态口令保护账号安全':
    'Account menu (top right) → Two-step verification to bind a TOTP secret',
  查看入口: 'Open menu',
  配置邮件与通知: 'Configure email & notifications',
  '在系统配置填写 SMTP，启用注册验证、密码找回与告警通知':
    'Fill in SMTP under System settings to enable verification, password reset and alerts',
  去配置: 'Configure',
  '接入 API / SDK / CLI': 'Integrate API / SDK / CLI',
  '创建 API 密钥，通过开放 API、Python / Go SDK 或命令行批量管理短链':
    'Create an API key and manage links via the public API, Python/Go SDK or CLI',
  '展示样例与校验规则，可选择是否向爬虫返回自定义预览页': 'Show preview metadata to crawlers',
  查询参数透传: 'Forward query parameters',
  '开启后，访客访问短链时携带的 ? 参数会合并到跳转目标（目标已有同名参数时保留目标值）':
    "When enabled, the visitor's query string is merged into the destination (existing destination params win)",
  '链接预览（Open Graph，可选）': 'Link preview (Open Graph, optional)',
  '预览标题，如：春季新品发布会（≤120 字）': 'Preview title (≤120 chars)',
  '预览描述（≤255 字）': 'Preview description (≤255 chars)',
  '预览图片地址 https://…（≤2048 字符）': 'Preview image URL https://… (≤2048 chars)',
  '配置后，聊天软件 / 搜索引擎的链接预览爬虫会抓取这些 Open Graph 信息；普通访客仍直接 302 跳转':
    'Chat apps and search crawlers read these Open Graph tags; regular visitors still get a 302 redirect',
  '+ 添加 UTM 参数（来源 / 渠道 / 活动）': '+ Add UTM parameters (source / medium / campaign)',
  '收起 UTM 参数': 'Hide UTM parameters',
  '开始使用后台前，请先阅读并同意': 'Before using the console',
  卡片加载中: 'Loading card',
  '+ 添加分流目标': '+ Add A/B target',
  '+ 添加参数条件': '+ Add query condition',
  '不限 IP（如 1.2.3.4 或 10.0.0.0/8）': 'Any IP (e.g. 1.2.3.4 or 10.0.0.0/8)',
  匹配值: 'Match value',
  '匹配条件（全部满足才命中；留空表示不限制）': 'Match conditions (all must hold; leave blank for no restriction)',
  '参数名，如 utm_source': 'Parameter name, e.g. utm_source',
  '同一访客同一短链会稳定命中同一目标（按访客 IP 计算）':
    'The same visitor and link always hit the same target (based on visitor IP)',
  命中后动作: 'Action when matched',
  '国家 / 地区': 'Country / Region',
  '按优先级数字从小到大依次匹配（数字越小越先）；每条规则的多个条件需同时满足（AND）， 未配置任何条件的规则会匹配所有访客。全部未命中时跳转默认长链。':
    'Rules are evaluated by ascending priority (lower number first); all conditions of a rule must match (AND), and a rule with no conditions matches every visitor. When nothing matches, the default link is used.',
  未设置查询参数条件: 'No query conditions',
  权重: 'Weight',
  查询参数: 'Query parameters',
  添加规则: 'Add rule',
  '规则名称（可选，如：移动端 / 微信渠道）': 'Rule name (optional, e.g. Mobile / WeChat)',
  设备: 'Device',
  '访客 IP / 网段': 'Visitor IP / CIDR',
  语言: 'Language',
  跳转到指定地址: 'Redirect to a specific URL',
  总点击: 'Total clicks',
  暂无来源类型数据: 'No referrer-type data yet',
  暂无浏览器数据: 'No browser data yet',
  暂无设备数据: 'No device data yet',
  '来源 Top 10': 'Top 10 referrers',
  浏览器分布: 'Browsers',
  短链统计: 'Link statistics',
  设备分布: 'Devices',
  '近 7 天暂无点击': 'No clicks in the last 7 days',
  '近 7 天趋势': '7-day trend',
  'Logo 仅在本机读取，不会上传到第三方；服务端不接受远程 Logo 地址。':
    'The logo is read locally and never uploaded to a third party; the server does not accept remote logo URLs.',
  'Logo 会遮挡部分模块，建议将纠错级别设为 H，导出后请先扫码验证。':
    'A logo covers part of the code — set error correction to H and scan-test after exporting.',
  前景色: 'Foreground',
  '导出 ZIP': 'Export ZIP',
  将导出: 'Exporting',
  尺寸: 'Size',
  批量导出二维码: 'Export QR codes',
  纠错级别: 'Error correction',
  背景色: 'Background',
  '边距（模块）': 'Margin (modules)',
  选择图片: 'Choose image',
  表格加载中: 'Loading table',
  后台主导航: 'Admin navigation',
  'X-API-Key: dwz_xxxxxxxx... # 推荐 Authorization: Bearer dwz_xxx # 兼容':
    'X-API-Key: dwz_xxxxxxxx... # recommended; Authorization: Bearer dwz_xxx # compatible',
  '为失败原因，逐条对应。': 'lists the failure reasons row by row.',
  '为成功项，': 'lists successful items,',
  '例如 abc123 / 42': 'e.g. abc123 / 42',
  创建短链: 'Create link',
  发送请求: 'Send request',
  响应中: 'In the response,',
  '在「API 密钥」页创建密钥，复制一次性明文（仅显示一次）':
    'Create a key on the API Keys page and copy the one-time plaintext (shown once)',
  '在线调试（Try it）': 'Try it',
  复制批量示例: 'Copy batch example',
  '密钥在「API 密钥」页创建。密钥明文仅创建时展示一次，请妥善保管。':
    'Create keys on the API Keys page. The plaintext key is shown only once at creation — store it safely.',
  快速开始: 'Quick start',
  '接口：创建短链': 'Endpoint: create link',
  '接口：批量创建短链': 'Endpoint: batch create links',
  '查询参数（可选，k=v&k2=v2）': 'Query (optional, k=v&k2=v2)',
  端点: 'Endpoint',
  认证方式: 'Authentication',
  '请求体（JSON）': 'Request body (JSON)',
  请求头携带密钥: 'Send the key in request headers',
  请求时在: 'In requests, add',
  调用: 'call',
  '选择公开 API v1 端点，填写 API 密钥后可直接在当前站点发起真实请求并查看响应（密钥仅保存在本机浏览器，不会上传到服务器）。':
    'Choose a public API v1 endpoint, enter an API key, then send a real request from this site and inspect the response (the key stays in this browser and is never uploaded).',
  '通过 API 密钥调用公开接口，程序化创建短链': 'Call the public API with an API key to create links programmatically',
  '· 限流': '· Rate limit',
  复制并关闭前请确认已保存: 'Confirm you have saved the key before closing',
  '如 203.0.113.10, 10.0.0.0/24；留空不限制': 'e.g. 203.0.113.10, 10.0.0.0/24; blank = unlimited',
  '如：小程序后端调用': 'e.g. Mini-program backend',
  '完整密钥仅展示这一次，关闭后无法再次查看，请立即复制保存。':
    'The full key is shown only this once — copy it now before closing.',
  密钥创建成功: 'API key created',
  '我已保存，关闭': 'Saved, close',
  查看用量统计: 'View usage stats',
  '次/分': 'req/min',
  白名单: 'Allow-list',
  累计调用: 'Total calls',
  统计: 'Stats',
  请选择该密钥可调用的接口范围: 'Select the scopes this key may call',
  轮换: 'Rotate',
  '发现可疑操作：': 'Suspicious activity detected:',
  审计日志卡片列表: 'Audit log cards',
  按操作类型筛选: 'Filter by action',
  '按用户 ID 筛选': 'Filter by user ID',
  按筛选条件查询审计日志: 'Query audit logs by filters',
  操作类型: 'Action',
  操作详情快照: 'Action detail snapshot',
  查看详情: 'View details',
  次: 'times',
  系统: 'System',
  重置筛选条件: 'Reset filters',
  '以下操作与「系统监控」页的定时任务同源，点击后': 'These actions share the scheduled tasks of Monitoring; clicking',
  刷新记录: 'Refresh history',
  前台展示: 'Public',
  发送测试邮件: 'Send test email',
  搜索设置项: 'Search settings',
  '搜索设置项…': 'Search settings…',
  放弃修改: 'Discard changes',
  '最近 50 条变更记录': 'Last 50 changes',
  未保存: 'Unsaved',
  测试邮件收件邮箱: 'Test recipient email',
  立即执行: 'Run now',
  立即执行一次: 'Run once now',
  '记录每次保存修改的设置项与修改前后内容；敏感设置已脱敏，恢复操作会立即生效。':
    'Records each saved setting with before/after values; secrets are masked and restores take effect immediately.',
  '请填写合法的 JSON 数据': 'Enter valid JSON',
  '调整站点信息、SEO、短链规则与安全策略；修改后点击「保存更改」立即生效。':
    'Adjust site info, SEO, link rules and security policies; changes apply immediately after Save.',
  谨慎操作: 'Caution',
  邮件推送测试: 'Mail delivery test',
  '邮件设置有未保存的修改，请先点击「保存更改」后再发送测试邮件。':
    'You have unsaved mail settings — save changes before sending a test email.',
  配置变更记录卡片列表: 'Config change history',
  '；带「谨慎操作」标记的任务会删除历史数据，请确认后执行。':
    '; tasks marked Caution delete historical data — confirm before running.',
  停用: 'Disable',
  启用: 'Enable',
  域名卡片列表: 'Domain cards',
  '如 dwz.cn': 'e.g. dwz.cn',
  所属项目: 'Project',
  批量停用: 'Disable selected',
  批量启用: 'Enable selected',
  '搜索域名 / 备注': 'Search domain / note',
  检测: 'Check',
  检测域名: 'Check domain',
  选择域名: 'Select domain',
  '如需访问，请联系管理员分配相应权限': 'Contact an administrator to grant access.',
  返回仪表盘: 'Back to dashboard',
  当前会话: 'Current session',
  '搜索用户名 / 邮箱': 'Search username / email',
  查看会员登录设备: 'View member devices',
  注册用户卡片列表: 'Member cards',
  '重置 2FA': 'Reset 2FA',
  重置会员两步验证: 'Reset member two-step verification',
  重置会员密码: 'Reset member password',
  'Webhook 投递队列': 'Webhook delivery queue',
  'p_future 行数占比': 'p_future row share',
  使用中: 'In use',
  '刷新（系统监控数据）': 'Refresh monitoring data',
  发布页: 'Release page',
  可升级: 'Update available',
  启动时间: 'Started at',
  启用短链: 'Active links',
  备份与恢复演练: 'Backups & restore drills',
  备份数量: 'Backup count',
  备份新鲜度要求: 'Backup freshness requirement',
  '备份目录由部署配置约定（': 'The backup directory is defined by deployment config (',
  定时任务: 'Scheduled tasks',
  '尚未配置或已关闭 SMTP 邮件推送：会员验证 / 找回密码 / 到期提醒 / 举报反馈不会发信':
    'SMTP is not configured or disabled: verification, password reset, expiry reminders and report feedback emails are not sent',
  当前版本: 'Current version',
  待发送: 'Pending send',
  待处理: 'Pending',
  待建分区: 'Missing partitions',
  待观察: 'Warning',
  '执行。本页不展示绝对路径。': '. Absolute paths are never shown on this page.',
  投递日志: 'Delivery log',
  数据库: 'Database',
  '数据库 · Redis · 点击队列 · 定时任务': 'Database · Redis · Click queue · Cron',
  '更新检查经后端缓存 6 小时请求 GitHub Releases；仅提示，不会自动升级。':
    'Update checks hit GitHub Releases and are cached for 6 hours; informational only — nothing upgrades automatically.',
  最新发布: 'Latest release',
  '最近判定的失效目标（连续检查失败，需人工复核）：':
    'Recently flagged broken destinations (repeated failures need manual review):',
  最近备份: 'Latest backup',
  最近备份大小: 'Latest backup size',
  最近失败: 'Recent failures',
  '最近失败任务（新事件先落库再由后台 worker 异步投递，重启/多实例不丢）：':
    'Recent failed jobs (events persist first and are delivered asynchronously by workers; survives restarts and multi-instance):',
  最近恢复演练: 'Latest restore drill',
  最近成功发送: 'Last sent',
  最近成功投递: 'Last delivered',
  '最近投递记录（收件人已脱敏，不展示邮件正文）：': 'Recent deliveries (recipients masked, bodies never shown):',
  最近检查: 'Last checked',
  最近维护: 'Last maintenance',
  '未启用持久化队列（仅实时发送）': 'Durable queue not enabled (live delivery only)',
  查看更新说明: 'View release notes',
  '每 2 小时自动巡检一批启用中的短链（经 SSRF 防护客户端请求，超时与响应体均有上限）；连续失败 2 次或返回 404/410 判定为失效。 巡检只记录结果，不会自动停用短链，可在「短链管理」按目标状态筛选复核。':
    'Every 2 hours a batch of active links is probed via the SSRF-safe client with bounded timeouts and response size; two consecutive failures or a 404/410 marks the target broken. Results are recorded only — links are never disabled automatically; filter by target status in Short Links.',
  源码部署: 'Source deployment',
  演练时间: 'Drill time',
  点击日志分区: 'Click log partitions',
  点击队列: 'Click queue',
  版本与更新: 'Version & updates',
  '生成、 恢复演练由': 'Generated and restore drills are recorded by',
  监控数据加载中: 'Loading monitoring data',
  空闲: 'Idle',
  立即巡检: 'Run check',
  立即巡检短链目标: 'Check link destinations now',
  '系统不会自动升级。请按当前部署方式执行对应命令，完成迁移并重启服务：':
    'The system never upgrades automatically. Run the commands for your deployment, migrate and restart:',
  系统信息: 'System info',
  '补齐分区（补齐缺失的点击日志分区至目标月）':
    'Backfill partitions (create missing click-log partitions up to the target month)',
  覆盖区间: 'Coverage',
  覆盖库: 'Covered databases',
  覆盖目标: 'Target',
  运行时长: 'Uptime',
  '近 24 小时已发送': 'Sent in last 24h',
  '近 24 小时已送达': 'Delivered in last 24h',
  连接数: 'Connections',
  连接正常: 'Connected',
  邮件投递: 'Mail delivery',
  '），备份由': ' ), backups are handled by ',
  '唯一标识，创建后不可修改': 'Unique identifier, immutable after creation',
  '如 operator': 'e.g. operator',
  '如 内容运营': 'e.g. Content operator',
  '系统内置角色的权限为默认全集，修改可能影响系统行为':
    'Built-in roles default to the full permission set; changes may affect system behavior',
  编辑角色: 'Edit role',
  角色卡片列表: 'Role cards',
  角色职责说明: 'Role description',
  '通过角色聚合权限点，再为用户分配角色': 'Group permissions into roles, then assign roles to users',
  'utm_campaign 活动（如 spring-sale）': 'utm_campaign (e.g. spring-sale)',
  'utm_content 内容（可选）': 'utm_content (optional)',
  'utm_medium 渠道（如 email）': 'utm_medium (e.g. email)',
  'utm_source 来源（如 newsletter）': 'utm_source (e.g. newsletter)',
  'utm_term 关键词（可选）': 'utm_term (optional)',
  可选: 'Optional',
  '如 my-link': 'e.g. my-link',
  标题: 'Title',
  清除密码: 'Clear password',
  '留空不限；填 1 即一次性链接': 'Blank = unlimited; 1 = one-time link',
  立即生效: 'Immediately',
  自定义短码: 'Custom code',
  设置新密码: 'Set new password',
  选择分组: 'Select group',
  选择有效期: 'Select expiry',
  默认域名: 'Default domain',
  二维码: 'QR code',
  分组: 'Group',
  域名: 'Domain',
  复制全部导入错误: 'Copy all import errors',
  复制全部错误: 'Copy all errors',
  导入: 'Import',
  开始导入: 'Start import',
  批量修改: 'Bulk edit',
  批量修改有效期: 'Bulk edit expiry',
  批量修改状态: 'Bulk edit status',
  批量修改短链: 'Bulk edit links',
  批量导入短链: 'Bulk import links',
  按分组筛选: 'Filter by group',
  按域名筛选: 'Filter by domain',
  按目标健康状态筛选: 'Filter by target health',
  新建: 'New',
  查看统计: 'View stats',
  检查目标链接: 'Check destination',
  点击: 'Clicks',
  目标状态: 'Target status',
  短链卡片列表: 'Short link cards',
  确定修改: 'Confirm changes',
  规则: 'Rules',
  选择短链: 'Select links',
  配置条件跳转规则: 'Configure conditional redirect rules',
  '（下方可滚动查看全部错误）': ' (scroll below for all errors)',
  实时访问: 'Live traffic',
  已保存筛选: 'Saved filters',
  开始: 'Start',
  按天: 'Day',
  按小时: 'Hour',
  '按当前筛选导出 CSV': 'Export CSV for current filter',
  按月: 'Month',
  按点击量排序: 'Sorted by clicks',
  '最近 20 条': 'Last 20',
  最近创建: 'Recently created',
  本次会话: 'This session',
  点击趋势: 'Click trend',
  '热门 Top 10': 'Top 10',
  '等待新的点击…（打开短链后这里会实时出现）': 'Waiting for new clicks… (open a short link and they appear here live)',
  结束: 'End',
  '近 30 天 · 前 12 名': 'Last 30 days · Top 12',
  '6 位验证码': '6-digit code',
  '如 zhangsan': 'e.g. zhangsan',
  '如 张三': 'e.g. Zhang San',
  '搜索用户名 / 邮箱 / 昵称': 'Search username / email / nickname',
  未分配: 'Unassigned',
  未分配角色: 'No roles assigned',
  查看登录设备: 'View devices',
  正常: 'Active',
  用户卡片列表: 'User cards',
  '登录时需同时输入动态验证码。关闭后账号将回到仅密码验证。':
    'Sign-in will require a 6-digit code. Disabling returns the account to password-only.',
  管理两步验证: 'Manage two-step verification',
  '至少 6 位': 'At least 6 characters',
  '该账号已开启两步验证（TOTP）。': 'Two-step verification (TOTP) is enabled for this account.',
  选择角色: 'Select roles',
  重置用户密码: 'Reset user password',
  '举报人未留下可用的邮箱地址，无法邮件通知。':
    'The reporter left no usable email address — no notification can be sent.',
  '例如：已核实并停止该短链跳转，感谢举报。': 'e.g. Verified and the link has been disabled. Thanks for reporting.',
  删除违规记录: 'Delete violation record',
  '同一举报 24 小时内只通知一次；发送失败不影响审核结论。':
    'Each report is notified at most once per 24 hours; delivery failures do not affect the review outcome.',
  '后台未配置 SMTP，邮件通知不可用（处理结果仍会保存，举报人可凭查询编号自查）。':
    'SMTP is not configured — email notification unavailable (the outcome is still saved and the reporter can check it with the ticket).',
  处理结果: 'Outcome',
  按审核状态筛选: 'Filter by review status',
  '搜索链接 / 原因': 'Search link / reason',
  标记已处理: 'Mark handled',
  用邮件通知举报人本次处理结果: 'Email the reporter this outcome',
  违规记录卡片列表: 'Violation record cards',
  选择违规记录: 'Select violation records',
  响应内容: 'Response body',
  投递结果: 'Delivery result',
  最近错误: 'Last error',
  重试: 'Retry',
  队列状态: 'Queue status',
  '事件先持久化进投递队列再由后台异步投递（重启/多实例不丢），支持签名、退避重试与失败任务手动重试':
    'Events persist to the delivery queue before asynchronous delivery (survives restarts and multi-instance), with signatures, backoff retries and manual retry.',
  创建: 'Create',
  删除订阅: 'Delete subscription',
  '如：通知服务': 'e.g. Notification service',
  '用于 HMAC-SHA256 签名验证': 'Used for HMAC-SHA256 signatures',
  '套用工作区 UTM 预设': 'Apply workspace UTM preset',
  保存为预设: 'Save as preset',
  上传图片: 'Upload image',
  '仅支持 PNG / JPEG / WebP / GIF 图片': 'Only PNG / JPEG / WebP / GIF images are supported',
  '图片不能超过 512 KB': 'Image must be 512 KB or smaller',
  预览图片已上传并填入地址: 'Preview image uploaded and URL filled in',
  上传预览图片失败: 'Failed to upload preview image',
  读取图片失败: 'Failed to read image',
  '请先填写至少一个 UTM 参数': 'Enter at least one UTM parameter first',
  '给当前 UTM 参数组合起个名字，保存为工作区共享预设':
    'Name this UTM combination to save it as a shared workspace preset',
  '保存 UTM 预设': 'Save UTM preset',
  '例如：双十二活动 / 邮件推广': 'e.g. Double 12 / Email promo',
  名称不能为空: 'Name cannot be empty',
  保存: 'Save',
  '保存 UTM 预设失败': 'Failed to save UTM preset',
  不能为空: 'cannot be empty',
  导入方式: 'Import method',
  'SQL 导出文件': 'SQL dump',
  填写内容: 'Fill in content',
  预览校验: 'Preview & validate',
  导入结果: 'Import result',
  '下一步：预览校验': 'Next: preview & validate',
  上一步: 'Back',
  返回修改: 'Edit again',
  完成: 'Done',
  '下载失败明细 CSV': 'Download failed rows (CSV)',
  '预览不会写入数据；点击「确认导入」后才会真正创建短链。':
    'Preview writes nothing; links are only created after you confirm the import.',
  确认导入: 'Confirm import',
  共: 'Total',
  可导入: 'Importable',
  复用已有: 'Reuse existing',
  已存在: 'Exists',
  失败: 'Failed',
  校验说明: 'Validation',
  目标网址: 'Target URL',
  自动生成: 'Auto',
  选择本地文件: 'Choose local file',
  '文件不能超过 3 MB（单次最多导入 500 条）': 'File must be 3 MB or smaller (max 500 rows per import)',
  读取文件失败: 'Failed to read file',
  '支持 Bitly 导出 CSV / JSON：long_url / Long URL / Link 作为目标，Title 作为标题，Back half 作为自定义短码（需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，否则自动生成）':
    'Supports Bitly CSV / JSON exports: long_url / Long URL / Link is the destination, Title is the title, and Back half becomes the custom code (1–3 segments of 3–16 lowercase letters, digits, hyphens or underscores, otherwise auto-generated)',
  '支持 YOURLS 数据库导出文件（mysqldump / phpMyAdmin 的 .sql，自动读取 yourls_url 表）及 CSV / JSON：keyword 作为自定义短码（需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，否则自动生成），url 作为目标，title 作为标题':
    'Supports YOURLS database dumps (mysqldump / phpMyAdmin .sql, reads the yourls_url table) plus CSV / JSON: keyword becomes the custom code (1–3 segments of 3–16 lowercase letters, digits, hyphens or underscores, otherwise auto-generated), url is the target and title is the title',
  '短码需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，且以字母或数字开头':
    'Code must be 1–3 segments of 3–16 lowercase letters, digits, hyphens or underscores, each starting with a letter or digit',
  '该短码为系统保留路径，请更换': 'This code is a reserved system path — please choose another',
  '如 spring-sale 或 promo/2026': 'e.g. spring-sale or promo/2026',
  额外路径转发: 'Forward extra path',
  '开启后，短码后面的额外路径会追加到跳转目标：例如短码 promo 访问 /promo/2026/report 会跳转到 目标地址/2026/report（多段短码本身优先精确匹配）':
    'When on, extra path segments after the short code are appended to the destination: e.g. code promo + /promo/2026/report redirects to <target>/2026/report (exact multi-segment codes still win)',
  导出文件: 'Exported file',
  '远端 API 拉取': 'Remote API pull',
  远端平台: 'Remote platform',
  '服务地址（Base URL）': 'Base URL',
  'API 密钥 / Token': 'API key / token',
  '最多拉取条数（1–500）': 'Max rows (1–500)',
  '请填写远端服务地址与 API 密钥': 'Enter the remote base URL and API key',
  '直连 Shlink REST API（GET /rest/v3/short-urls，X-Api-Key），自动分页拉取，最多 500 条。':
    'Pulls from the Shlink REST API (GET /rest/v3/short-urls, X-Api-Key) with automatic pagination, up to 500 rows.',
  '直连 Kutt REST API（GET /api/v2/links，X-API-Key），自动分页拉取，最多 500 条。':
    'Pulls from the Kutt REST API (GET /api/v2/links, X-API-Key) with automatic pagination, up to 500 rows.',
  '直连 Bitly API（GET /v4/bitlinks，Bearer Token，服务地址默认 https://api-ssl.bitly.com），最多 500 条。':
    'Pulls from the Bitly API (GET /v4/bitlinks, Bearer token; default base https://api-ssl.bitly.com), up to 500 rows.',
  分享链接: 'Share link',
  已复制当前筛选的分享链接: 'Share link for the current filter copied',
  '复制失败，请手动复制地址栏链接': 'Copy failed — copy the address bar URL manually',
  对比上期: 'Compare previous',
  较上期: 'vs previous',
  新增: 'New',
  本期: 'Current',
  上期: 'Previous',
  定时邮件报表: 'Scheduled email reports',
  '按日 / 周 / 月自动把概览、趋势与 Top 链接发送到指定邮箱（复用系统 SMTP 配置）':
    'Automatically email overview, trend and top links daily / weekly / monthly (uses system SMTP settings)',
  新建定时报表: 'New schedule',
  名称: 'Name',
  频率: 'Frequency',
  收件人: 'Recipients',
  已启用: 'Enabled',
  已停用: 'Disabled',
  下次发送: 'Next send',
  上次结果: 'Last result',
  尚未发送: 'Not sent yet',
  立即发送: 'Send now',
  '暂无定时报表，点击右上角「新建定时报表」按日/周/月自动发送统计邮件':
    'No schedules yet — click “New schedule” to email analytics daily / weekly / monthly',
  编辑定时报表: 'Edit schedule',
  报表名称: 'Report name',
  '例如：每周运营周报': 'e.g. Weekly ops report',
  发送频率: 'Frequency',
  '每日（每天 09:00）': 'Daily (09:00 every day)',
  '每周（每周一 09:00）': 'Weekly (Mondays 09:00)',
  '每月（每月 1 日 09:00）': 'Monthly (1st at 09:00)',
  收件人邮箱: 'Recipient emails',
  '多个邮箱用逗号分隔，最多 10 个': 'Comma-separated, up to 10',
  请填写报表名称: 'Enter a report name',
  请填写至少一个收件人邮箱: 'Enter at least one recipient email',
  定时报表已更新: 'Schedule updated',
  定时报表已创建: 'Schedule created',
  定时报表已启用: 'Schedule enabled',
  定时报表已停用: 'Schedule disabled',
  定时报表已删除: 'Schedule deleted',
  保存定时报表失败: 'Failed to save schedule',
  更新定时报表失败: 'Failed to update schedule',
  删除定时报表失败: 'Failed to delete schedule',
  立即发送失败: 'Failed to send now',
  '确定删除定时报表「': 'Delete schedule “',
  '」吗？删除后不会再发送邮件。': '”? No further emails will be sent.',
  删除定时报表: 'Delete schedule',
  请填写至少一个收件人: 'Enter at least one recipient',
  每日: 'Daily',
  每周: 'Weekly',
  每月: 'Monthly',
  更新失败: 'Update failed',
  '想先看看效果？可一键生成 4 条带「示例」标记的短链体验统计与列表，随时清理且不影响真实数据。':
    'Want to try it out? Generate 4 sample links marked “Demo” to explore stats and lists; clean them up any time without touching real data.',
  生成示例数据: 'Generate demo data',
  清理示例数据: 'Clean demo data',
  'GeoIP 数据库': 'GeoIP database',
  '国家/地区统计与条件重定向的国家条件依赖 ip2region 数据库；点击检测确认当前部署是否可用（样例 IP 8.8.8.8）。':
    'Country analytics and country-based redirect rules rely on the ip2region database; run a check to confirm this deployment can resolve a sample IP (8.8.8.8).',
  一键检测: 'Run check',
  '未找到 GeoIP 数据库': 'GeoIP database not found',
  'GeoIP 检测失败': 'GeoIP check failed',
  'GeoIP 数据库可用': 'GeoIP database is ready',
  请填写至少一个收件人邮箱地址: 'Enter at least one recipient email',
  请求失败: 'Request failed',
  '请求失败（': 'Request failed (',
  '网络异常，请检查后端服务': 'Network error — check the backend service',
  '登录已过期，请重新登录': 'Session expired — please sign in again',
  已取消二次验证: 'Step-up verification cancelled',
  请求编号: 'Request ID',
  '（请求编号 ': ' (Request ID ',
  '配置后，聊天软件 / 搜索引擎的链接预览爬虫会抓取这些 Open Graph 信息；普通访客仍直接 302 跳转；可直接上传 ≤512 KB 的 PNG / JPEG / WebP / GIF 图片':
    'Chat apps and search crawlers read these Open Graph tags; regular visitors still get a 302 redirect. You can upload PNG / JPEG / WebP / GIF images up to 512 KB.',
  '预览图片地址 https://…（≤2048 字符）或点击右侧上传':
    'Preview image URL https://… (≤2048 chars) or upload on the right',
  '仅本次请求发往服务端，不会保存': 'Sent to the server for this request only and never stored',

  个人主页: 'Link-in-bio',
  转化追踪: 'Conversions',
  新建个人主页: 'New bio page',
  编辑个人主页: 'Edit bio page',
  '把多个链接聚合到 /bio/:slug 公网主页，适合社媒简介与个人名片；每个链接的点击都会单独计数。':
    'Aggregate multiple links on a public /bio/:slug page for social bios and profile cards; every link click is counted separately.',
  加载个人主页失败: 'Failed to load bio pages',
  已复制个人主页地址: 'Bio page URL copied',
  '复制失败，请手动复制': 'Copy failed — please copy manually',
  '最多添加 50 个链接': 'Up to 50 links per page',
  头像已上传: 'Avatar uploaded',
  上传头像失败: 'Failed to upload avatar',
  '请填写主页短路径（slug）': 'Enter the bio page slug',
  '主页短路径需为 2–48 位小写字母、数字或连字符': 'Slug must be 2–48 lowercase letters, digits or hyphens',
  请填写主页标题: 'Enter a page title',
  '第 {n} 个链接需要同时填写标题与目标地址': 'Link {n} needs both a title and a destination URL',
  个人主页已更新: 'Bio page updated',
  个人主页已创建: 'Bio page created',
  保存个人主页失败: 'Failed to save bio page',
  '确定删除个人主页「{title}」吗？公网地址 /bio/{slug} 将立即失效，链接点击数据会一并删除。':
    'Delete bio page “{title}”? The public URL /bio/{slug} will stop working immediately and its link click data will be removed.',
  删除个人主页: 'Delete bio page',
  个人主页已删除: 'Bio page deleted',
  删除个人主页失败: 'Failed to delete bio page',
  暂无个人主页: 'No bio pages yet',
  短路径: 'Slug',
  链接数: 'Links',
  链接点击: 'Link clicks',
  主页访问: 'Page views',
  已发布: 'Published',
  未发布: 'Unpublished',
  更新时间: 'Updated',
  操作: 'Actions',
  复制地址: 'Copy URL',
  '主页短路径（slug）': 'Page slug',
  '例如 about 或 team-links': 'e.g. about or team-links',
  主页标题: 'Page title',
  '例如 小明 · 内容创作者': 'e.g. Alex · Creator',
  简介: 'Bio',
  一句话介绍自己或这个主页: 'A short introduction to you or this page',
  主题: 'Theme',
  浅色: 'Light',
  深色: 'Dark',
  跟随系统: 'Follow system',
  发布状态: 'Visibility',
  公网可访问: 'Publicly visible',
  仅保存不对外展示: 'Saved but hidden',
  '头像（可选）': 'Avatar (optional)',
  上传头像: 'Upload avatar',
  链接列表: 'Links',
  '（最多 50 个链接，按展示顺序排列）': '(up to 50 links, shown in order)',
  添加链接: 'Add link',
  链接标题: 'Link title',
  '目标地址 https://…': 'Destination https://…',
  '补充说明（可选）': 'Description (optional)',
  上移: 'Move up',
  下移: 'Move down',
  删除链接: 'Remove link',
  '还没有链接，点击「添加链接」开始': 'No links yet — click “Add link” to start',
  '保存后公网地址：': 'Public URL after saving:',
  'PNG / JPEG / WebP / GIF，≤512 KB': 'PNG / JPEG / WebP / GIF, ≤512 KB',
  加载转化事件失败: 'Failed to load conversion events',
  已复制接入代码: 'Integration snippet copied',
  '为短链开启「转化追踪」后，跳转目标会附带 dwz_cid；落地页引入 /conv.js 并调用 dwzTrack() 即可把注册、付费等目标事件归因回对应短链。':
    'When “Conversion tracking” is enabled on a short link, the redirect target carries a dwz_cid click id. Include /conv.js on the landing page and call dwzTrack() to attribute signups, payments and other goals back to the link.',
  转化事件总数: 'Total conversion events',
  转化价值合计: 'Total conversion value',
  归因短链数: 'Attributed links',
  '事件名，如 signup': 'Event name, e.g. signup',
  '短码，如 abc123': 'Short code, e.g. abc123',
  '关键词（短码 / 事件 / 页面地址）': 'Keyword (code / event / page URL)',
  按事件汇总: 'By event',
  暂无转化数据: 'No conversion data yet',
  事件名: 'Event',
  价值合计: 'Total value',
  按短链汇总: 'By short link',
  短码: 'Code',
  转化事件明细: 'Conversion events',
  '共 {n} 条': '{n} total',
  暂无转化事件: 'No conversion events yet',
  价值: 'Value',
  点击标识: 'Click ID',
  页面地址: 'Page URL',
  附加数据: 'Metadata',
  落地页接入: 'Landing page integration',
  复制代码: 'Copy snippet',
  '在短链编辑弹窗开启「转化追踪」，重新保存后生效；':
    'Enable “Conversion tracking” in the short-link edit dialog and save;',
  '在落地页引入下方脚本，脚本会自动读取地址栏中的 dwz_cid 点击标识；':
    'Include the snippet below on the landing page — it reads the dwz_cid parameter automatically;',
  '在注册 / 下单成功等目标动作处调用 dwzTrack(事件名, { value, currency, metadata })。':
    'Call dwzTrack(eventName, { value, currency, metadata }) on signup / purchase success.',
  '说明：dwzTrack 使用 sendBeacon/fetch 上报到 /public/api/v1/conversions，仅记录来自真实人类点击的事件；机器人访问不会生成点击标识。':
    'Note: dwzTrack reports to /public/api/v1/conversions via sendBeacon/fetch; only events tied to genuine human clicks are recorded and bot visits never get a click id.',
  'SAML 按钮显示名': 'SAML button label',
  'SAML 首次登录自动创建管理员': 'Auto-create admin on first SAML login',
  'SAML 自动建号默认角色': 'Default role for SAML provisioning',
  'SAML 允许的邮箱域名': 'Allowed email domains for SAML',
  'SAML 邮箱属性名': 'SAML email attribute',
  'SAML 姓名属性名': 'SAML display name attribute',
  '启用 SCIM 2.0 自动供应': 'Enable SCIM 2.0 provisioning',
  'SCIM Bearer Token': 'SCIM bearer token',
  'SCIM 新建用户默认角色': 'Default role for SCIM users',
  '开启后管理端登录页显示 SAML 登录按钮（SAML 2.0 HTTP-Redirect 请求 + HTTP-POST 断言）；需填写 IdP 元数据地址或 XML 后生效':
    'Shows a SAML 2.0 login button on the admin login page (HTTP-Redirect AuthnRequest + HTTP-POST assertion). Requires an IdP metadata URL or metadata XML to take effect.',
  '身份提供方 SAML 元数据地址（如 https://idp.example.com/realms/main/protocol/saml/descriptor）；与下方 XML 二选一':
    'SAML metadata URL of your identity provider (e.g. https://idp.example.com/realms/main/protocol/saml/descriptor); provide either this or the XML below.',
  '直接粘贴 IdP Metadata XML 原文（离线或内网环境推荐）；与元数据地址二选一，配置后自动刷新缓存':
    'Paste the raw IdP Metadata XML (recommended for offline/intranet setups). Provide either this or the metadata URL; cache refreshes automatically after saving.',
  'SP Entity ID；留空默认使用站点访问地址 + /admin/api/auth/saml/metadata。SP 元数据可从 /admin/api/auth/saml/metadata 获取':
    'SP Entity ID; defaults to the site URL + /admin/api/auth/saml/metadata when blank. Download the SP metadata from /admin/api/auth/saml/metadata.',
  '登录页 SAML 按钮上显示的名称': 'Label shown on the SAML login button.',
  '开启后，首次 SAML 登录且邮箱未匹配本地管理员时自动创建账号并授予下方默认角色；关闭则仅允许已存在的管理员邮箱登录':
    'When enabled, a first SAML login with an unknown email creates an admin account with the default role below; when disabled only existing admin emails may sign in.',
  'SAML 自动创建管理员时授予的角色名：viewer（只读）/ operator（运营）/ admin（管理员）':
    'Role granted to SAML-provisioned admins: viewer (read-only) / operator / admin.',
  '允许通过 SAML 登录的邮箱域名（逗号分隔）；留空不限制域名':
    'Email domains allowed to sign in via SAML (comma-separated); blank means no restriction.',
  'SAML 断言中承载邮箱的属性名（默认 email，自动兼容 mail / emailAddress 与常见 URN）':
    'Assertion attribute carrying the email address (default email; mail / emailAddress and common URNs are recognised automatically).',
  'SAML 断言中承载显示姓名的属性名（默认 displayName，自动兼容 name / cn 等）':
    'Assertion attribute carrying the display name (default displayName; name / cn etc. are recognised automatically).',
  '开启后允许 IdP 通过 /scim/v2/* 自动供应管理员用户与分组（映射为角色）；必须同时配置至少 16 位的 Bearer Token 才会生效':
    'When enabled, an IdP may provision admin users and groups (mapped to roles) via /scim/v2/*. Requires a bearer token of at least 16 characters to take effect.',
  'SCIM 2.0 静态 Bearer Token（至少 16 位随机字符串）；IdP 以 Authorization: Bearer <token> 调用。保存后不再明文显示':
    'Static SCIM 2.0 bearer token (at least 16 random characters). The IdP calls with Authorization: Bearer <token>. Once saved it is never shown in plaintext again.',
  'SCIM 新建用户时授予的默认角色名：viewer（只读）/ operator（运营）/ admin（管理员）':
    'Default role granted to SCIM-provisioned users: viewer (read-only) / operator / admin.',
  '开启后跳转目标会附带 dwz_cid 点击标识；落地页引入 <script src="/conv.js"> 并调用 dwzTrack(\'事件名\', { value }) 即可把转化归因到本短链':
    'When enabled, the redirect target carries a dwz_cid click id. Add <script src="/conv.js"> to the landing page and call dwzTrack(\'event\', { value }) to attribute conversions back to this link.',

  '启用 SAML 2.0 单点登录': 'Enable SAML 2.0 single sign-on',
  'SAML IdP 元数据地址': 'SAML IdP metadata URL',
  'SAML IdP Metadata XML': 'SAML IdP metadata XML',
  'SAML SP Entity ID': 'SAML SP Entity ID',

  // Admin information architecture refresh (v1.35.0)
  工作台: 'Workbench',
  链接运营: 'Link operations',
  团队与合规: 'Team & compliance',
  开发者: 'Developer',
  数据分析: 'Analytics',
  会员: 'Members',
  管理员与角色: 'Admins & roles',
  管理员账号: 'Admin accounts',
  角色权限: 'Roles & permissions',
  点击分析: 'Click analytics',
  转化分析: 'Conversion analytics',
  数据分析分区: 'Analytics sections',
  管理员与角色分区: 'Admins & roles sections',
  外观: 'Appearance',
  外观与语言: 'Appearance & language',
  界面语言: 'Language',
  简体中文: 'Simplified Chinese',
  更多: 'More',
  更多筛选: 'More filters',
  更多操作: 'More actions',
  取消选择: 'Clear selection',
  批量归档: 'Archive selected',
  变更历史: 'History',
  回收站: 'Trash',
  返回列表: 'Back to list',
  公开统计分享: 'Public stats sharing',
  检查目标: 'Check target',
  查找替换: 'Find & replace',
  新建短链: 'New short link',
  新建管理员: 'New admin',
  编辑管理员: 'Edit admin',
  暂无管理员数据: 'No admins yet',
  暂无会员: 'No members yet',
  '共 {n} 个会员': '{n} members',
  '共 {n} 个管理员账户': '{n} admin accounts',
  '已选 {n} 项': '{n} selected',
  参数配置: 'Parameters',
  基础站点: 'Site basics',
  短链与会员: 'Links & members',
  通知与短信: 'Notifications & SMS',
  安全与限流: 'Security & rate limits',
  数据与运行: 'Data & operations',
  运维操作: 'Operations',
  运维操作确认: 'Confirm operation',
  '以下操作与上方定时任务同源，点击后立即执行一次；带「谨慎操作」标记的任务会删除历史数据，请确认后执行。':
    'These actions share the scheduled tasks above and run once immediately. Actions marked as dangerous delete historical data — confirm before running.',
  标记过期短链: 'Mark expired links',
  扫描到期链接并置为过期状态: 'Scan expired links and mark them as expired',
  点击数校准: 'Reconcile click counts',
  双向校准两表的点击计数: 'Reconcile click counts in both tables',
  清理过期点击日志: 'Clean expired click logs',
  删除超出保留期的点击明细: 'Delete click logs beyond the retention period',
  发送到期提醒: 'Send expiry reminders',
  '给临期链接的属主发送提醒（需邮件服务）': 'Send expiry reminders to link owners (requires email)',
  补齐日志分区: 'Ensure log partitions',
  违规深度扫描: 'Deep violation scan',
  '抓取短链目标页正文，关键词命中写入违规审核队列（不自动封禁）':
    'Fetch target pages and queue keyword hits for review (no auto-blocking)',
  清理过期审计日志: 'Clean expired audit logs',
  '按「审计日志保留天数」删除过期审计记录': 'Delete expired audit records based on the audit retention setting',
  配置域名与访问安全: 'Configure domains & access security',
  查看数据与集成: 'View analytics & integrations',
  查看数据: 'View analytics',
  '按 3 步完成初始化；示例数据可在「更多」中生成或清理':
    'Complete 3 setup steps; generate or clean demo data from More.',
  '绑定品牌域名提升信任度，并开启管理员两步验证保护账号安全':
    'Bind a branded domain and enable two-factor authentication for admin accounts.',
  '在数据分析查看点击与转化，或用 API 密钥、Webhook 接入业务系统':
    'Review clicks and conversions in Analytics, or connect API keys and Webhooks.'
}
// v1.36：管理台其余页面/弹窗/提示文案统一维护在 JSON 词典中；该词典只在
// en-US 启动时按需加载，避免把约 600 条翻译打进首屏入口包（首屏体积预算 165KB）。
let adminExtraPromise: Promise<void> | null = null
export function ensureAdminEnExtra(): Promise<void> {
  if (!adminExtraPromise) {
    adminExtraPromise = import('./admin-en-extra.json')
      .then((mod) => {
        Object.assign(EN, (mod.default ?? mod) as Record<string, string>)
      })
      .catch(() => {
        adminExtraPromise = null
      })
  }
  return adminExtraPromise
}

/** Translate a server-returned dynamic message for en-US (exact dictionary
 * hit, preserving surrounding whitespace/markers). Falls back to the original
 * text so unknown server messages stay readable. */
export function translateText(raw: string): string {
  if (locale.value !== 'en-US' || !raw) return raw
  return lookupTranslation(raw) ?? raw
}

export function t(zh: string, vars?: Record<string, string | number>): string {
  const template = locale.value === 'en-US' ? (EN[zh] ?? zh) : zh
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

function translateAttributes(el: Element): void {
  for (const attr of TRANSLATE_ATTRS) {
    const value = el.getAttribute(attr)
    if (value) {
      const translated = lookupTranslation(value)
      if (translated && translated !== value) el.setAttribute(attr, translated)
    }
  }
}

function translateTextNode(node: Node): void {
  const parent = node.parentNode as Element | null
  if (parent && parent.nodeType === Node.ELEMENT_NODE && parent.closest(SKIP_SELECTOR)) return
  const text = node.nodeValue || ''
  const translated = lookupTranslation(text)
  if (translated && translated !== text) node.nodeValue = translated
}

export function translateDomNode(node: Node): void {
  if (locale.value !== 'en-US' || typeof document === 'undefined') return
  if (node.nodeType === Node.TEXT_NODE) {
    translateTextNode(node)
    return
  }
  if (node.nodeType !== Node.ELEMENT_NODE) return
  const el = node as Element
  if (el.matches(SKIP_SELECTOR)) {
    // textarea / code / pre 等区域不翻译正文，但 placeholder / title / aria-label 仍应翻译
    translateAttributes(el)
    return
  }
  translateAttributes(el)
  // 同时遍历后代元素与文本节点：历史上这里只收集文本节点，导致新增子树里的
  // placeholder / aria-label / title 等属性在英文模式下仍为中文。
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT)
  let current: Node | null
  while ((current = walker.nextNode())) {
    if (current.nodeType === Node.TEXT_NODE) {
      translateTextNode(current)
      continue
    }
    if (current.nodeType !== Node.ELEMENT_NODE) continue
    const childEl = current as Element
    if (childEl.closest(SKIP_SELECTOR)) {
      translateAttributes(childEl)
      continue
    }
    translateAttributes(childEl)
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
