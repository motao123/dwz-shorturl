<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import dayjs from 'dayjs'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Refresh, Check, Operation, Clock, Search } from '@element-plus/icons-vue'
import {
  getAllConfigs,
  batchUpdateConfigs,
  getConfigHistory,
  rollbackConfig,
  sendTestMail,
  type ConfigItem,
  type ConfigHistoryItem
} from '@/api/configs'
import { runTask } from '@/api/monitor'
import CardSkeleton from '@/components/CardSkeleton.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import { useResponsive } from '@/composables/useResponsive'

const { isMobile } = useResponsive()

const loading = ref(false)
/** 首次加载是否完成：首屏用卡片骨架，此后不再整块遮罩（见 DESIGN.md 加载态规范） */
const initialized = ref(false)
const showSkeleton = computed(() => loading.value && !initialized.value)
const saving = ref(false)
const configs = ref<ConfigItem[]>([])
/** 编辑缓冲：config_key -> 字符串值（键名只用于程序内部，绝不直接展示到界面） */
const edits = ref<Record<string, string>>({})
/** 记录已被修改的 key */
const dirtyKeys = ref<Set<string>>(new Set())
const configQuery = ref('')

/**
 * 配置项展示名称：后台面向运营与管理员，界面只出现可读中文名称。
 * 内部键名、值类型（如 site.contact_email / string）不写入可见文案。
 */
const CONFIG_LABELS: Record<string, string> = {
  'site.name': '站点名称',
  'site.icp': 'ICP 备案号',
  'site.police_icp': '公安备案号',
  'site.contact_email': '联系邮箱',
  'site.copyright': '页脚版权文案',
  'site.public_base_url': '站点访问地址',
  'seo.title': '首页标题',
  'seo.description': '首页描述',
  'seo.keywords': '首页关键词',
  'seo.robots': '搜索引擎抓取规则',
  'seo.og_title': '分享标题',
  'seo.og_description': '分享描述',
  'seo.og_image': '分享封面图',
  'seo.twitter_card': '社交分享卡片',
  'seo.baidu_verify': '百度站长验证',
  'seo.google_verify': 'Google 站长验证',
  'seo.bing_verify': 'Bing 站长验证',
  'seo.baidu_tongji_id': '百度统计 ID',
  'seo.ga_id': 'Google Analytics ID',
  'smtp.enabled': '开启邮件推送',
  'smtp.host': '邮件服务器地址',
  'smtp.port': '邮件服务器端口',
  'smtp.ssl': '使用 SSL 加密连接',
  'smtp.user': '发信邮箱账号',
  'smtp.password': '邮箱密码 / 授权码',
  'smtp.from': '发件人邮箱地址',
  'smtp.from_name': '发件人显示名称',
  'sms.enabled': '开启短信服务',
  'sms.api_url': '短信接口地址',
  'sms.account': '短信接口账号',
  'sms.password': '短信接口密码',
  'sms.sign': '短信签名',
  'sms.template': '验证码短信模板',
  'sms.code_ttl': '验证码有效期（秒）',
  'sms.send_interval': '同一手机号发送间隔（秒）',
  'sms.daily_limit': '同一手机号每日上限',
  'sms.global_daily_limit': '全站每日发送上限',
  'member.registration_enabled': '开放前台注册',
  'member.registration_mode': '注册方式',
  'security.admin_require_2fa': '强制管理员两步验证',
  'security.admin_step_up': '高风险操作二次验证',
  'security.oidc_enabled': '启用企业单点登录 (OIDC)',
  'security.oidc_issuer': 'OIDC Issuer',
  'security.oidc_client_id': 'OIDC Client ID',
  'security.oidc_client_secret': 'OIDC Client Secret',
  'security.oidc_scopes': 'OIDC Scopes',
  'security.oidc_display_name': 'SSO 按钮显示名',
  'security.oidc_auto_create': 'SSO 首次登录自动创建管理员',
  'security.oidc_default_role': 'SSO 自动建号默认角色',
  'security.oidc_allowed_domains': 'SSO 允许的邮箱域名',
  'security.saml_enabled': '启用 SAML 2.0 单点登录',
  'security.saml_idp_metadata_url': 'SAML IdP 元数据地址',
  'security.saml_idp_metadata_xml': 'SAML IdP Metadata XML',
  'security.saml_sp_entity_id': 'SAML SP Entity ID',
  'security.saml_display_name': 'SAML 按钮显示名',
  'security.saml_auto_create': 'SAML 首次登录自动创建管理员',
  'security.saml_default_role': 'SAML 自动建号默认角色',
  'security.saml_allowed_domains': 'SAML 允许的邮箱域名',
  'security.saml_attr_email': 'SAML 邮箱属性名',
  'security.saml_attr_name': 'SAML 姓名属性名',
  'security.scim_enabled': '启用 SCIM 2.0 自动供应',
  'security.scim_token': 'SCIM Bearer Token',
  'security.scim_default_role': 'SCIM 新建用户默认角色',
  'shorturl.allow_custom_code': '允许自定义短码',
  'shorturl.default_expire_days': '默认有效期',
  'shorturl.anon_rate_max': '匿名建链次数上限',
  'shorturl.anon_rate_window': '匿名建链限流窗口',
  'shorturl.require_registration': '仅注册用户可用',
  'short_url.allowed_expire_days': '可选有效期（天）',
  'short_url.cache_ttl': '短链缓存时长（秒）',
  'short_url.min_custom_length': '自定义短码最短长度',
  'short_url.max_custom_length': '自定义短码最长长度',
  'batch.max_urls': '单次批量生成上限',
  'member.api_rate_max': '会员接口请求上限',
  'member.api_rate_window': '会员接口限流窗口',
  'member.max_links': '会员短链数量上限',
  'member.batch_requires_verified': '批量生成需验证邮箱',
  'rate_limit.single_max': '单条建链请求上限',
  'rate_limit.single_window': '单条建链限流窗口',
  'rate_limit.batch_max': '批量建链请求上限',
  'rate_limit.batch_window': '批量建链限流窗口',
  'analytics.audit_log_retention_days': '审计日志保留天数',
  'analytics.click_logs_retention_days': '点击明细保留天数',
  'analytics.stats_hourly_retention_days': '统计小时数据保留天数',
  'analytics.filter_bots': '过滤机器人访问',
  'analytics.ip_storage_mode': '访客 IP 存储方式',
  'stats.click_log_retention_days': '点击日志保留天数',
  'ssrf.enabled': '开启外链安全校验'
}

