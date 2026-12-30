<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { confirmDanger } from '@/utils/confirm'
import type { TableInstance } from 'element-plus'
import {
  Search,
  Plus,
  Delete,
  DocumentCopy,
  EditPen,
  Download,
  Upload,
  Position,
  TrendCharts,
  CircleCheck,
  DeleteFilled,
  RefreshLeft,
  Guide,
  Share,
  Clock,
  ArrowDown,
  PriceTag
} from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import {
  listShortUrls,
  removeShortUrl,
  batchRemoveShortUrls,
  batchUpdateShortUrls,
  exportShortUrlsCsv,
  importShortUrls,
  importShortUrlsRemote,
  previewImportShortUrls,
  getShortUrlStats,
  checkShortUrl,
  restoreShortUrl,
  exportShortUrlQRCodes,
  enableShortUrlPublicStats,
  disableShortUrlPublicStats,
  seedDemoData,
  listShortUrlRules,
  saveShortUrlRules,
  batchReplaceShortUrls,
  getShortUrlHistory,
  type ShortUrl,
  type ShortUrlQuery,
  type ShortUrlStatus,
  type LinkStat,
  type ImportPreviewResult,
  type BatchReplaceResult,
  type ShortUrlHistoryEntry
} from '@/api/short-urls'
import { listDomains, type Domain } from '@/api/domains'
import { batchTagShortUrls, listTags, type Tag } from '@/api/tags'
import { SHORT_URL_STATUS, URL_CATEGORIES, categoryName, shortUrlOf } from '@/utils/constants'
import { copyText } from '@/utils/clipboard'
import { buildImportErrorCsv } from '@/utils/importErrors'
import { useListPage } from '@/composables/useListPage'
import { useResponsive } from '@/composables/useResponsive'
import { notifySyncResult, useBatchAction } from '@/composables/useBatchAction'
import { useExportCsv } from '@/composables/useExportCsv'
import ShortUrlForm from './ShortUrlForm.vue'
import TagManagerDialog from '@/components/TagManagerDialog.vue'
import TagChip from '@/components/TagChip.vue'
import TagSelect from '@/components/TagSelect.vue'
import QRCodeBatchDialog, { type QRBatchPayload } from '@/components/QRCodeBatchDialog.vue'
import LinkStatsDialog, { type NormalizedStat } from '@/components/LinkStatsDialog.vue'
import LinkRulesDialog from '@/components/LinkRulesDialog.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'
import EmptyState from '@/components/EmptyState.vue'
import { t } from '@/i18n'

const tableRef = ref<TableInstance>()
const route = useRoute()
const router = useRouter()
// 表单弹窗状态提前声明：?new=1 的 immediate watcher 在 setup 阶段就会调用 openCreate()
const formVisible = ref(false)
const editingRow = ref<ShortUrl | null>(null)

/**
 * 列表骨架：分页 / 筛选（含日期范围）/ 排序 / 批量选择 / 竞态防护
 * 全部由 useListPage 提供；本页只保留派生字段组装与业务动作。
 * 窄屏下分页器自动收敛布局（jumper/sizes 在 <=640px 会溢出容器）。
 */
const page = useListPage<ShortUrl>({
  perPage: 20,
  perPageOptions: [10, 20, 50, 100],
  filters: {
    keyword: '',
    status: '' as ShortUrlStatus | '',
    health: '' as string,
    category_id: '' as number | '',
    domain_id: '' as number | '',
    date_start: '',
    date_end: '',
    sort: 'created_at',
    order: 'desc',
    include_deleted: 0 as 0 | 1
  },
  fetcher: (params) => listShortUrls(buildParams(params)),
  errorMessage: '加载短链列表失败'
})

// 暴露给模板与业务逻辑的列表状态（其余能力通过 `page` 命名空间访问）
const { rows, total, loading, selected, pagerLayout, hasLoaded, refreshing, perPage } = page
// 响应式：≤1200px 使用卡片视图（避免宽表在平板/小笔记本挤压操作列）；
// 1201–1366px 保留表格但隐藏次要列（由 Element Plus 重算列宽，不再用 CSS display:none）。
const { isCompact, isNarrow } = useResponsive()
const handleSearch = page.search
const loadData = page.reload
const { handlePageChange, handleSizeChange } = page

/** 首屏骨架：仅首次加载时展示，后续翻页/筛选保留旧内容（仅顶部细进度条） */
const showSkeleton = computed(() => loading.value && !hasLoaded.value)
/** 骨架行数取当前分页 page-size，保证数据到达后无高度跳动 */
const skeletonRows = computed(() => Math.min(perPage.value || 20, 20))
/** 骨架列宽与真实列（选择 / 短码 / 目标 URL / 点击数 / 状态 / 分组 / 操作）对齐 */
const skeletonWidths = computed(() =>
  isNarrow.value
    ? ['44px', 'minmax(130px, 1fr)', 'minmax(146px, 1fr)', '108px', '80px', '104px', '190px']
    : ['44px', 'minmax(130px, 1fr)', 'minmax(146px, 1fr)', '108px', '80px', '88px', '104px', '138px', '190px']
)

// 批量删除复用 useBatchAction 的确认/结果契约（含公共库同步失败提示）
const batch = useBatchAction<ShortUrl>()

const keyword = page.filterRef<string>('keyword')
const statusFilter = page.filterRef<ShortUrlStatus | ''>('status')
/** 目标健康状态筛选（P1-5）：healthy / warning / broken / unknown */
const healthFilter = page.filterRef<string>('health')
const HEALTH_OPTIONS = [
  { value: 'broken', label: '目标失效' },
  { value: 'warning', label: '目标待观察' },
  { value: 'healthy', label: '目标正常' },
  { value: 'unknown', label: '未巡检' }
] as const
const HEALTH_LABEL: Record<string, string> = {
  healthy: '目标正常',
  warning: '目标待观察',
  broken: '目标失效',
  unknown: '未巡检'
}
function healthLabel(row: ShortUrl): string {
  return t(HEALTH_LABEL[row.health_status ?? 'unknown'] ?? HEALTH_LABEL.unknown)
}
function healthDetail(row: ShortUrl): string {
  const parts = [healthLabel(row)]
  if (row.health_http_status) parts.push(`HTTP ${row.health_http_status}`)
  if (row.health_error) parts.push(row.health_error)
  if (row.health_checked_at) {
    parts.push(t('检查于 {time}', { time: dayjs(row.health_checked_at).format('MM-DD HH:mm') }))
  }
  return parts.join(' · ')
}
const categoryFilter = page.filterRef<number | ''>('category_id')
const domainFilter = page.filterRef<number | ''>('domain_id')

// #43：域名筛选。后端一直支持 domain_id（本列表页第 4 个筛选维度），此前前端没有
// 可发的字段，第 9 批新加的 idx_domain_created 索引因此在后台无人使用。
const domainOptions = ref<Domain[]>([])
void listDomains(1)
  .then((rows) => {
    domainOptions.value = rows
  })
  .catch(() => {
    ElMessage.warning('域名列表加载失败，域名筛选暂不可用')
  })

// v1.40 链接标签：筛选下拉与列表胶囊共用同一份工作区标签池。
const allTags = ref<Tag[]>([])
const tagFilter = ref<number[]>([])
const tagManagerVisible = ref(false)
async function loadTags() {
  try {
    const rows = await listTags()
    allTags.value = Array.isArray(rows) ? rows : []
    // 标签被删除后，清掉筛选里已不存在的 ID，避免列表空得莫名其妙。
    const valid = new Set(allTags.value.map((tg) => tg.id))
    tagFilter.value = tagFilter.value.filter((id) => valid.has(id))
  } catch {
    allTags.value = []
  }
}
void loadTags()

const dateStart = page.filterRef<string>('date_start')
const dateEnd = page.filterRef<string>('date_end')

/** 回收站视图开关：为 1 时只看已删除短链 */
const showTrash = computed(() => page.filters.value.include_deleted === 1)

/** 日期范围：date_start/date_end ↔ el-date-picker 的 [start, end] */
const dateRange = computed({
  get: (): [string, string] | null =>
    dateStart.value && dateEnd.value ? ([String(dateStart.value), String(dateEnd.value)] as [string, string]) : null,
  set: (value: [string, string] | null) => {
    page.setFilters({ date_start: value?.[0] ?? '', date_end: value?.[1] ?? '' })
  }
})

/** 高级筛选折叠区：健康状态 / 域名 / 日期范围；已启用任一条件时自动展开 */
const advancedOpen = ref(false)
const advancedCount = computed(
  () =>
    [healthFilter.value, domainFilter.value, dateStart.value, dateEnd.value, tagFilter.value.length ? 1 : ''].filter(
      (v) => v !== '' && v !== null && v !== undefined
    ).length
)
watch(
  advancedCount,
  (count) => {
    advancedOpen.value = count > 0
  },
  { immediate: true }
)

