<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import LinkStatsDialog, { type NormalizedStat } from '@/components/LinkStatsDialog.vue'
import LinkRulesDialog from '@/components/LinkRulesDialog.vue'
import QRCodeBatchDialog, { type QRBatchPayload } from '@/components/QRCodeBatchDialog.vue'
import SecurityPanel from '../components/SecurityPanel.vue'
import { Link, Refresh, Delete, CopyDocument, Sunny, Moon, ArrowDown } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { useThemeStore } from '@/stores/theme'
import { copyText } from '@/utils/clipboard'
import { useListPage } from '@/composables/useListPage'
import {
  fetchSession,
  getMyLinks,
  createLink,
  deleteLink,
  logout,
  changePassword,
  changeEmail,
  closeAccount,
  getLinkStats,
  updateLinkExpiry,
  updateLink,
  batchCreateLinks,
  getSummary,
  getOverview,
  exportLinksCsv,
  exportMemberLinkQRCodes,
  renewExpiring,
  batchOperateLinks,
  claimLinks,
  type ClaimLinkPayload,
  fetchTitle,
  importLinks,
  uploadMemberOGImage,
  listMemberLinkRules,
  saveMemberLinkRules,
  sendVerification,
  buildShortUrl,
  listActiveDomains,
  type ActiveDomain,
  type MemberLink,
  type MemberLinkUpdate,
  type LinkStat,
  type MemberBatchResult,
  type MemberSummary,
  type MemberOverview
} from '../api'

const themeStore = useThemeStore()
const activeTab = ref<'overview' | 'links' | 'data' | 'account'>('overview')

const overview = ref<MemberOverview | null>(null)
const overviewLoading = ref(false)
const overviewDays = ref<7 | 30>(7)

async function loadOverview() {
  overviewLoading.value = true
  try {
    overview.value = await getOverview(overviewDays.value)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载数据失败')
  } finally {
    overviewLoading.value = false
  }
}

function switchOverviewDays(days: 7 | 30) {
  if (overviewDays.value === days) return
  overviewDays.value = days
  loadOverview()
}

/** 趋势柱状图：以周期内最大值归一化高度 */
const trendMax = computed(() => {
  const t = overview.value?.trend ?? []
  return Math.max(1, ...t.map((p) => p.clicks))
})
function trendHeight(clicks: number): string {
  return `${Math.max(4, Math.round((clicks / trendMax.value) * 100))}%`
}

const router = useRouter()
const member = ref<any>(null)
const summary = ref<MemberSummary>({ total_links: 0, total_clicks: 0, month_new: 0 })
/** 单次批量上限：取后台 batch.max_urls（随 summary 下发），不要硬编码 100 */
const batchMax = computed(() => summary.value.batch_max_urls || 100)

/**
 * 列表骨架：分页 / 筛选 / 加载 / 竞态防护统一由 useListPage 提供，
 * 与管理台列表页保持同一套约定（关键字与状态进 URL，刷新后不丢）。
 * 会员端固定每页 20 条、不提供每页条数切换（与迁移前一致）。
 */
const list = useListPage<MemberLink>({
  immediate: false,
  perPage: 20,
  filters: { keyword: '', status: '', group: '' },
  fetcher: (params) =>
    getMyLinks(
      Number(params.page),
      Number(params.per_page),
      String(params.keyword ?? '').trim(),
      String(params.status ?? ''),
      String(params.group ?? '').trim()
    ).then((res) => {
      // 后端已按各行绑定的域名下发 short_url（#30）。这里只在缺失时退回同源拼接，
      // 不再无条件覆盖：覆盖会把绑定自有域名的短链显示成站点默认域名。
      return { list: res.list.map((l) => ({ ...l, short_url: l.short_url || buildShortUrl(l.uid) })), total: res.total }
    }),
  errorMessage: '加载失败',
  pagerLayout: ({ isTablet }) => (isTablet ? 'prev, pager, next' : 'total, prev, pager, next'),
  // P2-8：补每页条数切换与总数展示；窄屏只保留翻页，避免挤压表格
  pagerLayoutFull: ({ isTablet }) => (isTablet ? 'prev, pager, next' : 'total, sizes, prev, pager, next')
})

const { rows, total, loading, pagerLayoutFull, handleSizeChange } = list
const keyword = list.filterRef<string>('keyword')
const statusFilter = list.filterRef<string>('status')
const groupFilter = list.filterRef<string>('group')
const handleSearch = list.search
const handlePageChange = list.handlePageChange

const createForm = reactive({
  url: '',
  title: '',
  group_name: '',
  custom: '',
  expire_days: 0,
  domain_id: null as number | null,
  password: '',
  start_at: '',
  max_visits: '',
  // v1.24 增长能力：与管理台 / 公开 API 对齐
  forward_query: false,
  conv_track: false,
  og_title: '',
  og_description: '',
  og_image: ''
})
const showCreateOg = ref(false)
// P1-9：管理端配好的域名池，会员端也能选到；加载失败时提示「仅主域名」
const domains = ref<ActiveDomain[]>([])
const domainsLoaded = ref(false)
const creating = ref(false)

const expireOptions = [
  { label: '永久有效', value: 0 },
  { label: '1 天', value: 1 },
  { label: '7 天', value: 7 },
  { label: '30 天', value: 30 },
  { label: '1 年', value: 365 }
]

/** 列表刷新（重命名以免与 loadSummary 混淆） */
function load() {
  void list.load()
}

async function loadDomains() {
  try {
    domains.value = await listActiveDomains()
  } catch {
    domains.value = []
  } finally {
    domainsLoaded.value = true
  }
}

async function handleCreate() {
  if (!createForm.url.trim()) {
    ElMessage.warning('请输入目标网址')
    return
  }
  const visitsRaw = createForm.max_visits.trim()
  if (visitsRaw !== '' && (!/^\d+$/.test(visitsRaw) || Number(visitsRaw) < 1 || Number(visitsRaw) > 1000000)) {
    ElMessage.warning('最大访问次数需为 1-1000000 的整数')
    return
  }
  creating.value = true
  try {
    const created = await createLink(
      createForm.url.trim(),
      createForm.custom.trim(),
      createForm.expire_days,
      createForm.title.trim(),
      createForm.domain_id,
      createForm.password.trim(),
      createForm.group_name.trim(),
      {
        startAt: createForm.start_at,
        maxVisits: visitsRaw ? Number(visitsRaw) : undefined,
        forwardQuery: createForm.forward_query,
        ogTitle: createForm.og_title.trim(),
        ogDescription: createForm.og_description.trim(),
        ogImage: createForm.og_image.trim(),
        convTrack: createForm.conv_track
      }
    )
    ElMessage.success('短链创建成功')
    createForm.url = ''
    createForm.title = ''
    createForm.custom = ''
    createForm.expire_days = 0
    createForm.domain_id = null
    createForm.password = ''
    createForm.group_name = ''
    createForm.start_at = ''
    createForm.max_visits = ''
    createForm.forward_query = false
    createForm.conv_track = false
    createForm.og_title = ''
    createForm.og_description = ''
    createForm.og_image = ''
    showCreateOg.value = false
    createdResult.value = created.short_url || buildShortUrl(created.uid)
    createdVisible.value = true
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '创建失败')
  } finally {
    creating.value = false
  }
}

const createdVisible = ref(false)
const createdResult = ref('')

/* ---------------- v1.24 增长能力：OG 图片本地上传与条件跳转规则 ---------------- */
const createOgUploading = ref(false)
const createOgFileInput = ref<HTMLInputElement | null>(null)
const editOgUploading = ref(false)
const editOgFileInput = ref<HTMLInputElement | null>(null)

function readImageAsDataURL(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result || ''))
    reader.onerror = () => reject(new Error('读取图片失败'))
    reader.readAsDataURL(file)
  })
}

/** 在浏览器本地读取并上传预览图片（≤512 KB，PNG / JPEG / WebP / GIF） */
async function uploadOGFile(file: File, target: 'create' | 'edit') {
  if (!file.type.startsWith('image/')) {
    ElMessage.warning('请选择 PNG / JPEG / WebP / GIF 图片')
    return
  }
  if (file.size > 512 * 1024) {
    ElMessage.warning('图片不能超过 512 KB')
    return
  }
  const busy = target === 'create' ? createOgUploading : editOgUploading
  busy.value = true
  try {
    const dataUrl = await readImageAsDataURL(file)
    const res = await uploadMemberOGImage(dataUrl)
    if (target === 'create') createForm.og_image = res.url
    else editForm.og_image = res.url
    ElMessage.success('预览图片已上传')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '图片上传失败')
  } finally {
    busy.value = false
  }
}

function onCreateOgFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void uploadOGFile(file, 'create')
}

function onEditOgFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (file) void uploadOGFile(file, 'edit')
}

const rulesVisible = ref(false)
const rulesLink = ref<MemberLink | null>(null)

function openRules(row: MemberLink) {
  rulesLink.value = row
  rulesVisible.value = true
}

const fetchingTitle = ref(false)
const verifying = ref(false)

async function handleSendVerification() {
  if (!member.value?.email) return
  verifying.value = true
  try {
    await sendVerification(member.value.email)
    ElMessage.success('验证邮件已发送，请查收邮箱')
  } catch (err) {
    ElMessage.warning(err instanceof Error ? err.message : '发送失败')
  } finally {
    verifying.value = false
  }
}

const importVisible = ref(false)
const importText = ref('')
const importing = ref(false)
const importResults = ref<MemberBatchResult[]>([])

function openImport() {
  importText.value = ''
  importResults.value = []
  importVisible.value = true
}

async function submitImport() {
  if (!importText.value.trim()) {
    ElMessage.warning('请输入 CSV 内容')
    return
  }
  importing.value = true
  importResults.value = []
  try {
    const res = await importLinks(importText.value)
    importResults.value = res.items
    const okCount = res.items.filter((r) => !r.error).length
    const failCount = res.items.length - okCount
    ElMessage.success(`导入成功 ${okCount} 条，失败 ${failCount} 条`)
    if (res.truncated) {
      // 后端单次最多处理固定行数，超出部分被跳过，必须显式告知用户，
      // 否则用户会误以为全部导入成功。
      ElMessage.warning(
        `单次最多处理 ${res.processed} 条，本次仅处理前 ${res.processed} 条，剩余 ${res.total_rows - res.processed} 条未导入，请分批提交`
      )
    }
    load()
    loadSummary()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '导入失败')
  } finally {
    importing.value = false
  }
}