/** 配置项说明：后台只展示面向运营的中文解释，不暴露内部字段名与技术术语 */
const CONFIG_DESCRIPTIONS: Record<string, string> = {
  'site.name': '显示在分享卡片与搜索引擎结果中的站点名称',
  'site.icp': '页面底部展示的 ICP 备案号，留空则不显示',
  'site.police_icp': '页面底部展示的公安备案号，选填',
  'site.contact_email': '页面底部展示的联系邮箱，用于接收问题反馈',
  'site.copyright': '页面底部展示的版权归属文案',
  'site.public_base_url': '站点对外的访问地址，用于生成短链与分享链接',
  'seo.title': '浏览器标题与分享卡片的默认标题，建议 30 字以内',
  'seo.description': '搜索引擎与分享卡片展示的站点简介，建议 80 字以内',
  'seo.keywords': '供搜索引擎参考的关键词，多个关键词用英文逗号分隔',
  'seo.robots': '控制搜索引擎是否收录首页，例如 index, follow 或 noindex, nofollow',
  'seo.og_title': '分享到社交平台时展示的标题，留空沿用首页标题',
  'seo.og_description': '分享到社交平台时展示的描述，留空沿用首页描述',
  'seo.og_image': '分享卡片封面图片的地址，建议尺寸 1200×630',
  'seo.twitter_card': '分享到社交平台时的卡片展示样式',
  'seo.baidu_verify': '百度站长平台提供的验证串，留空不显示',
  'seo.google_verify': 'Google Search Console 提供的验证串，留空不显示',
  'seo.bing_verify': 'Bing 站长平台提供的验证串，留空不显示',
  'seo.baidu_tongji_id': '百度统计的站点标识，留空不加载统计代码',
  'seo.ga_id': 'Google Analytics 的衡量 ID（如 G-XXXXXXX），留空不加载',
  'smtp.enabled': '关闭后验证邮箱、找回密码、到期提醒与举报结果通知都会暂停发信',
  'smtp.host': '企业邮箱或邮件服务的 SMTP 地址，例如 smtp.exmail.qq.com',
  'smtp.port': 'SSL 加密通常填 465，STARTTLS 通常填 587',
  'smtp.ssl': '465 端口请保持开启；587 端口可关闭，由系统自动协商 STARTTLS',
  'smtp.user': '用于登录 SMTP 的完整邮箱地址，例如 info@example.com',
  'smtp.password': '邮箱登录密码或客户端专用授权码，保存后不再明文显示',
  'smtp.from': '收件人看到的发件邮箱，留空沿用发信邮箱账号',
  'smtp.from_name': '收件人看到的发件人名称，例如「短网址」',
  'sms.enabled':
    '关闭后无法发送短信验证码，手机号注册与短信找回密码均不可用；开启时必须完整填写下方接口地址（HTTPS）、账号、密码、签名与含 {code} 的验证码模板',
  'sms.api_url':
    '短信网关发送接口，必须使用 HTTPS（仅本地测试允许 localhost / 回环地址）；默认 https://ffsms.0654.cn/api/v1/send（0654 短信通道3）',
  'sms.account': '短信服务商提供的接口账号（非网页登录账号）',
  'sms.password': '短信服务商提供的接口密码，32 位 MD5 或明文均可（保存后仅显示掩码）',
  'sms.sign': '短信签名（如「短网址」），发送时会自动加【】前缀；模板已带签名时不重复添加',
  'sms.template': '验证码短信正文，支持 {code}（验证码）与 {minutes}（有效分钟数）两个占位符',
  'sms.code_ttl': '短信验证码有效时长，60–3600 秒，默认 300 秒（5 分钟）',
  'sms.send_interval': '同一手机号两次发送验证码的最小间隔，10–3600 秒，默认 60 秒',
  'sms.daily_limit': '同一手机号每天最多可接收的验证码条数，1–100，默认 10 条',
  'sms.global_daily_limit':
    '全站所有手机号每天合计最多可发送的短信条数，0–100000（0 表示不限制，默认 500）；用于控制短信费用上限，防止接口被刷导致账单失控',
  'member.registration_enabled': '关闭后会员登录页不再显示注册入口，也不接受新用户注册（已有会员不受影响）',
  'member.registration_mode':
    '选择「强制手机号注册」时所有新用户必须通过手机号 + 短信验证码注册，且保存前需先完整启用短信服务（接口地址、账号、密码、签名与含 {code} 的模板）；选择「邮箱或手机号均可」时用户可自行切换',
  'security.admin_require_2fa': '开启后未绑定动态口令的管理员账号将无法登录；开启前请先为当前账号绑定动态口令',
  'security.admin_step_up':
    '开启后，修改系统配置、删除数据、轮换密钥、重置密码等敏感操作需要先输入 6 位动态口令二次确认（通过后 10 分钟内有效）；开启前请先为当前账号绑定动态口令',
  'security.oidc_enabled':
    '开启后管理端登录页显示企业单点登录按钮（授权码 + PKCE 流程）；需同时填写 Issuer 与 Client ID 才会生效',
  'security.oidc_issuer':
    '身份提供方的 OIDC Issuer，例如 https://accounts.example.com；系统会自动读取 /.well-known/openid-configuration',
  'security.oidc_client_id':
    '在身份提供方注册的客户端 ID；回调地址（Redirect URI）填写 https://<你的域名>/admin/api/auth/oidc/callback',
  'security.oidc_client_secret': '机密客户端的 Client Secret；公开客户端可留空（仅使用 PKCE）',
  'security.oidc_scopes': '请求的 scope（空格分隔，必须包含 openid 与 email）',
  'security.oidc_display_name': '登录页 SSO 按钮上显示的名称',
  'security.oidc_auto_create':
    '开启后，首次 SSO 登录且邮箱未匹配本地管理员时自动创建账号并授予下方默认角色；关闭则仅允许已存在的管理员邮箱登录',
  'security.oidc_default_role': '自动创建管理员时授予的角色名：viewer（只读）/ operator（运营）/ admin（管理员）',
  'security.oidc_allowed_domains':
    '允许通过 SSO 登录的邮箱域名（逗号分隔，如 example.com,corp.example.com）；留空不限制域名',
  'security.saml_enabled':
    '开启后管理端登录页显示 SAML 登录按钮（SAML 2.0 HTTP-Redirect 请求 + HTTP-POST 断言）；需填写 IdP 元数据地址或 XML 后生效',
  'security.saml_idp_metadata_url':
    '身份提供方 SAML 元数据地址（如 https://idp.example.com/realms/main/protocol/saml/descriptor）；与下方 XML 二选一',
  'security.saml_idp_metadata_xml':
    '直接粘贴 IdP Metadata XML 原文（离线或内网环境推荐）；与元数据地址二选一，配置后自动刷新缓存',
  'security.saml_sp_entity_id':
    'SP Entity ID；留空默认使用站点访问地址 + /admin/api/auth/saml/metadata。SP 元数据可从 /admin/api/auth/saml/metadata 获取',
  'security.saml_display_name': '登录页 SAML 按钮上显示的名称',
  'security.saml_auto_create':
    '开启后，首次 SAML 登录且邮箱未匹配本地管理员时自动创建账号并授予下方默认角色；关闭则仅允许已存在的管理员邮箱登录',
  'security.saml_default_role': 'SAML 自动创建管理员时授予的角色名：viewer（只读）/ operator（运营）/ admin（管理员）',
  'security.saml_allowed_domains': '允许通过 SAML 登录的邮箱域名（逗号分隔）；留空不限制域名',
  'security.saml_attr_email': 'SAML 断言中承载邮箱的属性名（默认 email，自动兼容 mail / emailAddress 与常见 URN）',
  'security.saml_attr_name': 'SAML 断言中承载显示姓名的属性名（默认 displayName，自动兼容 name / cn 等）',
  'security.scim_enabled':
    '开启后允许 IdP 通过 /scim/v2/* 自动供应管理员用户与分组（映射为角色）；必须同时配置至少 16 位的 Bearer Token 才会生效',
  'security.scim_token':
    'SCIM 2.0 静态 Bearer Token（至少 16 位随机字符串）；IdP 以 Authorization: Bearer <token> 调用。保存后不再明文显示',
  'security.scim_default_role': 'SCIM 新建用户时授予的默认角色名：viewer（只读）/ operator（运营）/ admin（管理员）',
  'shorturl.allow_custom_code': '关闭后，所有自定义短码的请求都会被拒绝',
  'shorturl.default_expire_days': '新建短链未指定有效期时采用的默认值',
  'shorturl.anon_rate_max': '同一 IP 在统计窗口内可匿名创建的最大次数',
  'shorturl.anon_rate_window': '匿名创建次数统计窗口的长度（秒）',
  'shorturl.require_registration': '开启后，匿名访客需要注册或登录后才能创建短链',
  'short_url.allowed_expire_days': '新建短链时可选择的有效期天数列表',
  'short_url.cache_ttl': '短链跳转缓存的保存时长（秒）',
  'short_url.min_custom_length': '自定义短码允许的最短长度',
  'short_url.max_custom_length': '自定义短码允许的最长长度',
  'batch.max_urls': '单次批量生成允许提交的最大链接条数',
  'member.api_rate_max': '单个会员在窗口内可请求会员接口的最大次数（0 为不限）',
  'member.api_rate_window': '会员接口限流统计窗口的长度（秒）',
  'member.max_links': '每位会员可持有的有效短链数量上限（0 为不限）',
  'member.batch_requires_verified': '开启后，会员需先验证邮箱才能批量生成短链',
  'rate_limit.single_max': '单个来源在窗口内可创建短链的最大次数',
  'rate_limit.single_window': '单条创建限流统计窗口的长度（秒）',
  'rate_limit.batch_max': '单个来源在窗口内可批量创建的最大条数',
  'rate_limit.batch_window': '批量创建限流统计窗口的长度（秒）',
  'analytics.audit_log_retention_days': '操作审计记录的保留天数，过期后由清理任务删除',
  'analytics.click_logs_retention_days': '点击明细的保留天数，过期后由清理任务删除',
  'analytics.filter_bots':
    '开启后，搜索引擎爬虫、链接预览、监控探针与无头浏览器访问只留明细不计数，避免污染统计或耗尽一次性短链额度',
  'analytics.ip_storage_mode':
    '访问明细里保存的访客 IP 方式：截断网段只保留 IPv4 /24、IPv6 /48 前缀（推荐）；完整保存可还原精确地址；哈希伪匿名不可还原；不保存最彻底',
  'analytics.stats_hourly_retention_days': '按小时汇总的统计数据保留天数',
  'stats.click_log_retention_days': '点击日志的保留天数',
  'ssrf.enabled': '开启后会在创建短链时拦截内网地址与云元数据地址'
}