/** 顶栏「新建短链」带 ?new=1 进入：打开创建弹窗后清理 new，保留其它列表 query */
function consumeNewQuery() {
  if (route.query.new !== '1') return
  openCreate()
  // 等本页挂载完成再清理 query；若路由替换与导航提交发生竞态，再用 history
  // 兜底确保地址栏的 new=1 一定被移除（弹窗已经由 openCreate 打开）。
  void nextTick(async () => {
    await router.isReady()
    const current = router.currentRoute.value
    if (current.query.new !== '1') return
    const query = { ...current.query }
    delete query.new
    try {
      await router.replace({ path: current.path, query, hash: current.hash })
    } catch {
      /* 路由替换被并发导航取消时由下方 history 兜底 */
    }
    if (new URLSearchParams(window.location.search).get('new') === '1') {
      const resolved = router.resolve({ path: current.path, query, hash: current.hash })
      window.history.replaceState(window.history.state, '', resolved.href)
    }
  })
}
watch(
  () => route.query.new,
  (value) => {
    if (value === '1') consumeNewQuery()
  },
  { immediate: true }
)

/**
 * 请求参数组装：useListQuery 负责分页与筛选透传，
 * 页面在此补上 include_deleted（回收站视图）与日期范围的 date_from/date_to 转换。
 */
function buildParams(params: Record<string, unknown>): ShortUrlQuery {
  const next = { ...params } as ShortUrlQuery & { date_start?: string; date_end?: string }
  delete next.date_start
  delete next.date_end
  next.include_deleted = showTrash.value ? 1 : 0
  next.date_from = dateStart.value ? dayjs(String(dateStart.value)).format('YYYY-MM-DD') : ''
  next.date_to = dateEnd.value ? dayjs(String(dateEnd.value)).format('YYYY-MM-DD') : ''
  next.tag_ids = tagFilter.value.length ? tagFilter.value.join(',') : ''
  return next
}

function toggleTrash() {
  page.setFilters({ include_deleted: showTrash.value ? 0 : 1 })
  void page.load()
}

async function handleRestore(row: ShortUrl) {
  try {
    await confirmDanger(`确定恢复短链「${row.uid}」吗？恢复后链接将重新可用。`, '恢复短链确认', {
      confirmButtonText: '恢复短链'
    })
  } catch {
    return
  }
  try {
    await restoreShortUrl(row.id)
    ElMessage.success('短链已恢复')
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '恢复失败')
  }
}

/** 重置：清空全部筛选（含日期范围），回到第 1 页 */
function handleReset() {
  tagFilter.value = []
  page.resetFilters()
  void page.search()
}

function handleSortChange({ prop, order }: { prop: string | null; order: string | null }) {
  page.setFilters(
    {
      sort: prop && ['created_at', 'clicks'].includes(prop) ? prop : 'created_at',
      order: order === 'ascending' ? 'asc' : 'desc'
    },
    { resetPage: false }
  )
  void loadData()
}

/* ---------------- 行操作 ---------------- */

async function handleCopy(row: ShortUrl) {
  const url = shortUrlOf(row)
  if (!url) {
    ElMessage.error('后端未返回该短链的完整地址，请刷新后重试')
    return
  }
  try {
    await copyText(url)
    ElMessage.success(`已复制：${url}`)
  } catch {
    ElMessage.error('复制失败，请手动复制')
  }
}

/** 移动端卡片勾选：与桌面表格共用同一份 selected，批量按钮/计数保持一致 */
function toggleCardSelect(row: ShortUrl, checked: boolean) {
  const next = new Map<number, ShortUrl>()
  for (const r of selected.value) next.set(r.id, r)
  if (checked) next.set(row.id, row)
  else next.delete(row.id)
  page.setSelected([...next.values()])
}

/** 取消选择：同时清空桌面表格勾选与移动端卡片勾选（两者共用 selected） */
function handleClearSelection() {
  tableRef.value?.clearSelection()
  page.clearSelection()
}

/** 行内「更多」菜单命令：桌面表格与移动端卡片共用，复用原有处理函数。 */
function handleRowCommand(command: string, row: ShortUrl) {
  switch (command) {
    case 'rules':
      openRules(row)
      break
    case 'visit': {
      const url = shortUrlOf(row)
      if (!url) {
        ElMessage.error('后端未返回该短链的完整地址，请刷新后重试')
        break
      }
      window.open(url, '_blank', 'noopener,noreferrer')
      break
    }
    case 'share':
      void handlePublicStatsShare(row)
      break
    case 'check':
      void handleCheck(row)
      break
    case 'history':
      void openHistory(row)
      break
    case 'restore':
      void handleRestore(row)
      break
    case 'remove':
      void handleRemove(row)
      break
  }
}

/** 页头「更多」菜单：导出 CSV / 回收站 / 标签管理 */
function handleHeaderCommand(command: string) {
  if (command === 'export') handleExport()
  else if (command === 'trash') toggleTrash()
  else if (command === 'tags') tagManagerVisible.value = true
}

/** 表单保存后同时刷新列表与标签池（新建时可能顺带创建了新标签） */
function handleFormSaved() {
  void loadTags()
  void loadData()
}

function openCreate() {
  editingRow.value = null
  formVisible.value = true
}

const emptyDemoBusy = ref(false)
async function handleEmptySeedDemo() {
  emptyDemoBusy.value = true
  try {
    const res = await seedDemoData()
    if (res.created > 0) ElMessage.success(`已生成 ${res.created} 条示例短链，带有演示点击数据`)
    else ElMessage.info(`当前工作区已有 ${res.existing} 条示例短链`)
    await loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '生成示例数据失败')
  } finally {
    emptyDemoBusy.value = false
  }
}

function openEdit(row: ShortUrl) {
  editingRow.value = row
  formVisible.value = true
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
    trend: s.trend,
    referrers: s.referrers,
    referrer_types: s.referrer_types ?? [],
    devices: s.devices ?? [],
    browsers: s.browsers ?? [],
    countries: s.countries ?? []
  }
})

async function handleCheck(row: ShortUrl) {
  try {
    const r = await checkShortUrl(row.id)
    if (r.ok) {
      ElMessage.success(`目标可达（HTTP ${r.status}）`)
    } else {
      ElMessage.warning(`目标不可达（HTTP ${r.status || '无响应'}${r.error ? '：' + r.error : ''}）`)
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '检查失败')
  }
}

/* ---------------- 条件跳转规则（v1.16） ---------------- */
const rulesVisible = ref(false)
const rulesLink = ref<ShortUrl | null>(null)

function openRules(row: ShortUrl) {
  rulesLink.value = row
  rulesVisible.value = true
}

/* ---------------- 公开只读统计分享（v1.31） ---------------- */
function publicStatsShareURL(row: ShortUrl): string {
  return row.public_stats_token ? `${window.location.origin}/share/${row.public_stats_token}` : ''
}

async function handlePublicStatsShare(row: ShortUrl) {
  try {
    if (!row.public_stats_token) {
      const res = await enableShortUrlPublicStats(row.id)
      if (res.url) await copyText(res.url)
      ElMessage.success('已开启公开统计分享，链接已复制')
      await loadData()
      return
    }
    const url = publicStatsShareURL(row)
    try {
      await ElMessageBox.confirm(`公开统计链接：${url}\n关闭后该链接立即失效，访客将看到 404 页面。`, '公开统计分享', {
        confirmButtonText: '关闭分享',
        cancelButtonText: '复制链接',
        distinguishCancelAndClose: true,
        type: 'info'
      })
      await disableShortUrlPublicStats(row.id)
      ElMessage.success('已关闭公开统计分享')
      await loadData()
    } catch (action) {
      if (action === 'cancel') {
        await copyText(url)
        ElMessage.success('已复制公开统计链接')
      }
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '公开统计分享操作失败')
  }
}

async function handleStats(row: ShortUrl) {
  statsVisible.value = true
  statsLoading.value = true
  stats.value = null
  try {
    stats.value = await getShortUrlStats(row.id)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载统计失败')
  } finally {
    statsLoading.value = false
  }
}

async function handleRemove(row: ShortUrl) {
  try {
    await confirmDanger(`确定删除短链「${row.uid}」吗？删除后该短码将立即失效，且此操作不可撤销。`, '删除短链确认', {
      confirmButtonText: '删除短链'
    })
  } catch {
    return
  }
  try {
    const res = await removeShortUrl(row.id)
    // 本地已删除，但公共跳转库(wjoy_log)未同步成功：统一走同步失败契约提示，
    // 避免「界面已删、链接仍可访问」的误判（文案见 useBatchAction）
    notifySyncResult(res, '删除成功')
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除失败')
  }
}