async function handleFetchTitle() {
  const url = createForm.url.trim()
  if (!url) {
    ElMessage.warning('请先输入目标网址')
    return
  }
  fetchingTitle.value = true
  try {
    createForm.title = await fetchTitle(url)
    ElMessage.success('已获取标题')
  } catch (err) {
    ElMessage.warning(err instanceof Error ? err.message : '无法获取标题')
  } finally {
    fetchingTitle.value = false
  }
}

function handleMore(cmd: string, row: MemberLink) {
  if (cmd === 'edit') openEdit(row)
  else if (cmd === 'expiry') openExpiry(row)
  else if (cmd === 'qr') openQr(row.short_url || '')
  else if (cmd === 'stats') openStats(row.uid)
  else if (cmd === 'rules') openRules(row)
}

async function handleDelete(row: MemberLink) {
  try {
    await confirmDanger('确定删除该短链吗？删除后短码将立即失效，且此操作不可撤销。', '删除短链确认', {
      confirmButtonText: '删除短链'
    })
  } catch {
    return
  }
  try {
    const res = await deleteLink(row.id)
    // 本地已删除，但公共跳转库(wjoy_log)同步失败，需明确告知以免误判
    if (res?.public_sync_failed) {
      ElMessage.warning({
        message: `已从列表移除，但公共库(wjoy_log)同步失败，短码可能仍可访问，系统会在 30 分钟内自动补偿。`,
        duration: 6000
      })
    } else {
      ElMessage.success('已删除')
    }
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

async function copy(text: string) {
  try {
    // 复用全局降级实现：Clipboard API 不可用（HTTP 部署/内网/老浏览器）时
    // 自动回退 execCommand，避免非安全上下文下复制永久失败。
    await copyText(text)
    ElMessage.success('已复制')
  } catch {
    ElMessage.error('复制失败')
  }
}

const statsVisible = ref(false)
const statsLoading = ref(false)
const stats = ref<LinkStat | null>(null)

// 统计对象归一化（与共享 LinkStatsDialog 组件的 {label, clicks} 结构对齐）
const normalizedStats = computed<NormalizedStat | null>(() => {
  if (!stats.value) return null
  const s = stats.value
  return {
    total: s.total,
    trend: s.trend.map((t) => ({ label: t.date, clicks: t.clicks })),
    referrers: s.referrers.map((r) => ({ label: r.referrer, clicks: r.count })),
    referrer_types: (s.referrer_types ?? []).map((r) => ({ label: r.device, clicks: r.count })),
    devices: (s.devices ?? []).map((d) => ({ label: d.device, clicks: d.count })),
    browsers: (s.browsers ?? []).map((b) => ({ label: b.device, clicks: b.count })),
    countries: (s.countries ?? []).map((c) => ({ label: c.device, clicks: c.count }))
  }
})

async function openStats(uid: string) {
  statsVisible.value = true
  statsLoading.value = true
  stats.value = null
  try {
    stats.value = await getLinkStats(uid)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载统计失败')
  } finally {
    statsLoading.value = false
  }
}

const qrVisible = ref(false)
const qrUrl = ref('')
const qrBox = ref<HTMLElement>()

const expiryVisible = ref(false)
const expiryLink = ref<MemberLink | null>(null)
const expiryDays = ref(0)
const expirySaving = ref(false)

const editVisible = ref(false)
const editLink = ref<MemberLink | null>(null)
// expire_days 的 -1 表示「保持原有效期不变」，避免用户仅改标题时把有效期清空
const editForm = reactive({
  long_url: '',
  title: '',
  group_name: '',
  expire_days: -1,
  password_mode: 'keep' as 'keep' | 'set' | 'clear',
  password: '',
  forward_query: false,
  conv_track: false,
  og_title: '',
  og_description: '',
  og_image: ''
})
const editSaving = ref(false)

/** 把链接当前的 expire_at 换算成可选的有效期天数，无法精确匹配时返回 null */
function daysFromExpireAt(expireAt: string | null): number | null {
  if (!expireAt) return 0
  const diff = new Date(expireAt).getTime() - Date.now()
  if (diff <= 0) return 0
  const days = Math.round(diff / 86400000)
  return [1, 7, 30, 365].includes(days) ? days : null
}

async function openEdit(row: MemberLink) {
  editLink.value = row
  editForm.long_url = row.long_url
  editForm.title = row.title || ''
  editForm.group_name = row.group_name || ''
  // 回填当前有效期，而不是硬编码 0（否则保存会静默清空原有效期）
  editForm.expire_days = daysFromExpireAt(row.expire_at) ?? -1
  editForm.password_mode = 'keep'
  editForm.password = ''
  editForm.forward_query = Boolean(row.forward_query)
  editForm.conv_track = Boolean(row.conv_track)
  editForm.og_title = row.og_title || ''
  editForm.og_description = row.og_description || ''
  editForm.og_image = row.og_image || ''
  editVisible.value = true
}

async function saveEdit() {
  if (!editLink.value) return
  if (!editForm.long_url.trim()) {
    ElMessage.warning('请输入目标地址')
    return
  }
  if (editForm.password_mode === 'set' && !editForm.password.trim()) {
    ElMessage.warning('请输入新的访问密码')
    return
  }
  editSaving.value = true
  try {
    const payload: MemberLinkUpdate = {
      long_url: editForm.long_url.trim(),
      title: editForm.title.trim(),
      expire_days: editForm.expire_days < 0 ? undefined : editForm.expire_days,
      forward_query: editForm.forward_query,
      conv_track: editForm.conv_track,
      og_title: editForm.og_title.trim(),
      og_description: editForm.og_description.trim(),
      og_image: editForm.og_image.trim()
    }
    if (editForm.password_mode === 'set') payload.password = editForm.password.trim()
    else if (editForm.password_mode === 'clear') payload.password = ''
    await updateLink(editLink.value.id, payload)
    if ((editLink.value.group_name || '') !== editForm.group_name.trim()) {
      await batchOperateLinks([editLink.value.id], 'group', { group_name: editForm.group_name.trim() })
    }
    ElMessage.success('已更新')
    editVisible.value = false
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '更新失败')
  } finally {
    editSaving.value = false
  }
}

function openExpiry(row: MemberLink) {
  expiryLink.value = row
  expiryDays.value = 0 // 默认：永久有效
  expiryVisible.value = true
}

async function saveExpiry() {
  if (!expiryLink.value) return
  expirySaving.value = true
  try {
    const res = await updateLinkExpiry(expiryLink.value.id, expiryDays.value)
    // 本地已保存，但公共跳转库同步失败 → 短码可能仍按旧有效期工作
    if (res?.public_sync_failed) {
      ElMessage.warning({
        message: `有效期已保存，但公共库(wjoy_log)同步失败，短码可能仍按旧有效期访问，系统会在 30 分钟内自动补偿。`,
        duration: 6000
      })
    } else {
      ElMessage.success('有效期已更新')
    }
    expiryVisible.value = false
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '更新失败')
  } finally {
    expirySaving.value = false
  }
}

function isExpired(expireAt: string | null): boolean {
  return !!expireAt && new Date(expireAt).getTime() < Date.now()
}

function expiryDaysLeft(expireAt: string | null): number {
  if (!expireAt) return Infinity
  return Math.ceil((new Date(expireAt).getTime() - Date.now()) / 86400000)
}

function expiryLabel(expireAt: string | null): string {
  const days = expiryDaysLeft(expireAt)
  if (days <= 0) return '已过期'
  if (days <= 7) return `${days} 天后过期`
  return dayjs(expireAt).format('YYYY-MM-DD')
}

// P2-6：二维码尺寸与格式可选，并按短链语义命名下载文件
const qrSize = ref<320 | 640 | 1024>(320)
const qrFormat = ref<'png' | 'svg'>('png')
const qrSizeOptions = [
  { label: '小 320px', value: 320 as const },
  { label: '中 640px', value: 640 as const },
  { label: '大 1024px', value: 1024 as const }
]
const qrFileName = computed(() => qrUrl.value.replace(/^https?:\/\//, '').replace(/[^a-z0-9]/gi, '_') || 'qr')

async function renderQr(container: HTMLElement, url: string) {
  container.innerHTML = ''
  try {
    const QRCode = (await import('qrcode')).default
    if (qrFormat.value === 'svg') {
      const svg = await QRCode.toString(url, {
        type: 'svg',
        width: qrSize.value,
        margin: 1,
        errorCorrectionLevel: 'M'
      })
      container.innerHTML = svg
      return
    }
    const canvas = document.createElement('canvas')
    container.appendChild(canvas)
    await QRCode.toCanvas(canvas, url, {
      width: qrSize.value,
      margin: 1,
      errorCorrectionLevel: 'M'
    })
  } catch {
    container.innerHTML = '<p class="qr-error">二维码生成失败，请使用复制功能</p>'
  }
}

function openQr(url: string) {
  qrUrl.value = url
  qrVisible.value = true
  // 动态引入 qrcode 包渲染，避免依赖外部 /assets/qrcode.min.js（生产构建中不存在）
  requestAnimationFrame(() => {
    const el = qrBox.value
    if (!el) return
    void renderQr(el, url)
  })
}

// 尺寸/格式切换后重绘，避免用户以为切换没生效
function refreshQr() {
  if (!qrUrl.value || !qrBox.value) return
  void renderQr(qrBox.value, qrUrl.value)
}

function downloadQr() {
  const el = qrBox.value
  if (!el) return
  const canvas = el.querySelector('canvas')
  const svg = el.querySelector('svg')
  let href = ''
  if (qrFormat.value === 'svg' && svg) {
    href = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg.outerHTML)
  } else if (canvas) {
    href = canvas.toDataURL('image/png')
  }
  if (!href) {
    ElMessage.error('二维码尚未生成')
    return
  }
  const ext = qrFormat.value === 'svg' ? 'svg' : 'png'
  const a = document.createElement('a')
  a.href = href
  a.download = `qrcode-${qrFileName.value}.${ext}`
  document.body.appendChild(a)
  a.click()
  a.remove()
}

async function handleLogout() {
  await logout()
  router.push('/login')
}

async function refreshMember() {
  try {
    const { member: fresh } = await fetchSession()
    if (fresh) member.value = fresh
  } catch {
    /* ignore */
  }
}

// 账号设置：修改密码会提升 token_version 并让后端登出，成功后回登录页。
// 已开启两步验证的账号还需提供动态码或恢复码。
const passwordVisible = ref(false)
const passwordSaving = ref(false)
const passwordForm = reactive({ current: '', next: '', confirm: '', totp_code: '', recovery_code: '' })

function openPassword() {
  passwordForm.current = ''
  passwordForm.next = ''
  passwordForm.confirm = ''
  passwordForm.totp_code = ''
  passwordForm.recovery_code = ''
  passwordVisible.value = true
}

/** 已开启 2FA 时校验必填，返回 true 表示可以继续 */
function checkSecondFactor(totpCode: string, recoveryCode: string): boolean {
  if (member.value?.totp_enabled !== 1) return true
  const code = totpCode.trim()
  const recovery = recoveryCode.trim()
  if (/^\d{6}$/.test(code) || recovery) return true
  ElMessage.warning('该账号已开启两步验证，请输入 6 位动态验证码或一个恢复码')
  return false
}

async function submitPassword() {
  if (passwordForm.next.length < 8 || passwordForm.next.length > 64) {
    ElMessage.error('新密码需 8-64 位')
    return
  }
  if (!/[A-Za-z]/.test(passwordForm.next) || !/[0-9]/.test(passwordForm.next)) {
    ElMessage.error('新密码需同时包含字母和数字')
    return
  }
  if (passwordForm.next !== passwordForm.confirm) {
    ElMessage.error('两次输入的新密码不一致')
    return
  }
  if (!checkSecondFactor(passwordForm.totp_code, passwordForm.recovery_code)) return
  passwordSaving.value = true
  try {
    await changePassword(passwordForm.current, passwordForm.next, {
      totpCode: passwordForm.totp_code.trim(),
      recoveryCode: passwordForm.recovery_code.trim()
    })
    passwordVisible.value = false
    ElMessage.success('密码已修改，请用新密码重新登录')
    router.push('/login')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '修改失败')
  } finally {
    passwordSaving.value = false
  }
}