const GROUP_LABELS: Record<string, string> = {
  site: '站点信息',
  seo: 'SEO 与分享',
  smtp: '邮件推送',
  sms: '短信服务',
  shorturl: '短链规则',
  batch: '批量生成',
  member: '会员与接口',
  security: '安全与访问',
  rate_limit: '限流策略',
  analytics: '数据与日志',
  cache: '缓存',
  notify: '通知',
  storage: '存储',
  other: '其他设置'
}

const GROUP_ORDER = [
  'site',
  'seo',
  'smtp',
  'sms',
  'shorturl',
  'batch',
  'member',
  'security',
  'rate_limit',
  'analytics',
  'cache',
  'notify',
  'storage',
  'other'
]

const GROUP_ALIAS: Record<string, string> = {
  short_url: 'shorturl',
  ssrf: 'security',
  stats: 'analytics'
}

function groupOf(key: string): string {
  const prefix = key.includes('.') ? key.split('.')[0] : 'other'
  return GROUP_ALIAS[prefix] ?? (GROUP_LABELS[prefix] ? prefix : 'other')
}

/** 敏感配置项：后端只回显掩码，编辑框留空表示保持原值，只有填入新内容才视为修改 */
const SECRET_KEYS = new Set(['smtp.password', 'sms.password', 'security.scim_token'])
const SECRET_MASK = '******'