/* ---------------- 批量二维码导出 ---------------- */
const qrVisible = ref(false)

/** 预览用：勾选列表第一条短链的地址（后端下发的绝对地址） */
const qrPreviewUrl = computed(() => shortUrlOf(selected.value[0] ?? {}))

function openQRExport() {
  if (!page.ensureSelection()) return
  qrVisible.value = true
}

function exportQR(payload: QRBatchPayload): Promise<Blob> {
  return exportShortUrlQRCodes({ ids: selected.value.map((r) => r.id), ...payload })
}

const batchEditVisible = ref(false)
const batchStatus = ref<number | ''>('')
const batchExpire = ref(0)
const batchUpdating = ref(false)

function openBatchEdit() {
  // 未勾选统一提示（与批量删除共用同一份文案）
  if (!page.ensureSelection()) return
  batchStatus.value = ''
  batchExpire.value = 0
  batchEditVisible.value = true
}

async function submitBatchEdit() {
  const data: { status?: number; expire_days?: number } = {}
  if (batchStatus.value !== '') data.status = Number(batchStatus.value)
  if (batchExpire.value === -1) {
    data.expire_days = 0 // 永久有效：清空有效期
  } else if (batchExpire.value > 0) {
    data.expire_days = batchExpire.value
  }
  if (Object.keys(data).length === 0) {
    ElMessage.warning('请选择要修改的状态或有效期')
    return
  }
  batchUpdating.value = true
  try {
    const r = await batchUpdateShortUrls(
      selected.value.map((s) => s.id),
      data
    )
    ElMessage.success(`已更新 ${r.updated} 条短链`)
    batchEditVisible.value = false
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量更新失败')
  } finally {
    batchUpdating.value = false
  }
}

/* ---------------- v1.40 批量打标签 ---------------- */
const batchTagVisible = ref(false)
const batchTagMode = ref<'add' | 'remove'>('add')
const batchTagIds = ref<number[]>([])
const batchTagging = ref(false)

function openBatchTag() {
  if (!page.ensureSelection()) return
  batchTagMode.value = 'add'
  batchTagIds.value = []
  batchTagVisible.value = true
}

async function submitBatchTag() {
  if (!batchTagIds.value.length) {
    ElMessage.warning('请选择要处理的标签')
    return
  }
  batchTagging.value = true
  try {
    const res = await batchTagShortUrls({
      ids: selected.value.map((s) => s.id),
      ...(batchTagMode.value === 'add' ? { add_tag_ids: batchTagIds.value } : { remove_tag_ids: batchTagIds.value })
    })
    ElMessage.success(`已更新 ${res.updated} 条短链（新增 ${res.added} 个、移除 ${res.removed} 个标签关联）`)
    batchTagVisible.value = false
    void loadTags()
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量打标签失败')
  } finally {
    batchTagging.value = false
  }
}

/* ---------------- v1.32 批量查找替换 ---------------- */
const replaceVisible = ref(false)
const replaceOld = ref('')
const replaceNew = ref('')
const replacePreview = ref<BatchReplaceResult | null>(null)
const replaceLoading = ref(false)
const replaceApplying = ref(false)

function openBatchReplace() {
  if (!selected.value.length) {
    ElMessage.warning('请先勾选要替换的短链')
    return
  }
  replaceOld.value = ''
  replaceNew.value = ''
  replacePreview.value = null
  replaceVisible.value = true
}

async function previewBatchReplace() {
  const oldText = replaceOld.value.trim()
  if (!oldText) {
    ElMessage.warning('请填写要查找的文本')
    return
  }
  if (oldText === replaceNew.value.trim()) {
    ElMessage.warning('查找文本与替换文本不能相同')
    return
  }
  replaceLoading.value = true
  try {
    replacePreview.value = await batchReplaceShortUrls({
      ids: selected.value.map((r) => r.id),
      old: oldText,
      new: replaceNew.value.trim(),
      dry_run: true
    })
    if (!replacePreview.value.matched) ElMessage.info('没有匹配的短链')
  } catch (err) {
    replacePreview.value = null
    ElMessage.error(err instanceof Error ? err.message : '预览替换结果失败')
  } finally {
    replaceLoading.value = false
  }
}

async function applyBatchReplace() {
  if (!replacePreview.value) {
    await previewBatchReplace()
  }
  const preview = replacePreview.value as BatchReplaceResult | null
  if (!preview || !preview.matched) return
  if (preview.skipped > 0) {
    ElMessage.warning('存在校验不通过的短链，请调整替换内容')
    return
  }
  try {
    await ElMessageBox.confirm(
      `将修改 ${preview.matched} 条短链的目标地址，替换后不可自动撤销，是否继续？`,
      '确认批量替换',
      { confirmButtonText: '执行替换', cancelButtonText: '取消', type: 'warning' }
    )
  } catch {
    return
  }
  replaceApplying.value = true
  try {
    const res = await batchReplaceShortUrls({
      ids: selected.value.map((r) => r.id),
      old: replaceOld.value.trim(),
      new: replaceNew.value.trim(),
      dry_run: false
    })
    ElMessage.success(`已替换 ${res.updated} 条短链`)
    replaceVisible.value = false
    await loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '批量替换失败')
  } finally {
    replaceApplying.value = false
  }
}

/* ---------------- v1.32 链接变更历史 ---------------- */
const historyVisible = ref(false)
const historyLoading = ref(false)
const historyRows = ref<ShortUrlHistoryEntry[]>([])
const historyTarget = ref<ShortUrl | null>(null)
const HISTORY_ACTION_LABELS: Record<string, string> = {
  short_url_create: '创建短链',
  short_url_update: '编辑短链',
  short_url_delete: '删除短链',
  short_url_restore: '恢复短链',
  short_url_batch_replace: '批量查找替换',
  short_url_public_stats_enable: '开启公开统计分享',
  short_url_public_stats_disable: '关闭公开统计分享'
}

function historyActionLabel(action: string): string {
  return HISTORY_ACTION_LABELS[action] || action
}

function historyDetail(entry: ShortUrlHistoryEntry): string {
  const d = entry.detail
  if (!d || typeof d !== 'object') return '—'
  if (typeof d.before === 'string' && typeof d.after === 'string') return `${d.before} → ${d.after}`
  if (typeof d.uid === 'string') return d.uid
  if (d.lead_id !== undefined) return `留资记录 #${d.lead_id}`
  try {
    return JSON.stringify(d).slice(0, 140)
  } catch {
    return '—'
  }
}

async function openHistory(row: ShortUrl) {
  historyTarget.value = row
  historyRows.value = []
  historyVisible.value = true
  historyLoading.value = true
  try {
    historyRows.value = (await getShortUrlHistory(row.id)) || []
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '加载变更历史失败')
  } finally {
    historyLoading.value = false
  }
}

/** 批量删除：确认 → 执行 → 同步失败契约提示 → 刷新，统一交给 useBatchAction */
async function handleBatchRemove() {
  batch.setSelected(selected.value)
  const ok = await batch.execute((ids) => batchRemoveShortUrls(ids), {
    confirm: {
      title: '批量删除',
      message: (ids) => `确定批量删除选中的 ${ids.length} 条短链吗？此操作不可撤销。`,
      confirmButtonText: '全部删除'
    },
    syncMessages: {
      batch:
        '本地已删除，但部分公共库(wjoy_log)同步失败，这些短码可能仍可通过 PHP 路径访问，系统将在 30 分钟内自动补偿。'
    },
    errorMessage: '批量删除失败'
  })
  if (ok) void loadData()
}

/** 导出：筛选条件与列表一致，仅忽略分页（导出全部匹配行） */
const { exporting, exportCsv } = useExportCsv({
  fetcher: () => exportShortUrlsCsv(buildParams(page.buildParams())),
  filename: 'short-urls'
})

function handleExport() {
  void exportCsv()
}

function truncateUrl(url: string, len = 46): string {
  return url.length > len ? url.slice(0, len) + '…' : url
}

/* ---------------- 导入 ---------------- */

const importVisible = ref(false)
const importing = ref(false)
// 导入方式（v1.20）：file=上传/粘贴导出文件；remote=直连三方平台 REST API 拉取
const importMode = ref<'file' | 'remote'>('file')
const importRemoteSource = ref<'shlink' | 'kutt' | 'bitly'>('shlink')
const importRemoteUrl = ref('')
const importRemoteKey = ref('')
const importRemoteMax = ref(500)
const importFormat = ref<'csv' | 'json' | 'sql'>('csv')
const importSource = ref<'generic' | 'bitly' | 'yourls' | 'kutt' | 'shlink'>('generic')
const importContent = ref('')
const importFileName = ref('')
const importFileInput = ref<HTMLInputElement | null>(null)
// 文件导入三步向导（v1.23）：0 填写内容 → 1 预览校验 → 2 导入结果；远端 API 拉取保持直连导入
const importStep = ref<0 | 1 | 2>(0)
const importPreview = ref<ImportPreviewResult | null>(null)
const previewing = ref(false)
const importResult = ref<{ ok: number; fail: number; errors: string[] } | null>(null)
const importErrorEl = ref<HTMLElement | null>(null)