// 账号设置：修改邮箱与注销账号（均需密码确认）
const emailVisible = ref(false)
const emailSaving = ref(false)
const emailForm = reactive({ password: '', email: '', totp_code: '', recovery_code: '' })

function openEmail() {
  emailForm.password = ''
  emailForm.email = member.value?.email ?? ''
  emailForm.totp_code = ''
  emailForm.recovery_code = ''
  emailVisible.value = true
}

async function submitEmail() {
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(emailForm.email)) {
    ElMessage.error('请输入有效邮箱')
    return
  }
  if (emailForm.email === member.value?.email) {
    ElMessage.info('邮箱未变更')
    return
  }
  if (!checkSecondFactor(emailForm.totp_code, emailForm.recovery_code)) return
  emailSaving.value = true
  try {
    await changeEmail(emailForm.password, emailForm.email, {
      totpCode: emailForm.totp_code.trim(),
      recoveryCode: emailForm.recovery_code.trim()
    })
    emailVisible.value = false
    ElMessage.success('邮箱已修改，请用新邮箱对应的账号重新登录并完成验证')
    router.push('/login')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '修改失败')
  } finally {
    emailSaving.value = false
  }
}

const closeVisible = ref(false)
const closeSaving = ref(false)
const closeForm = reactive({ password: '', confirm: '', totp_code: '', recovery_code: '' })

function openClose() {
  closeForm.password = ''
  closeForm.confirm = ''
  closeForm.totp_code = ''
  closeForm.recovery_code = ''
  closeVisible.value = true
}

async function submitClose() {
  if (closeForm.confirm !== 'DELETE') {
    ElMessage.error('请输入 DELETE 确认注销')
    return
  }
  if (!checkSecondFactor(closeForm.totp_code, closeForm.recovery_code)) return
  closeSaving.value = true
  try {
    await closeAccount(closeForm.password, {
      totpCode: closeForm.totp_code.trim(),
      recoveryCode: closeForm.recovery_code.trim()
    })
    closeVisible.value = false
    ElMessage.success('账号已注销')
    router.push('/login')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '注销失败')
  } finally {
    closeSaving.value = false
  }
}

const batchVisible = ref(false)
const batchText = ref('')
const batchLoading = ref(false)
const batchResults = ref<MemberBatchResult[]>([])

function openBatch() {
  batchText.value = ''
  batchResults.value = []
  batchVisible.value = true
}

async function submitBatch() {
  const lines = batchText.value
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter(Boolean)
  if (!lines.length) {
    ElMessage.warning('请至少输入一个网址')
    return
  }
  if (lines.length > batchMax.value) {
    ElMessage.warning(`一次最多 ${batchMax.value} 条`)
    return
  }
  batchLoading.value = true
  batchResults.value = []
  try {
    batchResults.value = await batchCreateLinks(lines)
    const ok = batchResults.value.filter((r) => !r.error).length
    ElMessage.success(`成功 ${ok} 条，失败 ${batchResults.value.length - ok} 条`)
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量创建失败')
  } finally {
    batchLoading.value = false
  }
}

async function loadSummary() {
  try {
    summary.value = await getSummary()
  } catch {
    /* ignore */
  }
}

async function handleExport() {
  try {
    await exportLinksCsv()
    ElMessage.success('已导出 CSV')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '导出失败')
  }
}

const renewing = ref(false)

async function handleRenewExpiring() {
  const pick = await ElMessageBox.confirm('将已过期 / 即将到期（7 天内）的短链统一续期，请选择续期时长。', '一键续期', {
    confirmButtonText: '续期 30 天',
    cancelButtonText: '取消',
    type: 'warning'
  }).catch(() => null)
  if (pick !== 'confirm') return
  renewing.value = true
  try {
    const r = await renewExpiring(30)
    if (r.public_sync_failed) {
      ElMessage.warning({
        message: `已续期 ${r.renewed} 条，其中 ${r.sync_failed_uids?.length ?? 1} 条公共库(wjoy_log)同步失败，可能仍按旧有效期访问，系统会在 30 分钟内自动补偿。`,
        duration: 6000
      })
    } else {
      ElMessage.success(r.renewed > 0 ? `已续期 ${r.renewed} 条短链` : '没有需要续期的短链')
    }
    load()
    loadSummary()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '续期失败')
  } finally {
    renewing.value = false
  }
}

/* ---------------- 分组 / 批量操作 ---------------- */
const selectedIds = ref<number[]>([])
/* ---------------- 批量二维码导出 ---------------- */
const qrBatchVisible = ref(false)
const qrBatchPreview = computed(() => {
  const first = rows.value.find((r) => selectedIds.value.includes(r.id))
  return first ? first.short_url || buildShortUrl(first.uid) : ''
})
function openQrBatch() {
  if (!selectedIds.value.length) return
  qrBatchVisible.value = true
}
function exportQrBatch(payload: QRBatchPayload): Promise<Blob> {
  return exportMemberLinkQRCodes(selectedIds.value, payload)
}

const batchBusy = ref(false)

function handleSelectionChange(selection: MemberLink[]) {
  selectedIds.value = selection.map((r) => r.id)
}

function toggleCardSelect(id: number, checked: boolean) {
  const set = new Set(selectedIds.value)
  if (checked) set.add(id)
  else set.delete(id)
  selectedIds.value = [...set]
}

function clearSelection() {
  selectedIds.value = []
}

async function handleBatchGroup() {
  if (!selectedIds.value.length) return
  let groupName: string
  try {
    const { value } = await ElMessageBox.prompt(
      `为选中的 ${selectedIds.value.length} 条短链设置分组（留空表示清除分组）`,
      '批量设置分组',
      {
        confirmButtonText: '保存',
        cancelButtonText: '取消',
        inputPlaceholder: '例如：活动 / 社媒 / 产品',
        inputValue: ''
      }
    )
    groupName = (value || '').trim()
  } catch {
    return
  }
  batchBusy.value = true
  try {
    const res = await batchOperateLinks(selectedIds.value, 'group', { group_name: groupName })
    ElMessage.success(`已更新 ${res.affected} 条短链的分组`)
    clearSelection()
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量分组失败')
  } finally {
    batchBusy.value = false
  }
}

async function handleBatchRenew() {
  if (!selectedIds.value.length) return
  try {
    await ElMessageBox.confirm(`确定将选中的 ${selectedIds.value.length} 条短链续期 30 天吗？`, '批量续期', {
      confirmButtonText: '续期 30 天',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }
  batchBusy.value = true
  try {
    const res = await batchOperateLinks(selectedIds.value, 'renew', { expire_days: 30 })
    ElMessage.success(`已续期 ${res.affected} 条短链`)
    clearSelection()
    load()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量续期失败')
  } finally {
    batchBusy.value = false
  }
}

async function handleBatchDelete() {
  if (!selectedIds.value.length) return
  try {
    await confirmDanger(`确定删除选中的 ${selectedIds.value.length} 条短链吗？该操作不可撤销。`, '批量删除确认', {
      confirmButtonText: '批量删除'
    })
  } catch {
    return
  }
  batchBusy.value = true
  try {
    const res = await batchOperateLinks(selectedIds.value, 'delete')
    ElMessage.success(`已删除 ${res.affected} 条短链`)
    clearSelection()
    load()
    loadSummary()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量删除失败')
  } finally {
    batchBusy.value = false
  }
}

/* ---------------- 游客短链认领 ---------------- */
const GUEST_RECENT_KEY = 'dwz_recent_links'
const GUEST_CLAIM_TOKENS_KEY = 'dwz_claim_tokens'
const guestLinks = ref<ClaimLinkPayload[]>([])
const claiming = ref(false)

function guestUidOf(item: string): string {
  return item.split('?')[0].replace(/\/$/, '').split('/').pop() || ''
}

function readClaimTokens(): Record<string, string> {
  try {
    const raw = localStorage.getItem(GUEST_CLAIM_TOKENS_KEY)
    const map = raw ? JSON.parse(raw) : {}
    return map && typeof map === 'object' && !Array.isArray(map) ? map : {}
  } catch {
    return {}
  }
}

function readGuestLinks(): ClaimLinkPayload[] {
  try {
    const raw = localStorage.getItem(GUEST_RECENT_KEY)
    if (!raw) return []
    const arr = JSON.parse(raw)
    if (!Array.isArray(arr)) return []
    const tokens = readClaimTokens()
    const out: ClaimLinkPayload[] = []
    for (const item of arr) {
      if (typeof item !== 'string') continue
      const uid = guestUidOf(item)
      const token = tokens[uid]
      // 旧版本创建的游客短链没有认领令牌，无法证明归属，不再展示认领入口。
      if (/^[a-z0-5]{6,8}$/.test(uid) && typeof token === 'string' && /^[a-f0-9]{32,128}$/.test(token)) {
        if (!out.some((x) => x.uid === uid)) out.push({ uid, claim_token: token })
      }
    }
    return out
  } catch {
    return []
  }
}

function clearGuestUids(uids: string[]) {
  try {
    const raw = localStorage.getItem(GUEST_RECENT_KEY)
    const arr: string[] = raw ? JSON.parse(raw) : []
    if (Array.isArray(arr)) {
      const next = arr.filter((item) => {
        if (typeof item !== 'string') return false
        return !uids.includes(guestUidOf(item))
      })
      localStorage.setItem(GUEST_RECENT_KEY, JSON.stringify(next))
    }
    const tokens = readClaimTokens()
    for (const uid of uids) delete tokens[uid]
    localStorage.setItem(GUEST_CLAIM_TOKENS_KEY, JSON.stringify(tokens))
  } catch {
    /* 忽略隐私模式错误 */
  }
}

async function handleClaimGuest() {
  if (!guestLinks.value.length) return
  claiming.value = true
  try {
    const res = await claimLinks(guestLinks.value)
    ElMessage.success(`已保存 ${res.claimed.length} 条游客短链到我的账号`)
    clearGuestUids([...res.claimed, ...res.skipped])
    guestLinks.value = []
    load()
    loadSummary()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '认领失败')
  } finally {
    claiming.value = false
  }
}

/* ---------------- 导入：拖拽 / 模板 / 仅重试失败行 ---------------- */
const importFileInput = ref<HTMLInputElement | null>(null)
const importDragging = ref(false)

function loadImportFile(file: File) {
  if (file.size > 1024 * 1024) {
    ElMessage.warning('文件过大（最多 1MB）')
    return
  }
  const reader = new FileReader()
  reader.onload = () => {
    importText.value = String(reader.result || '')
    ElMessage.success(`已读取 ${file.name}`)
  }
  reader.onerror = () => ElMessage.error('读取文件失败')
  reader.readAsText(file)
}

function handleImportDrop(e: DragEvent) {
  importDragging.value = false
  const file = e.dataTransfer?.files?.[0]
  if (file) loadImportFile(file)
}

function handleImportFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  if (file) loadImportFile(file)
  input.value = ''
}