function originValue(c: ConfigItem): string {
  return SECRET_KEYS.has(c.config_key) && c.config_value === SECRET_MASK ? '' : c.config_value
}

/** 长文本配置项：用多行输入避免 SEO 描述/关键词在单行里截断 */
const LONG_TEXT_KEYS = new Set([
  'seo.description',
  'seo.keywords',
  'seo.og_description',
  'site.copyright',
  'security.saml_idp_metadata_xml'
])

/** 取值有限的配置项渲染为下拉框（值 -> 展示文案） */
const ENUM_OPTIONS: Record<string, { value: string; label: string }[]> = {
  'shorturl.default_expire_days': [
    { value: '0', label: '永久有效' },
    { value: '1', label: '1 天' },
    { value: '7', label: '7 天' },
    { value: '30', label: '30 天' },
    { value: '365', label: '1 年' }
  ],
  'seo.twitter_card': [
    { value: 'summary_large_image', label: '大图卡片' },
    { value: 'summary', label: '摘要卡片' }
  ],
  'analytics.ip_storage_mode': [
    { value: 'truncate', label: '截断网段（推荐）' },
    { value: 'full', label: '完整保存' },
    { value: 'hash', label: '哈希伪匿名' },
    { value: 'none', label: '不保存' }
  ],
  'member.registration_mode': [
    { value: 'email', label: '仅邮箱注册' },
    { value: 'both', label: '邮箱或手机号均可' },
    { value: 'phone', label: '强制手机号注册' }
  ]
}

/** 运维操作：手动触发后端定时任务（与「系统监控」页同一套任务） */
const OPS_TASKS: { name: string; label: string; hint: string; danger?: boolean }[] = [
  { name: 'mark_expired', label: '标记过期短链', hint: '扫描到期链接并置为过期状态' },
  { name: 'reconcile_dual_write', label: '双写对账', hint: '合并 PHP 前台与后台的短链数据' },
  { name: 'reconcile_clicks', label: '点击数校准', hint: '双向校准两表的点击计数' },
  { name: 'cleanup_click_logs', label: '清理过期点击日志', hint: '删除超出保留期的点击明细', danger: true },
  { name: 'remind_expiring', label: '发送到期提醒', hint: '给临期链接的属主发送提醒（需邮件服务）' },
  { name: 'ensure_partitions', label: '补齐日志分区', hint: '创建缺失的月度日志分区（幂等）' },
  {
    name: 'scan_violations_deep',
    label: '违规深度扫描',
    hint: '抓取短链目标页正文，关键词命中写入违规审核队列（不自动封禁）'
  },
  {
    name: 'cleanup_audit_logs',
    label: '清理过期审计日志',
    hint: '按「审计日志保留天数」删除过期审计记录',
    danger: true
  }
]
const runningTask = ref('')