/** 导入来源（v1.18）：三方短链平台导出文件按表头/字段别名解析为统一导入行 */
const IMPORT_SOURCES = [
  {
    value: 'generic',
    label: '通用 CSV / JSON',
    hint: 'CSV 每行一条：url,title,custom,expire_days；或 JSON 数组 [{url,title,custom,expire_days}]',
    format: 'csv'
  },
  {
    value: 'bitly',
    label: 'Bitly 导出',
    hint: '支持 Bitly 导出 CSV / JSON：long_url / Long URL / Link 作为目标，Title 作为标题，Back half 作为自定义短码（需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，否则自动生成）',
    format: 'csv'
  },
  {
    value: 'yourls',
    label: 'YOURLS 导出',
    hint: '支持 YOURLS 数据库导出文件（mysqldump / phpMyAdmin 的 .sql，自动读取 yourls_url 表）及 CSV / JSON：keyword 作为自定义短码（需为 1-3 段、每段 3-16 位小写字母、数字、连字符或下划线，否则自动生成），url 作为目标，title 作为标题',
    format: 'sql'
  },
  {
    value: 'kutt',
    label: 'Kutt 导出',
    hint: '支持 Kutt JSON / CSV：target 作为目标，customurl / slug 作为自定义短码，description 作为标题',
    format: 'json'
  },
  {
    value: 'shlink',
    label: 'Shlink 导出',
    hint: '支持 Shlink API JSON（shortUrls.data 数组）或 CSV：longUrl 作为目标，shortCode 作为自定义短码，title 作为标题',
    format: 'json'
  }
] as const

const importSourceHint = computed(() => IMPORT_SOURCES.find((s) => s.value === importSource.value)?.hint ?? '')

function handleImportSourceChange() {
  const preset = IMPORT_SOURCES.find((s) => s.value === importSource.value)
  if (preset) importFormat.value = preset.format
}

/** 选择本地导出文件读入文本框（仅在本机读取，不上传到第三方） */
function triggerImportFile() {
  importFileInput.value?.click()
}

function handleImportFileChange(e: Event) {
  const input = e.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file) return
  if (file.size > 3 * 1024 * 1024) {
    ElMessage.warning('文件不能超过 3 MB（单次最多导入 500 条）')
    return
  }
  const reader = new FileReader()
  reader.onload = () => {
    importContent.value = String(reader.result ?? '')
    importFileName.value = file.name
    importResult.value = null
    if (importSource.value === 'yourls' && /\.sql$/i.test(file.name)) importFormat.value = 'sql'
    ElMessage.success(`已读取文件：${file.name}`)
  }
  reader.onerror = () => ElMessage.error('读取文件失败')
  reader.readAsText(file)
}

/** 复制全部导入错误，便于批量排查/回填 */
async function copyImportErrors() {
  const errs = importResult.value?.errors ?? []
  if (!errs.length) return
  try {
    await copyText(errs.map((e, i) => `${i + 1}. ${e}`).join('\n'))
    ElMessage.success(`已复制 ${errs.length} 条错误`)
  } catch {
    ElMessage.error('复制失败，请手动选择复制')
  }
}

function openImport() {
  importResult.value = null
  importPreview.value = null
  importStep.value = 0
  importContent.value = ''
  importFileName.value = ''
  importSource.value = 'generic'
  importFormat.value = 'csv'
  importMode.value = 'file'
  importRemoteSource.value = 'shlink'
  importRemoteUrl.value = ''
  importRemoteKey.value = ''
  importRemoteMax.value = 500
  importVisible.value = true
}

function handleImportModeChange() {
  importStep.value = 0
  importPreview.value = null
  importResult.value = null
}

const REMOTE_IMPORT_HINTS: Record<string, string> = {
  shlink: '直连 Shlink REST API（GET /rest/v3/short-urls，X-Api-Key），自动分页拉取，最多 500 条。',
  kutt: '直连 Kutt REST API（GET /api/v2/links，X-API-Key），自动分页拉取，最多 500 条。',
  bitly: '直连 Bitly API（GET /v4/bitlinks，Bearer Token，服务地址默认 https://api-ssl.bitly.com），最多 500 条。'
}

/** 第 1 步 → 第 2 步：调用预览接口校验（不落库） */
async function handleImportPreview() {
  if (!importContent.value.trim()) {
    ElMessage.warning('请输入要导入的内容')
    return
  }
  previewing.value = true
  importResult.value = null
  try {
    importPreview.value = await previewImportShortUrls({
      format: importFormat.value,
      content: importContent.value,
      source: importSource.value
    })
    importStep.value = 1
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '预览校验失败')
  } finally {
    previewing.value = false
  }
}

/** 第 2 步 → 第 3 步：确认后执行真正的导入 */
async function handleImport() {
  if (!importContent.value.trim()) {
    ElMessage.warning('请输入要导入的内容')
    importStep.value = 0
    return
  }
  importing.value = true
  importResult.value = null
  try {
    const res = await importShortUrls({
      format: importFormat.value,
      content: importContent.value,
      source: importSource.value
    })
    importResult.value = { ok: res.total, fail: res.errors.length, errors: res.errors }
    importStep.value = 2
    ElMessage.success(`导入完成：成功 ${res.total} 条，失败 ${res.errors.length} 条`)
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '导入失败')
  } finally {
    importing.value = false
  }
}

/** 远端 API 拉取：保持一步直连导入（formats 由服务端自动解析） */
async function handleImportRemote() {
  if (!importRemoteUrl.value.trim() || !importRemoteKey.value.trim()) {
    ElMessage.warning('请填写远端服务地址与 API 密钥')
    return
  }
  importing.value = true
  importResult.value = null
  try {
    const res = await importShortUrlsRemote({
      source: importRemoteSource.value,
      base_url: importRemoteUrl.value.trim(),
      api_key: importRemoteKey.value.trim(),
      max_items: Math.max(1, Math.min(500, Number(importRemoteMax.value) || 500))
    })
    importResult.value = { ok: res.total, fail: res.errors.length, errors: res.errors }
    ElMessage.success(`导入完成：成功 ${res.total} 条，失败 ${res.errors.length} 条`)
    void loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '导入失败')
  } finally {
    importing.value = false
  }
}