function downloadImportTemplate() {
  const csv = 'url,title,custom,expire_days\nhttps://example.com/a,示例标题,,7\n'
  const blob = new Blob(['\ufeff' + csv], { type: 'text/csv;charset=utf-8' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = 'dwz-import-template.csv'
  a.click()
  URL.revokeObjectURL(a.href)
}

function retryFailedImport() {
  const failed = importResults.value.filter((r) => r.error && r.url)
  if (!failed.length) {
    ElMessage.info('没有失败行需要重试')
    return
  }
  importText.value = failed.map((r) => r.url).join('\n')
  importResults.value = []
  ElMessage.info(`已填入 ${failed.length} 条失败网址，可修改后重新导入`)
}

// 会员端登录态是在挂载后异步确认的：登录态就绪前不发列表请求，
// 否则首次请求会因缺少 token 直接 401（useListPage 的自动加载已关闭）。
onMounted(async () => {
  const s = await fetchSession()
  member.value = s.member
  guestLinks.value = readGuestLinks()
  // 登录态就绪后再从地址栏还原筛选并加载列表
  list.hydrateFromUrl()
  void list.load()
  void loadSummary()
  void loadDomains()
})
</script>

<template>
  <div class="shell member-shell">
    <header class="topbar">
      <a class="brand" href="/">
        <span class="brand-mark">↗</span>
        <span class="brand-text">短网址<span class="brand-sub mono">MEMBER CENTER</span></span>
      </a>
      <nav class="member-nav" aria-label="会员中心导航">
        <button
          type="button"
          class="member-tab"
          :class="{ on: activeTab === 'overview' }"
          @click="activeTab = 'overview'"
        >
          概览
        </button>
        <button type="button" class="member-tab" :class="{ on: activeTab === 'links' }" @click="activeTab = 'links'">
          我的短链
        </button>
        <button
          type="button"
          class="member-tab"
          :class="{ on: activeTab === 'data' }"
          @click="
            () => {
              activeTab = 'data'
              loadOverview()
            }
          "
        >
          数据中心
        </button>
        <button
          type="button"
          class="member-tab"
          :class="{ on: activeTab === 'account' }"
          @click="activeTab = 'account'"
        >
          账户设置
        </button>
      </nav>
      <div class="user">
        <el-button
          text
          :icon="themeStore.dark ? Sunny : Moon"
          :aria-label="themeStore.dark ? '切换到浅色' : '切换到深色'"
          :title="themeStore.dark ? '切换到浅色' : '切换到深色'"
          @click="themeStore.toggle()"
        />
        <span class="user-name">{{ member?.username }}</span>
        <a class="home-link" href="/">返回首页</a>
        <el-button text @click="handleLogout">退出</el-button>
      </div>
    </header>

    <main>
      <!-- 邮箱未验证提示：明确说明「验证后才能用批量生成」，避免用户点到批量才被拒 -->
      <div v-if="member && member.email_verified === 0" class="verify-banner" role="status">
        <span>您的邮箱尚未验证。<strong>验证后可解锁批量生成</strong>，并提升账号安全。</span>
        <el-button size="small" type="primary" plain :loading="verifying" @click="handleSendVerification"
          >发送验证邮件</el-button
        >
      </div>

      <!-- 游客短链认领 -->
      <div v-if="guestLinks.length && activeTab === 'overview'" class="claim-banner" role="status">
        <span
          >发现 <strong>{{ guestLinks.length }}</strong> 条你在本机生成的游客短链，登录后可保存到账号统一管理。</span
        >
        <el-button size="small" type="primary" :loading="claiming" @click="handleClaimGuest">保存到我的短链</el-button>
      </div>

      <!-- 概览 -->
      <div v-if="activeTab === 'overview'" class="summary-grid">
        <div class="summary-card">
          <span class="summary-num">{{ summary.total_links.toLocaleString() }}</span>
          <span class="summary-label">短链总数</span>
        </div>
        <div class="summary-card">
          <span class="summary-num">{{ summary.total_clicks.toLocaleString() }}</span>
          <span class="summary-label">总点击</span>
        </div>
        <div class="summary-card">
          <span class="summary-num">{{ summary.month_new.toLocaleString() }}</span>
          <span class="summary-label">近 30 天新增</span>
        </div>
      </div>

      <!-- 到期提醒 -->
      <div v-if="activeTab === 'overview' && (summary.expiring_soon ?? 0) > 0" class="expire-banner" role="status">
        <span
          >有 <strong>{{ summary.expiring_soon }}</strong> 条短链将在 7 天内到期，建议及时续期或导出备份。</span
        >
        <el-button size="small" type="warning" plain :loading="renewing" @click="handleRenewExpiring"
          >一键续期</el-button
        >
      </div>

      <!-- 创建 -->
      <section v-if="activeTab === 'overview'" class="card">
        <h2>创建短链</h2>
        <!-- 两行布局：第一行 URL + 标题，第二行短码 / 有效期 / 域名 + 操作。
             原先 6 个控件挤一行，窄屏（<720px）才折行，中间尺寸体验很差。 -->
        <div class="create-row">
          <el-input v-model="createForm.url" placeholder="粘贴长网址" class="url-input" />
          <el-input v-model="createForm.title" placeholder="标题（可选）" class="title-input" />
          <el-button class="fetch-title-btn" :loading="fetchingTitle" @click="handleFetchTitle">获取标题</el-button>
        </div>
        <div class="create-row create-row-options">
          <el-input v-model="createForm.group_name" placeholder="分组（可选）" maxlength="32" class="group-input" />
          <el-input v-model="createForm.custom" placeholder="自定义短码（可选）" class="custom-input" />
          <el-input
            v-model="createForm.password"
            type="password"
            show-password
            maxlength="72"
            placeholder="访问密码（可选）"
            class="password-input"
            aria-label="访问密码"
          />
          <el-select v-model="createForm.expire_days" class="expire-select" aria-label="有效期">
            <el-option v-for="o in expireOptions" :key="o.value" :label="o.label" :value="o.value" />
          </el-select>
          <el-input
            v-model="createForm.max_visits"
            placeholder="最大访问次数（可选，1=一次性）"
            inputmode="numeric"
            maxlength="7"
            class="visits-input"
            aria-label="最大访问次数"
          />
          <el-date-picker
            v-model="createForm.start_at"
            type="datetime"
            value-format="YYYY-MM-DD HH:mm:ss"
            placeholder="生效时间（可选）"
            class="startat-picker"
            aria-label="生效时间"
          />
          <!-- P1-9：管理端配好的域名池，会员端也要能选到 -->
          <el-select
            v-if="domains.length"
            v-model="createForm.domain_id"
            class="domain-select"
            clearable
            placeholder="默认域名"
            aria-label="短链域名"
          >
            <el-option v-for="d in domains" :key="d.id" :label="`${d.scheme || 'https'}://${d.domain}`" :value="d.id" />
          </el-select>
          <span v-else class="domain-hint">仅主域名</span>
          <el-button type="primary" :icon="Link" :loading="creating" @click="handleCreate">创建</el-button>
          <el-button @click="openBatch">批量创建</el-button>
        </div>
        <!-- v1.24 增长能力：查询参数透传 / 转化追踪 / Open Graph 链接预览 -->
        <div class="create-row create-row-growth">
          <div class="growth-toggle">
            <el-switch
              v-model="createForm.forward_query"
              aria-label="查询参数透传"
              data-testid="member-forward-query"
            />
            <span>查询参数透传</span>
          </div>
          <div class="growth-toggle">
            <el-switch v-model="createForm.conv_track" aria-label="转化追踪" data-testid="member-conv-track" />
            <span>转化追踪</span>
          </div>
          <el-button link type="primary" data-testid="member-og-toggle" @click="showCreateOg = !showCreateOg">
            {{ showCreateOg ? '收起链接预览' : '链接预览（可选）' }}
          </el-button>
        </div>
        <div v-if="showCreateOg" class="og-grid" data-testid="member-og-panel">
          <el-input
            v-model="createForm.og_title"
            placeholder="预览标题，如：春季新品发布会（≤120 字）"
            maxlength="120"
            clearable
          />
          <el-input v-model="createForm.og_description" placeholder="预览描述（≤255 字）" maxlength="255" clearable />
          <div class="og-image-row">
            <el-input
              v-model="createForm.og_image"
              placeholder="预览图片地址 https://…（≤2048 字符）或点击右侧上传"
              maxlength="2048"
              clearable
            />
            <el-button
              size="small"
              :loading="createOgUploading"
              data-testid="member-og-upload"
              @click="createOgFileInput?.click()"
              >上传图片</el-button
            >
            <input
              ref="createOgFileInput"
              type="file"
              accept="image/png,image/jpeg,image/webp,image/gif"
              class="og-file-input"
              data-testid="member-og-file"
              @change="onCreateOgFileChange"
            />
          </div>
          <span class="growth-hint"
            >配置后，聊天软件 / 搜索引擎的链接预览爬虫会抓取这些 Open Graph 信息；普通访客仍直接 302 跳转；可上传 ≤512
            KB 的 PNG / JPEG / WebP / GIF 图片</span
          >
        </div>
      </section>

      <!-- 我的短链 -->
      <section v-if="activeTab === 'links'" class="card">
        <div class="card-head">
          <h2>我的短链</h2>
          <div class="card-actions">
            <el-input
              v-model="keyword"
              placeholder="搜索短码 / 目标地址"
              clearable
              class="search-input"
              @keyup.enter="handleSearch"
              @clear="handleSearch"
            />
            <el-select
              v-model="statusFilter"
              placeholder="状态"
              aria-label="按状态筛选"
              clearable
              class="status-select"
              @change="handleSearch"
            >
              <el-option label="有效" value="active" />
              <el-option label="即将过期" value="expiring" />
              <el-option label="已过期" value="expired" />
              <el-option label="已禁用" value="disabled" />
            </el-select>
            <el-input
              v-model="groupFilter"
              placeholder="分组筛选"
              aria-label="按分组筛选"
              clearable
              class="group-filter-input"
              @keyup.enter="handleSearch"
              @clear="handleSearch"
            />
            <el-button type="primary" @click="handleSearch">搜索</el-button>
            <el-button type="warning" plain @click="handleRenewExpiring">一键续期</el-button>
            <el-button @click="handleExport">导出 CSV</el-button>
            <el-button @click="openImport">导入</el-button>
            <el-button :icon="Refresh" circle aria-label="刷新列表" @click="load" />
          </div>
        </div>
        <div v-if="selectedIds.length" class="batch-bar" role="region" aria-label="批量操作">
          <span class="batch-bar__count"
            >已选 <b class="mono">{{ selectedIds.length }}</b> 条</span
          >
          <el-button size="small" @click="openQrBatch">导出二维码</el-button>
          <el-button size="small" :loading="batchBusy" @click="handleBatchGroup">批量改分组</el-button>
          <el-button size="small" :loading="batchBusy" @click="handleBatchRenew">批量续期 30 天</el-button>
          <el-button size="small" type="danger" plain :loading="batchBusy" @click="handleBatchDelete"
            >批量删除</el-button
          >
          <el-button size="small" text @click="clearSelection">取消选择</el-button>
        </div>
        <el-table
          v-loading="loading"
          :data="rows"
          stripe
          class="desktop-table"
          @selection-change="handleSelectionChange"
        >
          <el-table-column type="selection" width="44" />
          <el-table-column label="短链" min-width="200">
            <template #default="{ row }">
              <a :href="row.short_url" target="_blank" rel="noopener" class="short-link">{{ row.short_url }}</a>
            </template>
          </el-table-column>
          <el-table-column label="目标地址" min-width="200">
            <template #default="{ row }">
              <div v-if="row.title" class="title-cell">
                <span class="title">{{ row.title }}</span>
                <span class="long">{{ row.long_url }}</span>
              </div>
              <span v-else class="long">{{ row.long_url }}</span>
            </template>
          </el-table-column>
          <el-table-column label="分组" width="110">
            <template #default="{ row }">
              <el-tag v-if="row.group_name" size="small" effect="plain" round>{{ row.group_name }}</el-tag>
              <span v-else class="group-empty">—</span>
            </template>
          </el-table-column>
          <el-table-column prop="clicks" label="点击" width="80" align="center" />
          <el-table-column label="有效期" width="120">
            <template #default="{ row }">
              <el-tag v-if="isExpired(row.expire_at)" size="small" type="danger" effect="plain">已过期</el-tag>
              <el-tag
                v-else-if="row.expire_at"
                size="small"
                :type="expiryDaysLeft(row.expire_at) <= 7 ? 'danger' : 'warning'"
                effect="plain"
              >
                {{ expiryLabel(row.expire_at) }}
              </el-tag>
              <span v-else class="mono">永久</span>
            </template>
          </el-table-column>
          <el-table-column label="创建时间" width="150">
            <template #default="{ row }">
              <span class="mono">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="160" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-button
                  :icon="CopyDocument"
                  circle
                  size="small"
                  aria-label="复制短链"
                  title="复制短链"
                  @click="copy(row.short_url)"
                />
                <el-button
                  :icon="Delete"
                  circle
                  size="small"
                  type="danger"
                  plain
                  aria-label="删除短链"
                  title="删除"
                  @click="handleDelete(row as MemberLink)"
                />
                <el-dropdown trigger="click" @command="(cmd: string) => handleMore(cmd, row as MemberLink)">
                  <el-button size="small" aria-label="更多操作" title="更多">
                    更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="edit">编辑</el-dropdown-item>
                      <el-dropdown-item command="expiry">有效期</el-dropdown-item>
                      <el-dropdown-item command="qr">二维码</el-dropdown-item>
                      <el-dropdown-item command="stats">统计</el-dropdown-item>
                      <el-dropdown-item command="rules">条件跳转规则</el-dropdown-item>
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <el-empty description="还没有短链，先在上方创建一个" />
          </template>
        </el-table>

        <!-- 移动端卡片列表：表格在窄屏下转卡片，操作不拥挤 -->
        <div class="link-cards" aria-label="短链卡片列表">
          <div v-for="row in rows" :key="row.id" class="link-card">
            <div class="link-card__head">
              <el-checkbox
                :model-value="selectedIds.includes(row.id)"
                aria-label="选择短链"
                @change="(v: string | number | boolean) => toggleCardSelect(row.id, Boolean(v))"
              />
              <a :href="row.short_url" target="_blank" rel="noopener" class="short-link">{{ row.short_url }}</a>
              <el-tag v-if="isExpired(row.expire_at)" size="small" type="danger" effect="plain">已过期</el-tag>
              <el-tag
                v-else-if="row.expire_at"
                size="small"
                :type="expiryDaysLeft(row.expire_at) <= 7 ? 'danger' : 'warning'"
                effect="plain"
                >{{ expiryLabel(row.expire_at) }}</el-tag
              >
              <el-tag v-else size="small" type="info" effect="plain">永久</el-tag>
            </div>
            <div class="link-card__title">
              {{ row.title || '未命名短链' }}
              <el-tag v-if="row.group_name" size="small" effect="plain" round>{{ row.group_name }}</el-tag>
            </div>
            <div class="link-card__url">{{ row.long_url }}</div>
            <div class="link-card__meta">
              <span
                >点击 <b class="mono">{{ row.clicks }}</b></span
              >
              <span class="mono">{{ dayjs(row.created_at).format('YYYY-MM-DD') }}</span>
            </div>
            <div class="link-card__ops">
              <el-button size="small" :icon="CopyDocument" @click="copy(row.short_url || '')">复制</el-button>
              <el-button size="small" @click="openEdit(row as MemberLink)">编辑</el-button>
              <el-button size="small" @click="openStats(row.uid)">统计</el-button>
              <el-button size="small" @click="openRules(row as MemberLink)">规则</el-button>
              <el-button size="small" type="danger" plain :icon="Delete" @click="handleDelete(row as MemberLink)"
                >删除</el-button
              >
            </div>
          </div>
          <el-empty v-if="!loading && !rows.length" description="还没有短链，先在上方创建一个" />
        </div>
        <div class="pager">
          <el-pagination
            :current-page="list.page.value"
            :total="total"
            :page-size="list.perPage.value"
            :page-sizes="[20, 50, 100]"
            :layout="pagerLayoutFull"
            background
            @current-change="handlePageChange"
            @size-change="handleSizeChange"
          />
        </div>
      </section>

      <!-- 数据中心 -->
      <section v-if="activeTab === 'data'" class="card data-card">
        <div class="card-head">
          <div>
            <h2>数据中心</h2>
            <p class="card-desc">本人全部短链的点击趋势、来源与地域分布</p>
          </div>
          <!-- 这里是二选一的时间范围按钮组，不是 tab 面板（没有 tabpanel 对应），
               标成 role=tablist 会被 axe 判 aria-required-children；用 radiogroup
               如实表达「一组互斥选项」的语义。 -->
          <div class="data-range" role="radiogroup" aria-label="统计周期">
            <button
              type="button"
              class="range-btn"
              role="radio"
              :aria-checked="overviewDays === 7"
              :class="{ on: overviewDays === 7 }"
              @click="switchOverviewDays(7)"
            >
              近 7 天
            </button>
            <button
              type="button"
              class="range-btn"
              role="radio"
              :aria-checked="overviewDays === 30"
              :class="{ on: overviewDays === 30 }"
              @click="switchOverviewDays(30)"
            >
              近 30 天
            </button>
          </div>
        </div>
        <div v-if="overviewLoading && !overview" class="data-loading">加载中…</div>
        <template v-else-if="overview">
          <div class="data-kpis">
            <div class="data-kpi">
              <b class="mono">{{ overview.total_clicks.toLocaleString() }}</b
              ><span>累计点击</span>
            </div>
            <div class="data-kpi">
              <b class="mono">{{ overview.period_clicks.toLocaleString() }}</b
              ><span>周期内点击</span>
            </div>
            <div class="data-kpi">
              <b class="mono">{{ overview.total_links.toLocaleString() }}</b
              ><span>短链总数</span>
            </div>
          </div>

          <div class="data-block">
            <h3>点击趋势</h3>
            <div
              v-if="overview.period_clicks > 0"
              class="trend-bars"
              role="img"
              :aria-label="`近 ${overviewDays} 天点击趋势`"
            >
              <div v-for="p in overview.trend" :key="p.date" class="trend-col" :title="`${p.date}：${p.clicks} 次点击`">
                <div class="trend-bar" :style="{ height: trendHeight(p.clicks) }"></div>
                <span class="trend-label mono">{{ p.date.slice(5) }}</span>
              </div>
            </div>
            <el-empty v-else description="该周期内还没有点击数据" :image-size="60" />
          </div>

          <div class="data-grid">
            <div class="data-block">
              <h3>Top 短链</h3>
              <ul v-if="overview.top.length" class="rank-list">
                <li v-for="item in overview.top" :key="item.uid">
                  <a :href="item.short_url" target="_blank" rel="noopener" class="short-link">{{
                    item.short_url || item.uid
                  }}</a>
                  <span class="rank-count mono">{{ item.clicks.toLocaleString() }}</span>
                </li>
              </ul>
              <el-empty v-else description="暂无数据" :image-size="54" />
            </div>
            <div class="data-block">
              <h3>来源类型</h3>
              <ul v-if="overview.referrer_types.length" class="rank-list">
                <li v-for="item in overview.referrer_types" :key="item.device">
                  <span>{{ item.device }}</span
                  ><span class="rank-count mono">{{ item.count.toLocaleString() }}</span>
                </li>
              </ul>
              <el-empty v-else description="暂无数据" :image-size="54" />
            </div>
            <div class="data-block">
              <h3>访问设备</h3>
              <ul v-if="overview.devices.length" class="rank-list">
                <li v-for="item in overview.devices" :key="item.device">
                  <span>{{ item.device }}</span
                  ><span class="rank-count mono">{{ item.count.toLocaleString() }}</span>
                </li>
              </ul>
              <el-empty v-else description="暂无数据" :image-size="54" />
            </div>
            <div class="data-block">
              <h3>国家 / 地区</h3>
              <ul v-if="overview.countries.length" class="rank-list">
                <li v-for="item in overview.countries" :key="item.device">
                  <span>{{ item.device === 'UNKNOWN' ? '未知' : item.device }}</span
                  ><span class="rank-count mono">{{ item.count.toLocaleString() }}</span>
                </li>
              </ul>
              <el-empty v-else description="暂无数据" :image-size="54" />
            </div>
          </div>
        </template>
      </section>

      <!-- 账户设置 -->
      <section v-if="activeTab === 'account'" class="card account-card">
        <div class="card-head">
          <div>
            <h2>账户设置</h2>
            <p class="card-desc">管理个人资料、邮箱验证与登录安全</p>
          </div>
          <span class="status-pill" :class="member?.email_verified === 1 ? 'ok' : 'warn'">
            {{ member?.email_verified === 1 ? '邮箱已验证' : '邮箱未验证' }}
          </span>
        </div>
        <div class="account-grid">
          <div class="account-item">
            <div class="account-icon">@</div>
            <div class="account-body">
              <b>登录邮箱</b>
              <span>{{ member?.email || '—' }}</span>
              <small>{{
                member?.email_verified === 1
                  ? '已验证，可接收到期提醒与找回密码邮件'
                  : '验证后可解锁批量生成并提升账号安全'
              }}</small>
            </div>
            <div class="account-ops">
              <el-button
                v-if="member?.email_verified === 0"
                size="small"
                type="primary"
                plain
                :loading="verifying"
                @click="handleSendVerification"
                >发送验证邮件</el-button
              >
              <el-button size="small" @click="openEmail">修改邮箱</el-button>
            </div>
          </div>
          <div class="account-item">
            <div class="account-icon">***</div>
            <div class="account-body">
              <b>登录密码</b>
              <span>已设置</span>
              <small>建议定期更换密码，修改后所有设备需重新登录</small>
            </div>
            <div class="account-ops"><el-button size="small" @click="openPassword">修改密码</el-button></div>
          </div>
          <div class="account-item account-item--danger">
            <div class="account-icon">!</div>
            <div class="account-body">
              <b>注销账号</b>
              <span>停用账号并停止名下短链</span>
              <small>注销后无法登录，点击明细与审计记录保留</small>
            </div>
            <div class="account-ops">
              <el-button size="small" type="danger" plain @click="openClose">注销账号</el-button>
            </div>
          </div>
        </div>
        <SecurityPanel :member="member" @changed="refreshMember" />
      </section>
    </main>

    <!-- 单链统计弹窗（共享组件） -->
    <LinkStatsDialog v-model="statsVisible" :loading="statsLoading" :stats="normalizedStats" />

    <!-- 条件跳转规则弹窗（共享组件，v1.24 会员端也可配置本人短链） -->
    <LinkRulesDialog
      v-model="rulesVisible"
      :link="rulesLink"
      :load-rules="listMemberLinkRules"
      :save-rules="saveMemberLinkRules"
    />

    <el-dialog
      v-model="passwordVisible"
      title="账号设置 · 修改密码"
      width="440px"
      align-center
      :close-on-click-modal="false"
    >
      <el-form label-width="90px">
        <el-form-item label="当前密码">
          <el-input v-model="passwordForm.current" type="password" show-password autocomplete="current-password" />
        </el-form-item>
        <el-form-item label="新密码">
          <el-input
            v-model="passwordForm.next"
            type="password"
            show-password
            autocomplete="new-password"
            placeholder="8-64 位，含字母和数字"
          />
        </el-form-item>
        <el-form-item label="确认新密码">
          <el-input
            v-model="passwordForm.confirm"
            type="password"
            show-password
            autocomplete="new-password"
            @keyup.enter="submitPassword"
          />
        </el-form-item>
        <template v-if="member?.totp_enabled === 1">
          <el-form-item label="动态验证码">
            <el-input
              v-model="passwordForm.totp_code"
              inputmode="numeric"
              maxlength="6"
              placeholder="6 位数字"
              autocomplete="one-time-code"
            />
          </el-form-item>
          <el-form-item label="或恢复码">
            <el-input v-model="passwordForm.recovery_code" placeholder="XXXXX-XXXXX" autocomplete="off" />
          </el-form-item>
        </template>
      </el-form>
      <p class="pw-hint">修改成功后，所有设备上的登录状态都会失效，需要用新密码重新登录。</p>
      <template #footer>
        <el-button @click="passwordVisible = false">取消</el-button>
        <el-button type="primary" :loading="passwordSaving" @click="submitPassword">确认修改</el-button>
      </template>
    </el-dialog>

    <el-dialog
      v-model="emailVisible"
      title="账号设置 · 修改邮箱"
      width="440px"
      align-center
      :close-on-click-modal="false"
    >
      <el-form label-width="90px">
        <el-form-item label="当前密码">
          <el-input v-model="emailForm.password" type="password" show-password autocomplete="current-password" />
        </el-form-item>
        <el-form-item label="新邮箱">
          <el-input v-model="emailForm.email" type="email" autocomplete="email" />
        </el-form-item>
        <template v-if="member?.totp_enabled === 1">
          <el-form-item label="动态验证码">
            <el-input
              v-model="emailForm.totp_code"
              inputmode="numeric"
              maxlength="6"
              placeholder="6 位数字"
              autocomplete="one-time-code"
            />
          </el-form-item>
          <el-form-item label="或恢复码">
            <el-input v-model="emailForm.recovery_code" placeholder="XXXXX-XXXXX" autocomplete="off" />
          </el-form-item>
        </template>
      </el-form>
      <p class="pw-hint">修改后邮箱验证状态会重置，需重新点击首页验证条发送验证邮件。</p>
      <template #footer>
        <el-button @click="emailVisible = false">取消</el-button>
        <el-button type="primary" :loading="emailSaving" @click="submitEmail">确认修改</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="closeVisible" title="注销账号" width="460px" align-center :close-on-click-modal="false">
      <p class="pw-hint">
        注销后：账号无法登录、全部登录令牌立即失效、该账号名下所有短链停止跳转。点击明细与审计记录保留，如需彻底删除请联系管理员。
      </p>
      <el-form label-width="90px" class="u-mt-14">
        <el-form-item label="当前密码">
          <el-input v-model="closeForm.password" type="password" show-password autocomplete="current-password" />
        </el-form-item>
        <el-form-item label="确认">
          <el-input v-model="closeForm.confirm" placeholder="输入 DELETE" @keyup.enter="submitClose" />
        </el-form-item>
        <template v-if="member?.totp_enabled === 1">
          <el-form-item label="动态验证码">
            <el-input
              v-model="closeForm.totp_code"
              inputmode="numeric"
              maxlength="6"
              placeholder="6 位数字"
              autocomplete="one-time-code"
            />
          </el-form-item>
          <el-form-item label="或恢复码">
            <el-input v-model="closeForm.recovery_code" placeholder="XXXXX-XXXXX" autocomplete="off" />
          </el-form-item>
        </template>
      </el-form>
      <template #footer>
        <el-button @click="closeVisible = false">取消</el-button>
        <el-button type="danger" :loading="closeSaving" @click="submitClose">确认注销</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="createdVisible" title="短链创建成功" width="440px" align-center :close-on-click-modal="false">
      <div class="create-result">
        <a :href="createdResult" target="_blank" rel="noopener" class="result-link mono">{{ createdResult }}</a>
      </div>
      <template #footer>
        <el-button @click="createdVisible = false">关闭</el-button>
        <el-button @click="copy(createdResult)">复制</el-button>
        <el-button type="primary" @click="openQr(createdResult)">二维码</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="qrVisible" title="二维码" width="320px" align-center>
      <div class="qr-box">
        <div ref="qrBox" class="qr-canvas"></div>
        <p class="qr-hint mono">{{ qrUrl }}</p>
        <div class="qr-options">
          <el-radio-group v-model="qrSize" size="small" @change="refreshQr">
            <el-radio-button v-for="o in qrSizeOptions" :key="o.value" :value="o.value">{{ o.label }}</el-radio-button>
          </el-radio-group>
          <el-radio-group v-model="qrFormat" size="small" @change="refreshQr">
            <el-radio-button value="png">PNG</el-radio-button>
            <el-radio-button value="svg">SVG</el-radio-button>
          </el-radio-group>
        </div>
      </div>
      <template #footer>
        <el-button @click="qrVisible = false">关闭</el-button>
        <el-button type="primary" @click="downloadQr">下载{{ qrFormat === 'svg' ? ' SVG' : '图片' }}</el-button>
      </template>
    </el-dialog>

    <QRCodeBatchDialog
      v-model="qrBatchVisible"
      :ids="selectedIds"
      :preview-url="qrBatchPreview"
      :exporter="exportQrBatch"
    />

    <el-dialog v-model="expiryVisible" title="修改有效期" width="360px" align-center>
      <el-form label-position="top">
        <el-form-item label="短链">
          <span class="mono">{{ expiryLink?.short_url }}</span>
        </el-form-item>
        <el-form-item label="有效期">
          <el-select v-model="expiryDays" class="u-w-full">
            <el-option label="永久有效" :value="0" />
            <el-option label="1 天" :value="1" />
            <el-option label="7 天" :value="7" />
            <el-option label="30 天" :value="30" />
            <el-option label="1 年" :value="365" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="expiryVisible = false">取消</el-button>
        <el-button type="primary" :loading="expirySaving" @click="saveExpiry">保存</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="batchVisible" title="批量创建短链" width="560px" :close-on-click-modal="false">
      <el-input v-model="batchText" type="textarea" :rows="8" :placeholder="`每行一个网址，最多 ${batchMax} 条`" />
      <div v-if="batchResults.length" class="batch-results">
        <div v-for="(r, i) in batchResults" :key="i" class="batch-row">
          <el-tag v-if="r.error" type="danger" size="small" effect="plain">失败</el-tag>
          <el-tag v-else type="success" size="small" effect="plain">成功</el-tag>
          <span class="mono batch-url">{{ r.url }}</span>
          <a v-if="r.short_url" :href="r.short_url" target="_blank" rel="noopener" class="mono batch-out">{{
            r.short_url
          }}</a>
          <span v-else class="batch-err">{{ r.error }}</span>
        </div>
      </div>
      <template #footer>
        <el-button @click="batchVisible = false">关闭</el-button>
        <el-button type="primary" :loading="batchLoading" @click="submitBatch">批量创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="importVisible" title="导入短链 (CSV)" width="560px" :close-on-click-modal="false">
      <p class="field-meta">每行一条：<code class="mono">url,标题,自定义短码,有效期天数</code></p>
      <div
        class="import-drop"
        :class="{ 'is-dragging': importDragging }"
        role="button"
        tabindex="0"
        @click="importFileInput?.click()"
        @keyup.enter="importFileInput?.click()"
        @dragover.prevent="importDragging = true"
        @dragleave.prevent="importDragging = false"
        @drop.prevent="handleImportDrop"
      >
        <span>拖拽 CSV / TXT 文件到这里，或点击选择文件</span>
        <input
          ref="importFileInput"
          type="file"
          accept=".csv,.txt,text/csv,text/plain"
          hidden
          @change="handleImportFileChange"
        />
      </div>
      <div class="import-tools">
        <el-button size="small" text @click="downloadImportTemplate">下载 CSV 模板</el-button>
        <span class="import-tools__hint">UTF-8 编码，最多按后台批量上限处理</span>
      </div>
      <el-input
        v-model="importText"
        type="textarea"
        :rows="8"
        placeholder="https://example.com/a,标题A,,7&#10;https://example.com/b,,,0"
      />
      <div v-if="importResults.length" class="batch-results">
        <div v-for="(r, i) in importResults" :key="i" class="batch-row">
          <el-tag v-if="r.error" type="danger" size="small" effect="plain">失败</el-tag>
          <el-tag v-else type="success" size="small" effect="plain">成功</el-tag>
          <span class="mono batch-url">{{ r.url }}</span>
          <a v-if="r.short_url" :href="r.short_url" target="_blank" rel="noopener" class="mono batch-out">{{
            r.short_url
          }}</a>
          <span v-else class="batch-err">{{ r.error }}</span>
        </div>
      </div>
      <template #footer>
        <el-button @click="importVisible = false">关闭</el-button>
        <el-button v-if="importResults.some((r) => r.error)" :disabled="importing" @click="retryFailedImport"
          >仅重试失败行</el-button
        >
        <el-button type="primary" :loading="importing" @click="submitImport">开始导入</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="editVisible" title="编辑短链" width="520px" align-center :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="短链">
          <span class="mono">{{ editLink?.short_url }}</span>
        </el-form-item>
        <el-form-item label="目标地址">
          <el-input v-model="editForm.long_url" placeholder="粘贴新的目标网址" />
        </el-form-item>
        <el-form-item label="标题（可选）">
          <el-input v-model="editForm.title" placeholder="给这条短链起个名字" maxlength="64" />
        </el-form-item>
        <el-form-item label="分组（可选）">
          <el-input v-model="editForm.group_name" placeholder="例如：活动 / 社媒 / 产品" maxlength="32" />
        </el-form-item>
        <el-form-item label="访问密码">
          <el-select v-model="editForm.password_mode" class="u-w-full">
            <el-option :label="editLink?.has_password ? '保持当前密码' : '不设置访问密码'" value="keep" />
            <el-option :label="editLink?.has_password ? '设置新密码' : '设置访问密码'" value="set" />
            <el-option v-if="editLink?.has_password" label="清除访问密码" value="clear" />
          </el-select>
          <el-input
            v-if="editForm.password_mode === 'set'"
            v-model="editForm.password"
            type="password"
            show-password
            maxlength="72"
            placeholder="输入新的访问密码（最多 72 字节）"
            class="u-mt-8"
          />
        </el-form-item>
        <el-form-item label="有效期">
          <el-select v-model="editForm.expire_days" class="u-w-full">
            <el-option label="保持原有效期不变" :value="-1" />
            <el-option label="永久有效" :value="0" />
            <el-option label="1 天" :value="1" />
            <el-option label="7 天" :value="7" />
            <el-option label="30 天" :value="30" />
            <el-option label="1 年" :value="365" />
          </el-select>
        </el-form-item>
        <el-form-item label="增长选项">
          <div class="growth-switches">
            <div class="growth-toggle">
              <el-switch v-model="editForm.forward_query" aria-label="查询参数透传" data-testid="edit-forward-query" />
              <span>查询参数透传</span>
            </div>
            <div class="growth-toggle">
              <el-switch v-model="editForm.conv_track" aria-label="转化追踪" data-testid="edit-conv-track" />
              <span>转化追踪</span>
            </div>
          </div>
        </el-form-item>
        <el-form-item label="链接预览（Open Graph，可选）">
          <div class="og-grid">
            <el-input
              v-model="editForm.og_title"
              placeholder="预览标题，如：春季新品发布会（≤120 字）"
              maxlength="120"
              clearable
            />
            <el-input v-model="editForm.og_description" placeholder="预览描述（≤255 字）" maxlength="255" clearable />
            <div class="og-image-row">
              <el-input
                v-model="editForm.og_image"
                placeholder="预览图片地址 https://…（≤2048 字符）或点击右侧上传"
                maxlength="2048"
                clearable
              />
              <el-button size="small" :loading="editOgUploading" @click="editOgFileInput?.click()">上传图片</el-button>
              <input
                ref="editOgFileInput"
                type="file"
                accept="image/png,image/jpeg,image/webp,image/gif"
                class="og-file-input"
                @change="onEditOgFileChange"
              />
            </div>
          </div>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="editVisible = false">取消</el-button>
        <el-button type="primary" :loading="editSaving" @click="saveEdit">保存</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.pw-hint {
  margin: 0;
  font-size: 12px;
  color: var(--el-text-color-secondary);
  line-height: 1.6;
}
.shell {
  max-width: 1180px;
  margin: 0 auto;
  padding: 0 24px 44px;
}
.member-shell {
  min-height: 100vh;
}

.topbar {
  position: sticky;
  top: 0;
  z-index: 20;
  display: flex;
  align-items: center;
  gap: 18px;
  height: 60px;
  margin-bottom: 22px;
  padding: 0 4px;
  background: color-mix(in srgb, var(--dwz-paper) 88%, transparent);
  backdrop-filter: blur(12px);
  border-bottom: 1px solid var(--dwz-line);
}
.brand {
  display: flex;
  align-items: center;
  gap: 10px;
  color: var(--dwz-ink);
  font-weight: 800;
  font-size: 15px;
  letter-spacing: -0.02em;
  text-decoration: none;
  flex: none;
}
.brand-mark {
  display: grid;
  width: 30px;
  height: 30px;
  place-items: center;
  background: var(--dwz-ink-bg);
  color: var(--dwz-surface);
  border-radius: 8px;
  font-family: var(--dwz-font-mono);
  font-size: 15px;
}
html.dark .brand-mark {
  background: var(--dwz-text);
  color: var(--dwz-paper);
}
.brand-text {
  display: flex;
  flex-direction: column;
  line-height: 1.15;
}
.brand-sub {
  font-size: 8px;
  letter-spacing: 0.14em;
  color: var(--dwz-text-dim);
  font-weight: 600;
}

.member-nav {
  display: flex;
  align-items: center;
  gap: 2px;
  margin-left: 8px;
}
.member-tab {
  height: 34px;
  padding: 0 12px;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--dwz-text-dim);
  font-size: 13px;
  font-weight: 650;
  cursor: pointer;
  transition:
    background-color 0.16s ease,
    color 0.16s ease;
}
.member-tab:hover {
  background: var(--dwz-surface);
  color: var(--dwz-ink);
}
.member-tab.on {
  background: var(--dwz-brand-soft);
  color: var(--dwz-petrol);
}

.user {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}
.user-name {
  font-weight: 650;
  color: var(--dwz-ink);
  font-size: 13px;
}
.home-link {
  font-size: 12.5px;
  color: var(--dwz-petrol);
  text-decoration: none;
  font-weight: 600;
}
.home-link:hover {
  text-decoration: underline;
}

.summary-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin-bottom: 16px;
}
.summary-card {
  padding: 18px 20px;
  background: var(--dwz-surface);
  border: 1px solid var(--dwz-line);
  border-radius: 14px;
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04);
}
.summary-num {
  display: block;
  font-family: var(--dwz-font-mono);
  font-size: 26px;
  font-weight: 700;
  letter-spacing: -0.03em;
  color: var(--dwz-ink);
  font-variant-numeric: tabular-nums;
}
.summary-label {
  display: block;
  margin-top: 4px;
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.verify-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 11px 14px;
  margin-bottom: 16px;
  background: var(--dwz-warn-soft);
  border: 1px solid var(--dwz-warn-line);
  border-radius: 10px;
  color: var(--dwz-warn);
  font-size: 12.5px;
  flex-wrap: wrap;
}