async function handleRunTask(task: (typeof OPS_TASKS)[number]) {
  try {
    await ElMessageBox.confirm(
      `确定立即执行「${task.label}」吗？${task.hint}。该操作同步执行，大数据量时可能耗时较长。`,
      '运维操作确认',
      { type: task.danger ? 'warning' : 'info', confirmButtonText: '执行', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  runningTask.value = task.name
  try {
    const res = await runTask(task.name)
    ElMessage.success(res.ran ? `「${task.label}」执行完成` : `「${task.label}」本次无需处理`)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '任务执行失败')
  } finally {
    runningTask.value = ''
  }
}

interface ConfigGroup {
  key: string
  label: string
  items: ConfigItem[]
}

/** 读取配置项的界面名称；未知项回退到说明文案，不暴露内部键名 */
function labelOf(item: ConfigItem): string {
  if (CONFIG_LABELS[item.config_key]) return CONFIG_LABELS[item.config_key]
  const desc = (item.description || '').trim()
  if (desc) return desc.split(/[：:（(，,。;；]/)[0].slice(0, 18) || '未命名设置'
  return '未命名设置'
}

/** 配置说明里可能引用内部键名（如「沿用 seo.description」），展示前替换成中文名称 */
const CONFIG_KEY_PATTERN = new RegExp(
  '(' +
    Object.keys(CONFIG_LABELS)
      .sort((a, b) => b.length - a.length)
      .map((k) => k.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
      .join('|') +
    ')',
  'g'
)

function descriptionOf(item: ConfigItem): string {
  if (CONFIG_DESCRIPTIONS[item.config_key]) return CONFIG_DESCRIPTIONS[item.config_key]
  const raw = (item.description || '').trim()
  if (!raw) return ''
  return raw.replace(CONFIG_KEY_PATTERN, (k) => `「${CONFIG_LABELS[k] ?? '相关设置'}」`)
}

/** 历史记录只有键名：同样翻译为界面名称，未知项统一显示为「其他设置」 */
function labelOfKey(key: string): string {
  if (CONFIG_LABELS[key]) return CONFIG_LABELS[key]
  const item = configs.value.find((c) => c.config_key === key)
  return item ? labelOf(item) : '其他设置'
}

/** 历史值展示：布尔值转为可读状态，空值显示为「未设置」 */
function displayValue(key: string, value: string | null | undefined): string {
  const v = value ?? ''
  if (v === '') return '未设置'
  const item = configs.value.find((c) => c.config_key === key)
  if (item?.value_type === 'bool') return ['true', '1'].includes(v) ? '已开启' : '已关闭'
  return v
}

function isEnabled(value: string | undefined): boolean {
  return ['true', '1'].includes(value ?? '')
}

const groups = computed<ConfigGroup[]>(() => {
  const q = configQuery.value.trim().toLowerCase()
  const map = new Map<string, ConfigItem[]>()
  for (const c of configs.value) {
    if (q) {
      const hay = `${labelOf(c)} ${c.description || ''} ${c.config_key}`.toLowerCase()
      if (!hay.includes(q)) continue
    }
    const gk = groupOf(c.config_key)
    const arr = map.get(gk) ?? []
    arr.push(c)
    map.set(gk, arr)
  }
  const keys = [...map.keys()].sort((a, b) => {
    const ia = GROUP_ORDER.indexOf(a)
    const ib = GROUP_ORDER.indexOf(b)
    return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
  })
  return keys.map((k) => ({
    key: k,
    label: GROUP_LABELS[k] ?? '其他设置',
    items: map.get(k)!
  }))
})

const matchedCount = computed(() => groups.value.reduce((sum, g) => sum + g.items.length, 0))
const dirtyCount = computed(() => dirtyKeys.value.size)

async function loadConfigs() {
  loading.value = true
  try {
    const res = await getAllConfigs()
    configs.value = Array.isArray(res) ? res : ((res as unknown as { list: ConfigItem[] })?.list ?? [])
    const buf: Record<string, string> = {}
    for (const c of configs.value) buf[c.config_key] = originValue(c)
    edits.value = buf
    dirtyKeys.value = new Set()
    initialized.value = true
  } catch (err) {
    configs.value = []
    ElMessage.error(err instanceof Error ? err.message : '加载配置失败')
  } finally {
    loading.value = false
  }
}

function onEdit(key: string, value: string) {
  const item = configs.value.find((c) => c.config_key === key)
  const origin = item ? originValue(item) : ''
  const next = new Set(dirtyKeys.value)
  if (origin !== value) next.add(key)
  else next.delete(key)
  dirtyKeys.value = next
}

function isDirty(key: string): boolean {
  return dirtyKeys.value.has(key)
}

function validateValue(item: ConfigItem, value: string): string | null {
  const name = `「${labelOf(item)}」`
  if (item.value_type === 'int' && value !== '' && !/^-?\d+$/.test(value)) {
    return `${name}需要填写整数`
  }
  if (item.value_type === 'bool' && !['true', 'false', '0', '1'].includes(value)) {
    return `${name}需要选择开启或关闭`
  }
  if (item.value_type === 'json' && value.trim()) {
    try {
      JSON.parse(value)
    } catch {
      return `${name}格式不正确，请检查后重试`
    }
  }
  return null
}

async function handleSave() {
  if (!dirtyCount.value) {
    ElMessage.info('没有需要保存的修改')
    return
  }

  // 类型校验
  for (const key of dirtyKeys.value) {
    const item = configs.value.find((c) => c.config_key === key)
    if (!item) continue
    const err = validateValue(item, edits.value[key] ?? '')
    if (err) {
      ElMessage.error(err)
      return
    }
  }

  saving.value = true
  try {
    const items = [...dirtyKeys.value].map((key) => ({
      config_key: key,
      config_value: edits.value[key] ?? ''
    }))
    await batchUpdateConfigs(items)
    ElMessage.success(`已保存 ${items.length} 项设置`)
    loadConfigs()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存配置失败')
  } finally {
    saving.value = false
  }
}

function resetAll() {
  const buf: Record<string, string> = {}
  for (const c of configs.value) buf[c.config_key] = originValue(c)
  edits.value = buf
  dirtyKeys.value = new Set()
  ElMessage.info('已放弃未保存的修改')
}

/* ---------------- 邮件推送状态与测试发信 ---------------- */
const testMailTo = ref('')
const sendingTestMail = ref(false)
const testMailResult = ref<{ ok: boolean; text: string } | null>(null)

const mailConfig = computed(() => {
  const get = (key: string) => (configs.value.find((c) => c.config_key === key)?.config_value ?? '').trim()
  const off = ['false', '0', 'off', 'no']
  const enabled = !off.includes(get('smtp.enabled').toLowerCase())
  const ssl = !off.includes((get('smtp.ssl') || 'true').toLowerCase())
  const host = get('smtp.host')
  const port = get('smtp.port') || '465'
  const user = get('smtp.user')
  const password = get('smtp.password')
  const from = get('smtp.from') || user
  return { enabled, ssl, host, port, user, from, configured: enabled && !!host && !!user && !!password }
})

const mailState = computed(() => {
  const c = mailConfig.value
  if (!c.host) {
    return {
      tone: 'off',
      label: '未配置',
      detail: '填写下方「邮件推送」分组的服务器地址、发信邮箱与密码并保存后即可启用'
    }
  }
  if (!c.enabled) {
    return { tone: 'off', label: '已停用', detail: `服务器 ${c.host}:${c.port} · 邮件推送开关已关闭` }
  }
  if (!c.configured) {
    return { tone: 'warn', label: '配置不完整', detail: `服务器 ${c.host}:${c.port} · 请补全发信邮箱账号与密码` }
  }
  const tls = c.ssl ? 'SSL 加密' : '自动 STARTTLS'
  return {
    tone: 'on',
    label: '已启用',
    detail: `服务器 ${c.host}:${c.port} · ${tls} · 发信邮箱 ${c.user}${c.from && c.from !== c.user ? ` · 发件人 ${c.from}` : ''}`
  }
})

const hasDirtyMail = computed(() => [...dirtyKeys.value].some((k) => k.startsWith('smtp.')))

async function handleSendTestMail() {
  const to = testMailTo.value.trim()
  sendingTestMail.value = true
  testMailResult.value = null
  try {
    const res = await sendTestMail(to)
    const text = `测试邮件已发送至 ${res.to}，请查收收件箱（也请留意垃圾邮件箱）。`
    testMailResult.value = { ok: true, text }
    ElMessage.success('测试邮件已发送')
  } catch (err) {
    const text = err instanceof Error ? err.message : '测试邮件发送失败'
    testMailResult.value = { ok: false, text }
    ElMessage.error(text)
  } finally {
    sendingTestMail.value = false
  }
}

/* ---------------- 变更历史与回滚 ---------------- */
const history = ref<ConfigHistoryItem[]>([])
const historyLoading = ref(false)
const rollingBack = ref<number | null>(null)

async function loadHistory() {
  historyLoading.value = true
  try {
    history.value = await getConfigHistory(50)
  } catch (err) {
    history.value = []
    ElMessage.error(err instanceof Error ? err.message : '加载变更历史失败')
  } finally {
    historyLoading.value = false
  }
}

async function handleRollback(row: ConfigHistoryItem) {
  try {
    await confirmDanger(
      `确定将「${labelOfKey(row.config_key)}」恢复到 ${dayjs(row.created_at).format('YYYY-MM-DD HH:mm')} 修改前的值吗？恢复后会立即生效，并记录一条新的变更历史。`,
      '恢复设置确认',
      { confirmButtonText: '确认恢复' }
    )
  } catch {
    return
  }
  rollingBack.value = row.id
  try {
    await rollbackConfig(row.id)
    ElMessage.success(`「${labelOfKey(row.config_key)}」已恢复`)
    await Promise.all([loadConfigs(), loadHistory()])
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '回滚失败')
  } finally {
    rollingBack.value = null
  }
}

onMounted(() => {
  loadConfigs()
  loadHistory()
})
</script>

<template>
  <div class="app-page config-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">系统配置</h1>
        <p class="app-page__desc">调整站点信息、SEO、短链规则与安全策略；修改后点击「保存更改」立即生效。</p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" @click="loadConfigs">刷新</el-button>
        <el-button :disabled="!dirtyCount" @click="resetAll">放弃修改</el-button>
        <el-button type="primary" :icon="Check" :loading="saving" :disabled="!dirtyCount" @click="handleSave">
          保存更改<span v-if="dirtyCount" class="save-count">{{ dirtyCount }}</span>
        </el-button>
      </div>
    </div>

    <el-tabs class="config-tabs">
      <el-tab-pane label="参数配置">
        <div class="config-toolbar">
          <el-input
            v-model="configQuery"
            class="config-search"
            placeholder="搜索设置项…"
            clearable
            :prefix-icon="Search"
            aria-label="搜索设置项"
          />
          <span class="config-count">
            共 {{ configs.length }} 项
            <template v-if="configQuery.trim()">，找到 {{ matchedCount }} 项</template>
          </span>
        </div>

        <!-- 邮件推送状态与测试发信：使用已保存的配置发送一封探测邮件 -->
        <div class="mail-test-card app-card app-card--content" aria-label="邮件推送测试">
          <div class="mail-test-card__info">
            <div class="mail-test-card__title-row">
              <h2 class="mail-test-card__title">邮件推送</h2>
              <span class="mail-status" :class="`mail-status--${mailState.tone}`">{{ mailState.label }}</span>
            </div>
            <p class="mail-test-card__meta">{{ mailState.detail }}</p>
            <p v-if="hasDirtyMail" class="mail-test-card__hint">
              邮件设置有未保存的修改，请先点击「保存更改」后再发送测试邮件。
            </p>
          </div>
          <div class="mail-test-card__form">
            <el-input
              v-model="testMailTo"
              class="mail-test-card__input"
              :placeholder="`收件邮箱（留空发给 ${mailConfig.from || '发信邮箱'}）`"
              aria-label="测试邮件收件邮箱"
              clearable
            />
            <el-button
              type="primary"
              plain
              :loading="sendingTestMail"
              :disabled="hasDirtyMail"
              @click="handleSendTestMail"
            >
              发送测试邮件
            </el-button>
          </div>
          <p
            v-if="testMailResult"
            class="mail-test-card__result"
            :class="`mail-test-card__result--${testMailResult.ok ? 'ok' : 'fail'}`"
            role="status"
          >
            {{ testMailResult.text }}
          </p>
        </div>

        <!-- 首屏骨架：卡片占位与真实 .config-group 同尺寸，避免 CLS -->
        <div v-if="showSkeleton" class="config-groups">
          <CardSkeleton v-for="i in 3" :key="`sk-${i}`" class="config-group app-card" :lines="4" />
        </div>
        <div v-else class="config-groups">
          <el-empty v-if="!groups.length" :description="configQuery.trim() ? '没有找到匹配的设置项' : '暂无可配置项'" />

          <section v-for="(group, gi) in groups" :key="group.key" class="config-group app-card">
            <header class="config-group__head">
              <h2 class="config-group__title">{{ group.label }}</h2>
              <span class="config-group__count">{{ group.items.length }} 项</span>
            </header>

            <div class="config-rows">
              <div
                v-for="(item, idx) in group.items"
                :key="item.config_key"
                class="config-row"
                :class="{ 'config-row--dirty': isDirty(item.config_key) }"
              >
                <div class="config-row__meta">
                  <label class="config-row__label" :for="`cfg-field-${gi}-${idx}`">
                    <span>{{ labelOf(item) }}</span>
                    <span v-if="isDirty(item.config_key)" class="config-row__dirty">未保存</span>
                    <span v-if="item.is_public === 1" class="config-row__badge">前台展示</span>
                  </label>
                  <p v-if="descriptionOf(item)" class="config-row__desc">{{ descriptionOf(item) }}</p>
                </div>
                <div class="config-row__input">
                  <template v-if="ENUM_OPTIONS[item.config_key]">
                    <el-select
                      :id="`cfg-field-${gi}-${idx}`"
                      :model-value="edits[item.config_key]"
                      :aria-label="`${labelOf(item)} 设置值`"
                      @change="
                        (v: unknown) => {
                          edits[item.config_key] = String(v)
                          onEdit(item.config_key, String(v))
                        }
                      "
                    >
                      <el-option
                        v-for="o in ENUM_OPTIONS[item.config_key]"
                        :key="o.value"
                        :value="o.value"
                        :label="o.label"
                      />
                    </el-select>
                  </template>
                  <template v-else-if="item.value_type === 'bool'">
                    <div class="config-switch">
                      <el-switch
                        :id="`cfg-field-${gi}-${idx}`"
                        :model-value="isEnabled(edits[item.config_key])"
                        :aria-label="`${labelOf(item)} 开关`"
                        @change="
                          (v: string | number | boolean) => {
                            const s = String(v)
                            edits[item.config_key] = s
                            onEdit(item.config_key, s)
                          }
                        "
                      />
                      <span class="config-switch__text">{{
                        isEnabled(edits[item.config_key]) ? '已开启' : '已关闭'
                      }}</span>
                    </div>
                  </template>
                  <template v-else-if="SECRET_KEYS.has(item.config_key)">
                    <el-input
                      :id="`cfg-field-${gi}-${idx}`"
                      v-model="edits[item.config_key]"
                      type="password"
                      show-password
                      autocomplete="new-password"
                      :placeholder="
                        item.config_value === SECRET_MASK
                          ? '已保存，留空表示不修改；如需更换请填写新密码'
                          : '填写邮箱密码或客户端授权码'
                      "
                      :aria-label="`${labelOf(item)} 设置值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    />
                  </template>
                  <template v-else-if="item.value_type === 'json'">
                    <el-input
                      :id="`cfg-field-${gi}-${idx}`"
                      v-model="edits[item.config_key]"
                      type="textarea"
                      :rows="3"
                      class="config-json"
                      placeholder="请填写合法的 JSON 数据"
                      :aria-label="`${labelOf(item)} 设置值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    />
                  </template>
                  <template v-else-if="LONG_TEXT_KEYS.has(item.config_key)">
                    <el-input
                      :id="`cfg-field-${gi}-${idx}`"
                      v-model="edits[item.config_key]"
                      type="textarea"
                      :rows="2"
                      resize="vertical"
                      :placeholder="descriptionOf(item) || '未设置'"
                      :aria-label="`${labelOf(item)} 设置值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    />
                  </template>
                  <template v-else>
                    <el-input
                      :id="`cfg-field-${gi}-${idx}`"
                      v-model="edits[item.config_key]"
                      :inputmode="item.value_type === 'int' ? 'numeric' : 'text'"
                      placeholder="未设置"
                      :aria-label="`${labelOf(item)} 设置值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    />
                  </template>
                </div>
              </div>
            </div>
          </section>
        </div>
      </el-tab-pane>

      <el-tab-pane label="变更历史">
        <div class="app-card history-card">
          <div class="history-head">
            <div>
              <h2 class="history-title">最近 50 条变更记录</h2>
              <p class="history-sub">记录每次保存修改的设置项与修改前后内容；敏感设置已脱敏，恢复操作会立即生效。</p>
            </div>
            <el-button :icon="Clock" :loading="historyLoading" @click="loadHistory">刷新记录</el-button>
          </div>
          <el-table v-if="!isMobile" v-loading="historyLoading" :data="history" row-key="id" stripe>
            <el-table-column label="设置项" min-width="200">
              <template #default="{ row }">
                <span class="history-name">{{ labelOfKey(row.config_key) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="修改时间" width="170">
              <template #default="{ row }">
                <span class="history-time">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm:ss') }}</span>
              </template>
            </el-table-column>
            <el-table-column label="修改前" min-width="160">
              <template #default="{ row }">
                <span class="history-val">{{ displayValue(row.config_key, row.old_value) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="修改后" min-width="160">
              <template #default="{ row }">
                <span class="history-val history-val--new">{{ displayValue(row.config_key, row.new_value) }}</span>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="110" align="center">
              <template #default="{ row }">
                <el-button
                  size="small"
                  plain
                  :loading="rollingBack === row.id"
                  @click="handleRollback(row as ConfigHistoryItem)"
                  >恢复此值</el-button
                >
              </template>
            </el-table-column>
            <template #empty>
              <el-empty description="暂无配置变更记录" :image-size="70" />
            </template>
          </el-table>

          <!-- 移动端卡片（≤640px）：逐条配置变更 + 恢复操作 -->
          <div
            v-if="isMobile"
            v-loading="historyLoading"
            class="mobile-cards history-mobile"
            aria-label="配置变更记录卡片列表"
          >
            <TableSkeleton v-if="historyLoading && !history.length" :rows="3" :widths="['100%']" />
            <template v-else>
              <div v-for="row in history" :key="row.id" class="mobile-card history-item">
                <div class="mobile-card__head">
                  <span class="history-name">{{ labelOfKey(row.config_key) }}</span>
                  <span class="spacer"></span>
                  <span class="history-time">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm:ss') }}</span>
                </div>
                <div class="mobile-card__meta history-diff">
                  <div>
                    <span class="history-label">修改前</span
                    ><span class="history-val">{{ displayValue(row.config_key, row.old_value) }}</span>
                  </div>
                  <div>
                    <span class="history-label">修改后</span
                    ><span class="history-val">{{ displayValue(row.config_key, row.new_value) }}</span>
                  </div>
                </div>
                <div class="mobile-card__ops">
                  <el-button
                    size="small"
                    plain
                    :loading="rollingBack === row.id"
                    @click="handleRollback(row as ConfigHistoryItem)"
                    >恢复此值</el-button
                  >
                </div>
              </div>
              <el-empty v-if="!historyLoading && !history.length" description="暂无配置变更记录" :image-size="70" />
            </template>
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="运维操作">
        <p class="ops-hint">
          以下操作与「系统监控」页的定时任务同源，点击后<strong>立即执行一次</strong>；带「谨慎操作」标记的任务会删除历史数据，请确认后执行。
        </p>
        <div class="ops-grid">
          <div
            v-for="task in OPS_TASKS"
            :key="task.name"
            class="ops-card app-card"
            :class="{ 'ops-card--danger': task.danger }"
          >
            <div class="ops-card__head">
              <el-icon class="ops-card__icon"><Operation /></el-icon>
              <strong>{{ task.label }}</strong>
              <span v-if="task.danger" class="ops-danger-tag">谨慎操作</span>
            </div>
            <p class="ops-card__hint">{{ task.hint }}</p>
            <el-button
              size="small"
              :type="task.danger ? 'danger' : 'primary'"
              plain
              :loading="runningTask === task.name"
              @click="handleRunTask(task)"
            >
              立即执行
            </el-button>
          </div>
        </div>
      </el-tab-pane>
    </el-tabs>
  </div>
</template>

<style scoped>
.head-actions {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
}

.save-count {
  display: inline-grid;
  place-items: center;
  min-width: 20px;
  height: 20px;
  margin-left: 8px;
  padding: 0 6px;
  border-radius: 999px;
  background: rgba(255, 255, 255, 0.22);
  font-size: 11px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}

.config-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 14px;
  flex-wrap: wrap;
}

/* ---------------- 邮件推送状态与测试发信 ---------------- */
.mail-test-card {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 18px;
  margin-bottom: 14px;
}

.mail-test-card__info {
  flex: 1 1 280px;
  min-width: 0;
}

.mail-test-card__title-row {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
}

.mail-test-card__title {
  margin: 0;
  font-size: 14px;
  font-weight: 700;
  color: var(--dwz-text);
}

.mail-status {
  padding: 1px 9px;
  border-radius: 999px;
  border: 1px solid transparent;
  font-size: 11px;
  font-weight: 650;
  line-height: 1.7;
  white-space: nowrap;
}

.mail-status--on {
  background: var(--dwz-good-soft);
  color: var(--dwz-good);
  border-color: color-mix(in srgb, var(--dwz-good) 22%, transparent);
}

.mail-status--warn {
  background: var(--dwz-warn-soft);
  color: var(--dwz-warn);
  border-color: var(--dwz-warn-line);
}

.mail-status--off {
  background: var(--dwz-surface-2);
  color: var(--dwz-text-dim-strong);
  border-color: var(--dwz-line);
}

.mail-test-card__meta {
  margin: 4px 0 0;
  font-size: 12px;
  line-height: 1.55;
  color: var(--dwz-text-dim);
  overflow-wrap: anywhere;
}

.mail-test-card__hint {
  margin: 4px 0 0;
  font-size: 12px;
  color: var(--dwz-warn);
}

.mail-test-card__form {
  display: flex;
  flex: 1 1 340px;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.mail-test-card__input {
  flex: 1 1 200px;
  min-width: 0;
}

.mail-test-card__result {
  flex-basis: 100%;
  margin: 0;
  padding: 8px 12px;
  border-radius: 8px;
  font-size: 12.5px;
  line-height: 1.5;
  overflow-wrap: anywhere;
}

.mail-test-card__result--ok {
  background: var(--dwz-good-soft);
  color: var(--dwz-good);
}

.mail-test-card__result--fail {
  background: var(--dwz-bad-soft);
  color: var(--dwz-bad);
}

.config-search {
  max-width: 320px;
  flex: 1 1 240px;
}

.config-count {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.config-groups {
  display: flex;
  flex-direction: column;
  gap: 14px;
}

.config-group {
  overflow: hidden;
}

.config-group__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
  border-bottom: 1px solid var(--dwz-line);
  background: var(--dwz-surface-2);
}

.config-group__title {
  margin: 0;
  font-size: 14.5px;
  font-weight: 700;
  color: var(--dwz-text);
}

.config-group__count {
  font-size: 12px;
  color: var(--dwz-text-dim);
  white-space: nowrap;
}

.config-rows {
  display: flex;
  flex-direction: column;
}

.config-row {
  display: grid;
  grid-template-columns: minmax(220px, 330px) minmax(0, 1fr);
  gap: 14px 32px;
  align-items: start;
  padding: 16px 20px;
  border-bottom: 1px solid var(--dwz-line);
  transition: background-color 0.15s ease;
  position: relative;
}

.config-row:last-child {
  border-bottom: none;
}

.config-row:hover {
  background: color-mix(in srgb, var(--dwz-ink) 2%, transparent);
}

.config-row--dirty {
  background: color-mix(in srgb, var(--dwz-warn) 5%, transparent);
}

.config-row--dirty::before {
  content: '';
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 3px;
  background: var(--dwz-warn);
}

.config-row__meta {
  min-width: 0;
}

.config-row__label {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 13.5px;
  font-weight: 650;
  color: var(--dwz-text);
  line-height: 1.4;
}

.config-row__dirty {
  font-size: 11px;
  font-weight: 600;
  color: var(--dwz-warn);
}

.config-row__badge {
  padding: 1px 8px;
  border-radius: 999px;
  border: 1px solid var(--dwz-line);
  background: var(--dwz-surface);
  color: var(--dwz-text-dim-strong);
  font-size: 11px;
  font-weight: 500;
  line-height: 1.6;
}

.config-row__desc {
  margin: 5px 0 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
  line-height: 1.55;
  overflow-wrap: anywhere;
}

.config-row__input {
  min-width: 0;
  max-width: 640px;
}

.config-row__input :deep(.el-textarea__inner),
.config-row__input :deep(.el-input__wrapper) {
  font-size: 13px;
}

.config-switch {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 32px;
}

.config-switch__text {
  font-size: 13px;
  color: var(--dwz-text-dim);
}

.config-tabs {
  margin-top: 4px;
}

/* ---------------- 变更历史 ---------------- */
.history-card {
  padding: 20px 22px;
}

.history-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 14px;
}

.history-title {
  margin: 0 0 4px;
  font-size: 15px;
  font-weight: 700;
  color: var(--dwz-text);
}

.history-sub {
  margin: 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
  line-height: 1.5;
}

.history-name {
  font-size: 13px;
  font-weight: 600;
  color: var(--dwz-text);
}

.history-time {
  font-size: 12px;
  color: var(--dwz-text-dim);
  font-variant-numeric: tabular-nums;
}

.history-val {
  font-size: 12.5px;
  color: var(--dwz-text-dim-strong);
  overflow-wrap: anywhere;
}

.history-val--new {
  color: var(--dwz-text);
  font-weight: 500;
}

.history-label {
  display: inline-block;
  min-width: 48px;
  margin-right: 6px;
  color: var(--dwz-text-dim);
}

/* ---------------- 运维操作 ---------------- */
.ops-hint {
  margin: 0 0 14px;
  font-size: 13px;
  color: var(--dwz-text-dim);
  line-height: 1.6;
}

.ops-danger-tag {
  padding: 1px 8px;
  border-radius: 999px;
  background: var(--dwz-bad-soft);
  color: var(--dwz-bad);
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

.ops-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 14px;
}

.ops-card {
  padding: 16px 18px;
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
}

.ops-card--danger {
  border-color: color-mix(in srgb, var(--dwz-bad) 28%, var(--dwz-line));
}

.ops-card__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  font-size: 13.5px;
  color: var(--dwz-text);
}

.ops-card__icon {
  color: var(--dwz-text-dim);
}

.ops-card__hint {
  margin: 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
  line-height: 1.55;
  flex: 1;
}

@media (max-width: 900px) {
  .config-row {
    grid-template-columns: 1fr;
    gap: 10px;
  }
}

@media (max-width: 640px) {
  .mail-test-card {
    padding: 14px;
  }

  .mail-test-card__form {
    flex-basis: 100%;
  }

  .config-group__head,
  .config-row {
    padding-left: 14px;
    padding-right: 14px;
  }

  .history-card {
    padding: 16px 14px;
  }

  .history-head {
    flex-direction: column;
    align-items: stretch;
  }

  .config-search {
    max-width: none;
    flex-basis: 100%;
  }
}
</style>