/** 结果页：下载失败明细 CSV（客户端生成，带 BOM，可直接用 Excel 打开） */
function downloadImportErrors() {
  const errs = importResult.value?.errors ?? []
  if (!errs.length) return
  const csv = buildImportErrorCsv(errs, importPreview.value?.rows ?? [])
  const blob = new Blob([csv], { type: 'text/csv;charset=utf-8' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `import-errors-${dayjs().format('YYYYMMDD-HHmmss')}.csv`
  document.body.appendChild(a)
  a.click()
  a.remove()
  URL.revokeObjectURL(url)
}

/** 结果页：返回编辑（保留原内容与预览，重新校验后覆盖） */
function resetImportToEdit() {
  importStep.value = 0
  importResult.value = null
}

function formatExpire(row: ShortUrl): string {
  if (!row.expire_at) return '永久'
  return dayjs(row.expire_at).format('YYYY-MM-DD')
}

// 初始化（含从 URL 还原筛选）由 useListPage 在 onMounted 中完成
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">短链管理</h1>
        <p class="app-page__desc">{{ t('共 {n} 条短链记录', { n: total.toLocaleString() }) }}</p>
      </div>
      <div class="head-actions">
        <template v-if="showTrash">
          <el-button :icon="RefreshLeft" @click="toggleTrash">返回列表</el-button>
        </template>
        <template v-else>
          <el-button :icon="Upload" :loading="importing" @click="openImport">导入</el-button>
          <el-button type="primary" :icon="Plus" @click="openCreate">新建短链</el-button>
          <el-dropdown trigger="click" @command="handleHeaderCommand">
            <el-button class="head-more-btn" data-testid="short-url-more">
              更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="export" :icon="Download" :disabled="exporting"> 导出 CSV </el-dropdown-item>
                <el-dropdown-item command="tags" :icon="PriceTag" data-testid="short-url-tags-manage">
                  标签管理
                </el-dropdown-item>
                <el-dropdown-item command="trash" :icon="DeleteFilled">回收站</el-dropdown-item>
              </el-dropdown-menu>
            </template>
          </el-dropdown>
        </template>
      </div>
    </div>

    <!-- 选择条：仅在有勾选时出现，未选中不渲染/不占位 -->
    <div v-if="selected.length" class="batch-bar" role="region" aria-label="批量操作" data-testid="short-url-batch-bar">
      <span class="batch-bar__count">{{ t('已选 {n} 项', { n: selected.length }) }}</span>
      <el-button size="small" :icon="EditPen" @click="openBatchEdit">批量修改</el-button>
      <el-button size="small" :icon="EditPen" data-testid="short-url-batch-replace" @click="openBatchReplace">
        查找替换
      </el-button>
      <el-button size="small" :icon="Download" @click="openQRExport">二维码</el-button>
      <el-button size="small" :icon="PriceTag" data-testid="short-url-batch-tag" @click="openBatchTag">
        批量打标签
      </el-button>
      <el-button size="small" type="danger" plain :icon="Delete" @click="handleBatchRemove"> 批量删除 </el-button>
      <el-button size="small" text @click="handleClearSelection">取消选择</el-button>
    </div>

    <section class="app-card">
      <!-- 筛选条：搜索 / 状态 / 分组常驻，健康状态、域名与日期收进「更多筛选」 -->
      <div class="app-toolbar short-url-filters">
        <el-input
          v-model="keyword"
          placeholder="搜索短码 / URL / 标题"
          aria-label="搜索短码 / URL / 标题"
          :prefix-icon="Search"
          clearable
          class="u-w-250"
          @keyup.enter="handleSearch"
          @clear="handleSearch"
        />
        <el-select
          v-model="statusFilter"
          placeholder="状态"
          aria-label="按状态筛选"
          clearable
          class="u-w-120"
          @change="handleSearch"
        >
          <el-option label="启用" :value="1" />
          <el-option label="禁用" :value="0" />
          <el-option label="已过期" :value="2" />
        </el-select>
        <el-select
          v-model="categoryFilter"
          placeholder="分组"
          aria-label="按分组筛选"
          clearable
          class="u-w-140"
          @change="handleSearch"
        >
          <el-option v-for="c in URL_CATEGORIES" :key="c.id" :label="c.name" :value="c.id" />
        </el-select>
        <el-button
          class="filter-toggle"
          :class="{ 'is-open': advancedOpen }"
          data-testid="more-filters"
          :aria-expanded="advancedOpen"
          @click="advancedOpen = !advancedOpen"
        >
          更多筛选
          <span v-if="advancedCount" class="filter-count">{{ advancedCount }}</span>
          <el-icon class="filter-caret"><ArrowDown /></el-icon>
        </el-button>
        <el-button @click="handleReset">重置</el-button>
        <div v-show="advancedOpen" class="filter-advanced">
          <el-select
            v-model="healthFilter"
            placeholder="目标状态"
            aria-label="按目标健康状态筛选"
            data-testid="health-filter"
            clearable
            class="u-w-130"
            @change="handleSearch"
          >
            <el-option v-for="o in HEALTH_OPTIONS" :key="o.value" :label="o.label" :value="o.value" />
          </el-select>
          <el-select
            v-model="domainFilter"
            placeholder="域名"
            aria-label="按域名筛选"
            clearable
            class="u-w-160"
            @change="handleSearch"
          >
            <el-option v-for="d in domainOptions" :key="d.id" :label="d.domain" :value="d.id" />
          </el-select>
          <el-date-picker
            v-model="dateRange"
            type="daterange"
            range-separator="至"
            start-placeholder="开始日期"
            end-placeholder="结束日期"
            value-format="YYYY-MM-DD"
            class="u-w-250"
            @change="handleSearch"
          />
          <el-select
            v-model="tagFilter"
            multiple
            collapse-tags
            collapse-tags-tooltip
            placeholder="标签（全部满足）"
            aria-label="按标签筛选"
            data-testid="tag-filter"
            clearable
            class="u-w-250"
            @change="handleSearch"
          >
            <el-option v-for="tg in allTags" :key="tg.id" :label="tg.name" :value="tg.id" />
          </el-select>
        </div>
      </div>

      <!-- 表格（窄屏切换为下方卡片列表） -->
      <div v-if="!isCompact" class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
        <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
        <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
        <el-table
          v-show="!showSkeleton"
          ref="tableRef"
          :data="rows"
          row-key="id"
          stripe
          @selection-change="page.setSelected"
          @sort-change="handleSortChange"
        >
          <el-table-column type="selection" width="44" />
          <el-table-column label="短码" min-width="130">
            <template #default="{ row }">
              <div class="uid-cell">
                <a :href="shortUrlOf(row)" target="_blank" rel="noopener" class="uid mono">
                  {{ row.uid }}
                </a>
                <el-tooltip v-if="row.has_password" content="此链接已设置访问密码" placement="top">
                  <span class="lock-badge" aria-label="已设置访问密码">🔒</span>
                </el-tooltip>
                <el-tooltip content="复制短链" placement="top">
                  <button class="mini-btn" aria-label="复制短链" @click="handleCopy(row as ShortUrl)">
                    <el-icon :size="13"><DocumentCopy /></el-icon>
                  </button>
                </el-tooltip>
              </div>
              <div v-if="row.title" class="row-sub">{{ row.title }}</div>
              <div v-if="row.tags?.length" class="tag-list">
                <TagChip v-for="tg in row.tags" :key="tg.id" :color="tg.color">{{ tg.name }}</TagChip>
              </div>
            </template>
          </el-table-column>
          <el-table-column label="目标 URL" min-width="146">
            <template #default="{ row }">
              <el-tooltip :content="row.long_url" placement="top" :show-after="400">
                <span class="long-url mono">{{ truncateUrl(row.long_url) }}</span>
              </el-tooltip>
              <div
                v-if="row.health_status && row.health_status !== 'unknown'"
                class="health-badge"
                :title="healthDetail(row as ShortUrl)"
              >
                <span class="health-dot" :class="`health-dot--${row.health_status}`" aria-hidden="true"></span>
                <span class="health-text">{{ healthLabel(row as ShortUrl) }}</span>
                <span v-if="row.health_http_status" class="health-code mono">{{ row.health_http_status }}</span>
              </div>
            </template>
          </el-table-column>
          <el-table-column prop="clicks" label="点击数" width="108" sortable="custom" align="right">
            <template #default="{ row }">
              <div class="clicks-cell">
                <span class="clicks mono">{{ row.clicks.toLocaleString() }}</span>
                <span v-if="row.max_visits" class="limit-sub mono"
                  >访问 {{ row.visit_count ?? 0 }}/{{ row.max_visits }}</span
                >
              </div>
            </template>
          </el-table-column>
          <el-table-column label="状态" width="80" align="center">
            <template #default="{ row }">
              <el-tag
                :type="SHORT_URL_STATUS[row.status as 0 | 1 | 2]?.type ?? 'info'"
                size="small"
                effect="light"
                round
              >
                {{ SHORT_URL_STATUS[row.status as 0 | 1 | 2]?.label ?? '未知' }}
              </el-tag>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" label="分组" width="88">
            <template #default="{ row }">
              <span class="row-sub">{{ row.category_name || categoryName(row.category_id) }}</span>
            </template>
          </el-table-column>
          <el-table-column label="有效期" width="104">
            <template #default="{ row }">
              <span class="mono expire" :class="{ 'expire--forever': !row.expire_at }">
                {{ formatExpire(row as ShortUrl) }}
              </span>
            </template>
          </el-table-column>
          <el-table-column v-if="!isNarrow" prop="created_at" label="创建时间" width="138" sortable="custom">
            <template #default="{ row }">
              <span class="mono row-sub">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm') }}</span>
            </template>
          </el-table-column>
          <el-table-column label="操作" width="190" fixed="right" align="center">
            <template #default="{ row }">
              <div class="ops">
                <el-tooltip content="统计" placement="top">
                  <button class="mini-btn" aria-label="查看统计" @click="handleStats(row as ShortUrl)">
                    <el-icon :size="13"><TrendCharts /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip content="条件跳转规则" placement="top">
                  <button
                    class="mini-btn"
                    aria-label="配置条件跳转规则"
                    :data-testid="`short-url-rules-${row.id}`"
                    @click="openRules(row as ShortUrl)"
                  >
                    <el-icon :size="13"><Guide /></el-icon>
                  </button>
                </el-tooltip>
                <el-tooltip content="编辑" placement="top">
                  <button class="mini-btn" aria-label="编辑短链" @click="openEdit(row as ShortUrl)">
                    <el-icon :size="13"><EditPen /></el-icon>
                  </button>
                </el-tooltip>
                <el-dropdown trigger="click" @command="(cmd: string) => handleRowCommand(cmd, row as ShortUrl)">
                  <el-button size="small" class="more-btn" aria-label="更多操作">
                    更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                  </el-button>
                  <template #dropdown>
                    <el-dropdown-menu>
                      <el-dropdown-item command="visit" :icon="Position">访问短链</el-dropdown-item>
                      <el-dropdown-item command="share" :icon="Share" :data-testid="`short-url-share-${row.id}`"
                        >公开统计分享</el-dropdown-item
                      >
                      <el-dropdown-item command="check" :icon="CircleCheck">检查目标</el-dropdown-item>
                      <el-dropdown-item command="history" :icon="Clock" :data-testid="`short-url-history-${row.id}`"
                        >变更历史</el-dropdown-item
                      >
                      <el-dropdown-item v-if="showTrash" divided command="restore" :icon="RefreshLeft"
                        >恢复</el-dropdown-item
                      >
                      <el-dropdown-item v-else divided command="remove" :icon="Delete" class="menu-danger"
                        >删除</el-dropdown-item
                      >
                    </el-dropdown-menu>
                  </template>
                </el-dropdown>
              </div>
            </template>
          </el-table-column>
          <template #empty>
            <EmptyState
              title="还没有短链数据"
              description="创建第一条短链、导入已有数据，或者一键载入示例数据（带演示点击，可随时清理）快速体验完整流程。"
            >
              <template #actions>
                <el-button type="primary" size="small" data-testid="empty-create" @click="openCreate"
                  >新建短链</el-button
                >
                <el-button
                  size="small"
                  :loading="emptyDemoBusy"
                  data-testid="empty-demo-seed"
                  @click="handleEmptySeedDemo"
                  >载入示例数据</el-button
                >
                <el-button size="small" @click="openImport">导入已有短链</el-button>
              </template>
            </EmptyState>
          </template>
        </el-table>
      </div>

      <!-- 窄屏卡片列表（≤1200px）：保留短链关键信息与全部行操作，不再依赖横向滚动 -->
      <div v-if="isCompact" class="mobile-cards shortlink-mobile" aria-label="短链卡片列表">
        <TableSkeleton v-if="showSkeleton" :rows="4" :widths="['100%']" />
        <template v-else>
          <div v-for="row in rows" :key="row.id" class="mobile-card shortlink-card">
            <div class="mobile-card__head">
              <el-checkbox
                :model-value="selected.some((r) => r.id === row.id)"
                aria-label="选择短链"
                @change="(v: string | number | boolean) => toggleCardSelect(row as ShortUrl, Boolean(v))"
              />
              <a :href="shortUrlOf(row)" target="_blank" rel="noopener" class="uid mono">{{ row.uid }}</a>
              <span v-if="row.has_password" class="lock-badge" aria-label="已设置访问密码">🔒</span>
              <span class="spacer"></span>
              <el-tag
                :type="SHORT_URL_STATUS[row.status as 0 | 1 | 2]?.type ?? 'info'"
                size="small"
                effect="light"
                round
              >
                {{ SHORT_URL_STATUS[row.status as 0 | 1 | 2]?.label ?? '未知' }}
              </el-tag>
            </div>
            <div v-if="row.title" class="mobile-card__title">{{ row.title }}</div>
            <div v-if="row.tags?.length" class="tag-list">
              <TagChip v-for="tg in row.tags" :key="tg.id" :color="tg.color">{{ tg.name }}</TagChip>
            </div>
            <div class="mobile-card__url">{{ row.long_url }}</div>
            <div v-if="row.health_status && row.health_status !== 'unknown'" class="health-badge health-badge--card">
              <span class="health-dot" :class="`health-dot--${row.health_status}`" aria-hidden="true"></span>
              <span class="health-text">{{ healthDetail(row) }}</span>
            </div>
            <div class="mobile-card__meta">
              <span
                >点击 <b class="clicks mono">{{ row.clicks.toLocaleString() }}</b></span
              >
              <span>分组 {{ row.category_name || categoryName(row.category_id) || '未分组' }}</span>
              <span class="mono">{{ formatExpire(row as ShortUrl) }}</span>
              <span v-if="row.max_visits" class="mono">访问 {{ row.visit_count ?? 0 }}/{{ row.max_visits }}</span>
            </div>
            <div class="mobile-card__ops">
              <el-button size="small" @click="handleCopy(row as ShortUrl)">复制</el-button>
              <el-button size="small" @click="handleStats(row as ShortUrl)">统计</el-button>
              <el-button size="small" @click="openEdit(row as ShortUrl)">编辑</el-button>
              <el-dropdown trigger="click" @command="(cmd: string) => handleRowCommand(cmd, row as ShortUrl)">
                <el-button size="small" class="more-btn" aria-label="更多操作">
                  更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
                </el-button>
                <template #dropdown>
                  <el-dropdown-menu>
                    <el-dropdown-item command="rules" :icon="Guide">规则</el-dropdown-item>
                    <el-dropdown-item command="visit" :icon="Position">访问短链</el-dropdown-item>
                    <el-dropdown-item command="share" :icon="Share" :data-testid="`short-url-share-${row.id}`"
                      >公开统计分享</el-dropdown-item
                    >
                    <el-dropdown-item command="check" :icon="CircleCheck">检查目标</el-dropdown-item>
                    <el-dropdown-item command="history" :icon="Clock" :data-testid="`short-url-history-${row.id}`"
                      >变更历史</el-dropdown-item
                    >
                    <el-dropdown-item v-if="showTrash" divided command="restore" :icon="RefreshLeft"
                      >恢复</el-dropdown-item
                    >
                    <el-dropdown-item v-else divided command="remove" :icon="Delete" class="menu-danger"
                      >删除</el-dropdown-item
                    >
                  </el-dropdown-menu>
                </template>
              </el-dropdown>
            </div>
          </div>
          <EmptyState
            v-if="!loading && !rows.length"
            compact
            title="还没有短链数据"
            description="点击「新建短链」开始，或去页面顶部使用导入 / 示例数据。"
          >
            <template #actions>
              <el-button type="primary" size="small" @click="openCreate">新建短链</el-button>
            </template>
          </EmptyState>
        </template>
      </div>

      <!-- 分页 -->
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

    <ShortUrlForm v-model="formVisible" :editing="editingRow" @saved="handleFormSaved" />

    <!-- v1.40 标签管理：工作区标签池的新建 / 改名改色 / 删除 -->
    <TagManagerDialog v-model="tagManagerVisible" @changed="loadTags" />

    <!-- v1.40 批量打标签 -->
    <el-dialog v-model="batchTagVisible" title="批量打标签" width="440px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="操作方式">
          <el-radio-group v-model="batchTagMode" data-testid="batch-tag-mode">
            <el-radio-button value="add">添加标签</el-radio-button>
            <el-radio-button value="remove">移除标签</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <el-form-item :label="batchTagMode === 'add' ? '要添加的标签' : '要移除的标签'">
          <TagSelect
            v-model="batchTagIds"
            placeholder="选择标签（可输入新建）"
            aria-label="选择批量操作的标签"
            data-testid="batch-tag-select"
            @created="loadTags"
          />
        </el-form-item>
        <p class="batch-tag-hint">
          已选 {{ selected.length }} 条短链；每条短链最多 20 个标签。{{
            batchTagMode === 'remove' ? '仅解除标签关联，不会删除短链。' : ''
          }}
        </p>
      </el-form>
      <template #footer>
        <el-button @click="batchTagVisible = false">取消</el-button>
        <el-button type="primary" :loading="batchTagging" data-testid="batch-tag-submit" @click="submitBatchTag">
          确定
        </el-button>
      </template>
    </el-dialog>

    <!-- 导入弹窗：文件导入三步向导（v1.23：填写内容 → 预览校验 → 导入结果），远端 API 拉取保持一步直连 -->
    <el-dialog v-model="importVisible" title="批量导入短链" width="720px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="导入方式">
          <el-radio-group v-model="importMode" data-testid="import-mode" @change="handleImportModeChange">
            <el-radio-button value="file">导出文件</el-radio-button>
            <el-radio-button value="remote">远端 API 拉取</el-radio-button>
          </el-radio-group>
        </el-form-item>
        <template v-if="importMode === 'file'">
          <el-steps
            :active="importStep"
            align-center
            finish-status="success"
            class="import-steps"
            data-testid="import-steps"
          >
            <el-step title="填写内容" />
            <el-step title="预览校验" />
            <el-step title="导入结果" />
          </el-steps>
          <template v-if="importStep === 0">
            <el-form-item label="导入来源">
              <el-select
                v-model="importSource"
                data-testid="import-source"
                class="import-source-select"
                @change="handleImportSourceChange"
              >
                <el-option v-for="s in IMPORT_SOURCES" :key="s.value" :label="s.label" :value="s.value" />
              </el-select>
              <p class="import-source-hint">{{ importSourceHint }}</p>
            </el-form-item>
            <el-form-item label="格式">
              <el-radio-group v-model="importFormat" data-testid="import-format">
                <el-radio value="csv">CSV</el-radio>
                <el-radio value="json">JSON</el-radio>
                <el-radio v-if="importSource === 'yourls'" value="sql">SQL 导出文件</el-radio>
              </el-radio-group>
            </el-form-item>
            <el-form-item label="内容">
              <div class="import-content-wrap">
                <div class="import-file-row">
                  <el-button size="small" data-testid="import-file-btn" @click="triggerImportFile"
                    >选择本地文件</el-button
                  >
                  <span v-if="importFileName" class="import-file-name">{{ importFileName }}</span>
                  <input
                    ref="importFileInput"
                    type="file"
                    accept=".csv,.json,.sql,.txt"
                    class="import-file-input"
                    data-testid="import-file-input"
                    @change="handleImportFileChange"
                  />
                </div>
                <el-input
                  v-model="importContent"
                  type="textarea"
                  :rows="10"
                  placeholder='CSV 每行一条：url,title,custom,expire_days&#10;示例：https://example.com/a,标题A,,7&#10;&#10;JSON 数组：&#10;[{"url":"https://example.com/a","title":"标题A","expire_days":7}]&#10;&#10;YOURLS 导出可直接粘贴 .sql 数据库导出的 INSERT 语句，或点击上方选择本地文件'
                />
              </div>
            </el-form-item>
          </template>
          <template v-else-if="importStep === 1 && importPreview">
            <div class="import-preview" data-testid="import-preview">
              <div class="import-preview__summary">
                <el-tag type="info" effect="plain">共 {{ importPreview.total }} 条</el-tag>
                <el-tag type="success" effect="plain">可导入 {{ importPreview.valid }} 条</el-tag>
                <el-tag v-if="importPreview.duplicate" type="warning" effect="plain"
                  >复用已有 {{ importPreview.duplicate }} 条</el-tag
                >
                <el-tag v-if="importPreview.invalid" type="danger" effect="plain"
                  >失败 {{ importPreview.invalid }} 条</el-tag
                >
              </div>
              <el-table :data="importPreview.rows" size="small" max-height="320" class="import-preview__table">
                <el-table-column type="index" label="#" width="46" />
                <el-table-column label="状态" width="82">
                  <template #default="{ row }">
                    <el-tag
                      size="small"
                      :type="row.status === 'ok' ? 'success' : row.status === 'duplicate' ? 'warning' : 'danger'"
                    >
                      {{ row.status === 'ok' ? '可导入' : row.status === 'duplicate' ? '已存在' : '失败' }}
                    </el-tag>
                  </template>
                </el-table-column>
                <el-table-column prop="url" label="目标网址" min-width="180" show-overflow-tooltip />
                <el-table-column label="短码" width="112">
                  <template #default="{ row }">
                    {{ row.existing_uid ? '→ ' + row.existing_uid : row.custom || '自动生成' }}
                  </template>
                </el-table-column>
                <el-table-column label="校验说明" min-width="170" show-overflow-tooltip>
                  <template #default="{ row }">
                    <span :class="row.status === 'error' ? 'import-preview__err' : ''">{{
                      row.message || row.warning || '—'
                    }}</span>
                  </template>
                </el-table-column>
              </el-table>
              <p class="import-preview__tip">预览不会写入数据；点击「确认导入」后才会真正创建短链。</p>
            </div>
          </template>
        </template>
        <template v-else>
          <el-form-item label="远端平台">
            <el-select v-model="importRemoteSource" data-testid="import-remote-source" class="import-source-select">
              <el-option label="Shlink（REST API v3）" value="shlink" />
              <el-option label="Kutt（REST API v2）" value="kutt" />
              <el-option label="Bitly（REST API v4）" value="bitly" />
            </el-select>
            <p class="import-source-hint">{{ REMOTE_IMPORT_HINTS[importRemoteSource] }}</p>
          </el-form-item>
          <el-form-item label="服务地址（Base URL）">
            <el-input
              v-model="importRemoteUrl"
              :placeholder="
                importRemoteSource === 'bitly' ? 'https://api-ssl.bitly.com' : 'https://your-shlink.example.com'
              "
              data-testid="import-remote-url"
            />
          </el-form-item>
          <el-form-item label="API 密钥 / Token">
            <el-input
              v-model="importRemoteKey"
              type="password"
              show-password
              placeholder="仅本次请求发往服务端，不会保存"
              data-testid="import-remote-key"
            />
          </el-form-item>
          <el-form-item label="最多拉取条数（1–500）">
            <el-input
              v-model.number="importRemoteMax"
              type="number"
              min="1"
              max="500"
              data-testid="import-remote-max"
            />
          </el-form-item>
        </template>
        <div
          v-if="importResult && (importMode === 'remote' || importStep === 2)"
          class="import-result"
          data-testid="import-result"
        >
          <div class="import-result__head">
            <p>
              成功 {{ importResult.ok }} 条，失败 {{ importResult.fail }} 条<template v-if="importResult.errors.length"
                >（下方可滚动查看全部错误）</template
              >
            </p>
            <div v-if="importResult.errors.length" class="import-result__actions">
              <el-button
                link
                type="primary"
                size="small"
                aria-label="下载失败明细 CSV"
                data-testid="import-errors-download"
                @click="downloadImportErrors"
              >
                下载失败明细 CSV
              </el-button>
              <el-button link type="primary" size="small" aria-label="复制全部导入错误" @click="copyImportErrors">
                复制全部错误
              </el-button>
            </div>
          </div>
          <!-- 完整错误列表（可滚动），不再截断为前 20 条，便于定位失败行 -->
          <ol v-if="importResult.errors.length" ref="importErrorEl" class="import-error-list mono">
            <li v-for="(e, i) in importResult.errors" :key="i">
              <span class="idx">{{ i + 1 }}</span
              >{{ e }}
            </li>
          </ol>
        </div>
      </el-form>
      <template #footer>
        <template v-if="importMode === 'remote'">
          <el-button @click="importVisible = false">取消</el-button>
          <el-button type="primary" :loading="importing" data-testid="import-remote-submit" @click="handleImportRemote"
            >开始导入</el-button
          >
        </template>
        <template v-else-if="importStep === 0">
          <el-button @click="importVisible = false">取消</el-button>
          <el-button type="primary" :loading="previewing" data-testid="import-preview-btn" @click="handleImportPreview"
            >下一步：预览校验</el-button
          >
        </template>
        <template v-else-if="importStep === 1">
          <el-button @click="importStep = 0">上一步</el-button>
          <el-button
            type="primary"
            :loading="importing"
            :disabled="!importPreview || importPreview.valid === 0"
            data-testid="import-confirm-btn"
            @click="handleImport"
            >确认导入 {{ importPreview?.valid ?? 0 }} 条</el-button
          >
        </template>
        <template v-else>
          <el-button @click="resetImportToEdit">返回修改</el-button>
          <el-button type="primary" data-testid="import-done-btn" @click="importVisible = false">完成</el-button>
        </template>
      </template>
    </el-dialog>

    <!-- 批量修改弹窗 -->
    <el-dialog v-model="batchEditVisible" title="批量修改短链" width="420px" :close-on-click-modal="false">
      <el-form label-position="top">
        <el-form-item label="状态（不修改请留空）">
          <el-select v-model="batchStatus" placeholder="不修改" aria-label="批量修改状态" clearable class="u-w-full">
            <el-option label="启用" :value="1" />
            <el-option label="禁用" :value="0" />
          </el-select>
        </el-form-item>
        <el-form-item label="有效期（不修改请选 0）">
          <el-select v-model="batchExpire" aria-label="批量修改有效期" class="u-w-full">
            <el-option label="不修改" :value="0" />
            <el-option label="永久有效" :value="-1" />
            <el-option label="7 天" :value="7" />
            <el-option label="30 天" :value="30" />
            <el-option label="1 年" :value="365" />
          </el-select>
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="batchEditVisible = false">取消</el-button>
        <el-button type="primary" :loading="batchUpdating" @click="submitBatchEdit">确定修改</el-button>
      </template>
    </el-dialog>
    <QRCodeBatchDialog
      v-model="qrVisible"
      :ids="selected.map((r) => r.id)"
      :preview-url="qrPreviewUrl"
      :exporter="exportQR"
    />

    <!-- 单链统计弹窗（共享组件） -->
    <LinkStatsDialog v-model="statsVisible" :loading="statsLoading" :stats="normalizedStats" />

    <!-- 条件跳转规则弹窗（v1.16） -->
    <LinkRulesDialog
      v-model="rulesVisible"
      :link="rulesLink"
      :load-rules="listShortUrlRules"
      :save-rules="saveShortUrlRules"
    />

    <!-- v1.32 批量查找替换（先预览再执行） -->
    <el-dialog
      v-model="replaceVisible"
      title="批量查找替换"
      width="660px"
      :close-on-click-modal="false"
      destroy-on-close
    >
      <el-alert
        type="info"
        :closable="false"
        show-icon
        title="把所选短链目标地址中的「查找内容」全部替换为「替换为」；先预览匹配结果，再执行替换。"
        class="replace-tip"
      />
      <el-form label-position="top" class="replace-form">
        <el-form-item label="查找内容" required>
          <el-input
            v-model="replaceOld"
            placeholder="例如 https://old.example.com 或 utm_source=old"
            clearable
            data-testid="replace-old"
            @input="replacePreview = null"
          />
        </el-form-item>
        <el-form-item label="替换为" required>
          <el-input
            v-model="replaceNew"
            placeholder="例如 https://new.example.com"
            clearable
            data-testid="replace-new"
            @input="replacePreview = null"
          />
        </el-form-item>
      </el-form>
      <div class="replace-actions">
        <el-button :loading="replaceLoading" data-testid="replace-preview" @click="previewBatchReplace"
          >预览匹配</el-button
        >
        <el-button
          type="primary"
          :loading="replaceApplying"
          :disabled="!replacePreview || replacePreview.matched === 0 || replacePreview.skipped > 0"
          data-testid="replace-apply"
          @click="applyBatchReplace"
          >执行替换</el-button
        >
      </div>
      <div v-if="replacePreview" class="replace-result" data-testid="replace-result">
        <p class="replace-summary">
          已选 {{ selected.length }} 条：匹配 {{ replacePreview.matched }} 条，未匹配
          {{ replacePreview.unchanged }} 条<template v-if="replacePreview.skipped"
            >，不可执行 {{ replacePreview.skipped }} 条</template
          >
        </p>
        <el-table v-if="replacePreview.items.length" :data="replacePreview.items" size="small" max-height="240">
          <el-table-column prop="uid" label="短码" width="110" />
          <el-table-column label="替换前" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">{{ row.before }}</template>
          </el-table-column>
          <el-table-column label="替换后" min-width="170" show-overflow-tooltip>
            <template #default="{ row }">{{ row.after }}</template>
          </el-table-column>
          <el-table-column label="校验" width="96">
            <template #default="{ row }">
              <el-tag v-if="row.valid" size="small" type="success" effect="plain">通过</el-tag>
              <span v-else class="replace-invalid">{{ row.reason || '不通过' }}</span>
            </template>
          </el-table-column>
        </el-table>
      </div>
      <template #footer>
        <el-button @click="replaceVisible = false">关闭</el-button>
      </template>
    </el-dialog>

    <!-- v1.32 链接变更历史 -->
    <el-dialog
      v-model="historyVisible"
      :title="t('变更历史') + (historyTarget ? ' · ' + historyTarget.uid : '')"
      width="680px"
      destroy-on-close
    >
      <el-table
        v-loading="historyLoading"
        :data="historyRows"
        empty-text="暂无变更记录"
        max-height="380"
        data-testid="short-url-history-table"
      >
        <el-table-column label="操作" width="140">
          <template #default="{ row }">{{ historyActionLabel(row.action) }}</template>
        </el-table-column>
        <el-table-column label="详情" min-width="260" show-overflow-tooltip>
          <template #default="{ row }">{{ historyDetail(row as ShortUrlHistoryEntry) }}</template>
        </el-table-column>
        <el-table-column label="时间" width="150">
          <template #default="{ row }">
            {{ row.created_at ? dayjs(row.created_at).format('YYYY-MM-DD HH:mm') : '—' }}
          </template>
        </el-table-column>
      </el-table>
    </el-dialog>
  </div>
</template>

<style scoped>
.head-actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 10px;
}

/* 选中后的批量选择条：未选中不渲染/不占位 */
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
  margin-right: 4px;
  color: var(--dwz-petrol);
  font-size: 12.5px;
  font-weight: 650;
}