.card {
  padding: 22px;
  margin-bottom: 16px;
  background: var(--dwz-surface);
  border: 1px solid var(--dwz-line);
  border-radius: 14px;
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04);
}
.card h2 {
  margin: 0;
  font-size: 16px;
  font-weight: 800;
  letter-spacing: -0.02em;
  color: var(--dwz-ink);
}
.card-desc {
  margin: 4px 0 0;
  color: var(--dwz-text-dim);
  font-size: 12px;
}

.create-row {
  display: flex;
  gap: 10px;
  flex-wrap: wrap;
  margin-top: 16px;
}
.create-row + .create-row {
  margin-top: 10px;
}
.create-row-options .domain-select,
.create-row-options .expire-select {
  width: 170px;
}
.url-input {
  flex: 1;
  min-width: 240px;
}
.title-input {
  width: 180px;
}
.custom-input,
.password-input {
  width: 170px;
}
.expire-select {
  width: 130px;
}
.domain-hint {
  display: inline-flex;
  align-items: center;
  padding: 0 10px;
  color: var(--dwz-text-dim);
  font-size: 12px;
}

.card-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
}
.card-actions {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}
.search-input {
  width: 200px;
}
.status-select {
  width: 130px;
}

.short-link {
  color: var(--dwz-petrol);
  font-weight: 600;
  text-decoration: none;
  font-family: var(--dwz-font-mono);
  font-size: 12px;
}
.short-link:hover {
  text-decoration: underline;
}
.title-cell {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.title {
  font-weight: 600;
  color: var(--dwz-ink);
  font-size: 13px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 260px;
}
.long {
  color: var(--dwz-text-dim);
  font-size: 12.5px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 260px;
  display: inline-block;
}
.mono {
  font-family: var(--dwz-font-mono);
  font-size: 12px;
  color: var(--dwz-text-dim);
}
.ops {
  display: inline-flex;
  align-items: center;
  gap: 5px;
}
.pager {
  margin-top: 14px;
  display: flex;
  justify-content: flex-end;
}

/* 账户设置 */
.account-card .card-head {
  margin-bottom: 16px;
}
.status-pill {
  display: inline-flex;
  align-items: center;
  height: 22px;
  padding: 0 9px;
  border-radius: 999px;
  font-size: 11px;
  font-weight: 700;
}
.status-pill.ok {
  background: var(--dwz-good-soft);
  color: var(--dwz-good);
}
.status-pill.warn {
  background: var(--dwz-warn-soft);
  color: var(--dwz-warn);
}
.account-grid {
  display: grid;
  gap: 0;
}
.account-item {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 14px 0;
  border-bottom: 1px solid var(--dwz-line);
}
.account-item:last-child {
  border-bottom: 0;
  padding-bottom: 0;
}
.account-icon {
  width: 34px;
  height: 34px;
  flex: none;
  display: grid;
  place-items: center;
  border-radius: 9px;
  background: var(--dwz-brand-soft);
  color: var(--dwz-petrol);
  font-family: var(--dwz-font-mono);
  font-size: 11px;
  font-weight: 700;
}
.account-item--danger .account-icon {
  background: var(--dwz-bad-soft);
  color: var(--dwz-bad);
}
.account-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.account-body b {
  font-size: 13px;
  color: var(--dwz-ink);
  font-weight: 700;
}
.account-body span {
  font-size: 12.5px;
  color: var(--dwz-text);
  overflow-wrap: anywhere;
}
.account-body small {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}
.account-ops {
  display: flex;
  gap: 6px;
  flex: none;
  flex-wrap: wrap;
  justify-content: flex-end;
}

@media (max-width: 900px) {
  .topbar {
    height: auto;
    min-height: 58px;
    padding: 10px 2px;
    flex-wrap: wrap;
    gap: 8px;
  }
  .member-nav {
    order: 3;
    width: 100%;
    margin-left: 0;
    overflow-x: auto;
    padding-bottom: 2px;
  }
  .user-name,
  .home-link {
    display: none;
  }
  .summary-grid {
    grid-template-columns: 1fr;
  }
  .card {
    padding: 16px;
  }
}
@media (max-width: 640px) {
  .shell {
    padding: 0 14px 32px;
  }
  .create-row {
    flex-direction: column;
  }
  .custom-input,
  .password-input,
  .expire-select,
  .domain-select,
  .title-input,
  .url-input,
  .search-input,
  .status-select {
    width: 100%;
  }
  .fetch-title-btn {
    width: 100%;
  }
  .account-item {
    flex-wrap: wrap;
    align-items: flex-start;
  }
  .account-ops {
    width: 100%;
    justify-content: flex-start;
  }
}

.create-result {
  text-align: center;
  padding: 14px;
}
.create-result .result-link {
  display: inline-block;
  padding: 10px 14px;
  background: var(--dwz-surface-2);
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  color: var(--dwz-petrol);
  font-weight: 600;
  text-decoration: none;
  word-break: break-all;
}
.qr-box {
  text-align: center;
}
.qr-canvas {
  display: inline-block;
  padding: 10px;
  background: #fff;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
}
.qr-hint {
  margin-top: 12px;
  font-size: 12px;
  color: var(--dwz-text-dim);
  word-break: break-all;
}
.batch-results {
  margin-top: 14px;
  max-height: 260px;
  overflow-y: auto;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  padding: 8px;
}
.batch-row {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 4px;
  border-bottom: 1px solid var(--dwz-line);
}
.batch-row:last-child {
  border-bottom: none;
}
.batch-url {
  flex: 1;
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.batch-out {
  font-size: 12px;
  color: var(--dwz-petrol);
  text-decoration: none;
}
.batch-err {
  font-size: 12px;
  color: var(--dwz-bad);
}

/* 到期提醒 */
.expire-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 14px;
  padding: 11px 14px;
  border-radius: 10px;
  background: var(--dwz-warn-soft);
  border: 1px solid var(--dwz-warn-line);
  color: var(--dwz-warn);
  font-size: 12.5px;
}

/* 数据中心 */
.data-range {
  display: inline-flex;
  padding: 3px;
  gap: 2px;
  background: var(--dwz-surface-2);
  border: 1px solid var(--dwz-line);
  border-radius: 9px;
}
.range-btn {
  height: 28px;
  padding: 0 12px;
  border: 0;
  border-radius: 6px;
  background: transparent;
  color: var(--dwz-text-dim);
  font-size: 12px;
  font-weight: 650;
  cursor: pointer;
}
.range-btn.on {
  background: var(--dwz-surface);
  color: var(--dwz-petrol);
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.08);
}
.data-loading {
  padding: 36px 0;
  text-align: center;
  color: var(--dwz-text-dim);
  font-size: 13px;
}
.data-kpis {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  margin: 16px 0;
}
.data-kpi {
  padding: 14px 16px;
  border: 1px solid var(--dwz-line);
  border-radius: 11px;
  background: var(--dwz-surface-2);
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.data-kpi b {
  font-size: 22px;
  font-weight: 700;
  color: var(--dwz-ink);
  letter-spacing: -0.02em;
}
.data-kpi span {
  font-size: 12px;
  color: var(--dwz-text-dim);
}
.data-block {
  margin-top: 18px;
}
.data-block h3 {
  margin: 0 0 10px;
  font-size: 13px;
  font-weight: 700;
  color: var(--dwz-ink);
}
.trend-bars {
  display: flex;
  align-items: flex-end;
  gap: 6px;
  height: 150px;
  padding: 12px 14px 8px;
  border: 1px solid var(--dwz-line);
  border-radius: 11px;
  background: var(--dwz-surface-2);
}
.trend-col {
  flex: 1;
  min-width: 0;
  height: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
  justify-content: flex-end;
  gap: 6px;
}
.trend-bar {
  width: 100%;
  max-width: 34px;
  border-radius: 5px 5px 2px 2px;
  background: var(--dwz-petrol);
  opacity: 0.85;
  transition: height 0.2s ease;
}
.trend-col:hover .trend-bar {
  opacity: 1;
}
.trend-label {
  font-size: 10px;
  color: var(--dwz-text-dim);
  white-space: nowrap;
}
.data-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px 22px;
}
.rank-list {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 8px;
}
.rank-list li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  padding: 8px 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 9px;
  background: var(--dwz-surface-2);
  font-size: 12.5px;
}
.rank-list li .short-link {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.rank-count {
  font-weight: 700;
  color: var(--dwz-ink);
  flex: none;
}

/* 移动端卡片列表 */
.link-cards {
  display: none;
}
.link-card {
  padding: 14px;
  border: 1px solid var(--dwz-line);
  border-radius: 12px;
  background: var(--dwz-surface);
  display: grid;
  gap: 8px;
}
.link-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.link-card__head .short-link {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.link-card__title {
  font-weight: 650;
  font-size: 13px;
  color: var(--dwz-ink);
}
.link-card__url {
  font-size: 12px;
  color: var(--dwz-text-dim);
  word-break: break-all;
  line-height: 1.5;
}
.link-card__meta {
  display: flex;
  justify-content: space-between;
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}
.link-card__ops {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  padding-top: 4px;
  border-top: 1px solid var(--dwz-line);
}
.link-card__ops .el-button {
  margin-left: 0;
}
@media (max-width: 640px) {
  .data-kpis {
    grid-template-columns: 1fr;
  }
  .data-grid {
    grid-template-columns: 1fr;
  }
  .desktop-table {
    display: none;
  }
  .link-cards {
    display: grid;
    gap: 10px;
    margin-top: 12px;
  }
}

/* 游客认领 */
.claim-banner {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 14px;
  padding: 11px 14px;
  border-radius: 10px;
  background: var(--dwz-brand-soft);
  border: 1px solid color-mix(in srgb, var(--dwz-petrol) 25%, var(--dwz-line));
  color: var(--dwz-petrol);
  font-size: 12.5px;
}

/* 分组与批量操作 */
.group-input {
  width: 150px;
}
.group-filter-input {
  width: 130px;
}
.group-empty {
  color: var(--dwz-text-dim);
}
.batch-bar {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
  padding: 9px 12px;
  border: 1px solid color-mix(in srgb, var(--dwz-petrol) 25%, var(--dwz-line));
  border-radius: 10px;
  background: var(--dwz-brand-soft);
}
.batch-bar__count {
  font-size: 12.5px;
  color: var(--dwz-petrol);
  font-weight: 650;
  margin-right: 4px;
}
.batch-bar .el-button {
  margin-left: 0;
}
.link-card__title {
  display: flex;
  align-items: center;
  gap: 6px;
  flex-wrap: wrap;
}

/* 导入拖拽 */
.import-drop {
  margin: 10px 0 6px;
  padding: 18px 14px;
  border: 1px dashed color-mix(in srgb, var(--dwz-petrol) 40%, var(--dwz-line));
  border-radius: 10px;
  background: var(--dwz-surface-2);
  color: var(--dwz-text-dim);
  font-size: 12.5px;
  text-align: center;
  cursor: pointer;
  transition:
    background-color 0.15s ease,
    border-color 0.15s ease;
}
.import-drop:hover,
.import-drop.is-dragging {
  border-color: var(--dwz-petrol);
  background: var(--dwz-brand-soft);
  color: var(--dwz-petrol);
}
.import-tools {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 8px;
}
.import-tools__hint {
  font-size: 11px;
  color: var(--dwz-text-dim);
}
@media (max-width: 640px) {
  .group-input,
  .group-filter-input {
    width: 100%;
  }
}

/* ---------------- v1.24 增长选项与 OG 预览 ---------------- */
.create-row-growth {
  align-items: center;
  gap: 18px;
}

.growth-switches {
  display: flex;
  flex-wrap: wrap;
  gap: 18px;
}

.growth-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 13px;
  color: var(--el-text-color-regular);
}

.og-grid {
  display: flex;
  flex-direction: column;
  gap: 8px;
  width: 100%;
}

.og-image-row {
  display: flex;
  gap: 8px;
  align-items: center;
}

.og-image-row .el-input {
  flex: 1;
}

.og-file-input {
  display: none;
}

.growth-hint {
  font-size: 12px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}
</style>