.batch-bar .el-button {
  margin-left: 0;
}

.tag-list {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  margin-top: 4px;
}

.batch-tag-hint {
  margin: 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
  line-height: 1.6;
}

.short-url-filters {
  align-items: center;
}

.filter-toggle {
  margin-left: 0;
}

.filter-toggle.is-open .filter-caret {
  transform: rotate(180deg);
}

.filter-caret {
  margin-left: 4px;
  transition: transform 0.16s ease;
}

.filter-count {
  display: inline-grid;
  place-items: center;
  min-width: 18px;
  height: 18px;
  margin-left: 6px;
  padding: 0 5px;
  border-radius: 999px;
  background: var(--dwz-petrol);
  color: var(--el-color-white, #fff);
  font-size: 11px;
  font-weight: 700;
  line-height: 1;
}

.filter-advanced {
  display: flex;
  flex: 1 0 100%;
  flex-wrap: wrap;
  gap: 10px;
  align-items: center;
  padding-top: 2px;
}

.head-more-btn {
  margin-left: 0;
}

.uid-cell {
  display: flex;
  align-items: center;
  gap: 6px;
}

.lock-badge {
  font-size: 12px;
  line-height: 1;
  cursor: default;
}

.uid {
  font-size: 13.5px;
  font-weight: 700;
  color: var(--dwz-petrol);
  text-decoration: none;
  border-bottom: 1px dashed transparent;
  transition:
    border-color 0.15s ease,
    color 0.15s ease;
}

.uid:hover {
  color: var(--dwz-amber-deep);
  border-bottom-color: var(--dwz-amber-deep);
}

.long-url {
  font-size: 12.5px;
  color: var(--dwz-text);
  word-break: break-all;
}

.health-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  margin-top: 3px;
  font-size: 11px;
  line-height: 1.4;
  color: var(--dwz-text-dim);
  max-width: 100%;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.health-badge--card {
  margin-top: 6px;
}

.health-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex-shrink: 0;
  background: var(--dwz-text-dim);
}

.health-dot--healthy {
  background: var(--dwz-good, #2e9e5b);
}

.health-dot--warning {
  background: var(--dwz-amber, #d98a00);
}

.health-dot--broken {
  background: var(--dwz-bad, #d64545);
}

.health-code {
  font-size: 10.5px;
  opacity: 0.8;
}

.row-sub {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.clicks {
  font-weight: 700;
  color: var(--dwz-ink);
  font-variant-numeric: tabular-nums;
}

.expire {
  font-size: 12px;
  color: var(--dwz-text);
}

.expire--forever {
  color: var(--dwz-good);
  font-weight: 600;
}

/* 行内迷你操作按钮 */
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
  text-decoration: none;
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

/* 导入结果：完整错误列表（可滚动）替代原先的前 20 条硬截断 */
.import-result {
  margin-top: 4px;
}

.import-result__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 8px;
}

.import-result__head p {
  margin: 0;
  font-size: 13px;
  color: var(--dwz-text);
}

.import-error-list {
  max-height: 220px;
  overflow: auto;
  margin: 0;
  padding: 8px 10px 8px 28px;
  list-style: none;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  background: var(--el-fill-color-lighter);
  font-size: 12px;
  line-height: 1.7;
  color: var(--dwz-bad);
  word-break: break-all;
}

.import-error-list li {
  display: flex;
  gap: 8px;
  padding: 2px 0;
  word-break: break-all;
}

.import-error-list .idx {
  flex: none;
  min-width: 22px;
  color: var(--dwz-text-dim);
  font-variant-numeric: tabular-nums;
}

.clicks-cell {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 2px;
}
.limit-sub {
  font-size: 11px;
  color: var(--dwz-text-dim);
  white-space: nowrap;
}
.import-source-select {
  width: 100%;
}

.import-source-hint {
  margin: 6px 0 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}

.import-content-wrap {
  width: 100%;
}

.import-file-row {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 8px;
}

.import-file-name {
  font-size: 12px;
  color: var(--el-text-color-secondary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.import-file-input {
  display: none;
}

.import-steps {
  margin: 4px 0 18px;
}

.import-preview__summary {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 10px;
}

.import-preview__table {
  width: 100%;
}

.import-preview__err {
  color: var(--el-color-danger);
}

.import-preview__tip {
  margin: 10px 0 0;
  font-size: 12px;
  line-height: 1.6;
  color: var(--el-text-color-secondary);
}

.import-result__actions {
  display: flex;
  gap: 12px;
  align-items: center;
}

/* v1.32 批量查找替换 */
.replace-tip {
  margin-bottom: 12px;
}

.replace-actions {
  display: flex;
  gap: 10px;
  margin-top: 4px;
}

.replace-result {
  margin-top: 14px;
}

.replace-summary {
  margin: 0 0 8px;
  font-size: 12.5px;
  color: var(--el-text-color-secondary);
}

.replace-invalid {
  font-size: 12px;
  color: var(--el-color-danger);
}
</style>
