<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Refresh, DocumentCopy, Download } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { LineChart, BarChart } from 'echarts/charts'
import { GridComponent, TooltipComponent } from 'echarts/components'
import type { ComposeOption } from 'echarts/core'
import type { LineSeriesOption, BarSeriesOption } from 'echarts/charts'
import type { GridComponentOption, TooltipComponentOption } from 'echarts/components'
import {
  getTrend,
  getTop,
  getRecent,
  getCountries,
  getProvinces,
  getCities,
  getReferrerTypes,
  getUTMStats,
  exportStatsCsv,
  listReportSchedules,
  createReportSchedule,
  updateReportSchedule,
  deleteReportSchedule,
  runReportSchedule,
  type TrendGranularity,
  type RecentUrl,
  type TrendPoint,
  type UTMStatsResult,
  type ReportSchedule
} from '@/api/stats'
import { SOURCE_LABELS, shortUrlOf } from '@/utils/constants'
import { copyText } from '@/utils/clipboard'
import { useChartTheme } from '@/composables/useChartTheme'
import { useExportCsv } from '@/composables/useExportCsv'
import { useAuthStore } from '@/stores/auth'
import { hasPermission } from '@/utils/permission'
import { t } from '@/i18n'
import SectionTabs from '@/components/SectionTabs.vue'
import { startClickStream, type ClickStreamEvent, type ClickStreamStatus } from '@/utils/clickStream'
import { loadReportPresets, saveReportPreset, removeReportPreset, type ReportPreset } from '@/utils/reportPresets'
import { previousRange, alignPreviousSeries, sumClicks, changePercent } from '@/utils/statsCompare'
import { parseStatsShareQuery, buildStatsShareUrl } from '@/utils/statsShare'

const auth = useAuthStore()
const canExport = computed(() => auth.isSuperAdmin || hasPermission('stats.export'))
const analysisTabs = computed(() => {
  if (!hasPermission('stats.read')) return []
  return [
    { label: t('点击分析'), to: '/stats' },
    { label: t('转化分析'), to: '/conversions' }
  ]
})

const { exporting, exportCsv } = useExportCsv({
  fetcher: () => exportStatsCsv({ granularity: granularity.value, ...dateParams() }),
  filename: 'dwz-stats',
  successMessage: '统计数据已导出'
})

use([CanvasRenderer, LineChart, BarChart, GridComponent, TooltipComponent])
type ECOption = ComposeOption<LineSeriesOption | BarSeriesOption | GridComponentOption | TooltipComponentOption>

const chart = useChartTheme()

const loading = ref(false)
const topLoading = ref(false)
const recentLoading = ref(false)
const geoLoading = ref(false)

const granularity = ref<TrendGranularity>('day')
const dateRange = ref<[string, string]>([
  dayjs().subtract(13, 'day').format('YYYY-MM-DD'),
  dayjs().format('YYYY-MM-DD')
])

// 区间对比（v1.20）：开启后额外请求上一周期趋势，按位置对齐为第二序列并给出环比。
const comparePrev = ref(false)
const compareSummary = ref<{ current: number; previous: number; pct: number | null } | null>(null)

const trendOption = ref<ECOption>({})
const topOption = ref<ECOption>({})
const recentRows = ref<RecentUrl[]>([])
const countryRows = ref<TrendPoint[]>([])
const provinceRows = ref<TrendPoint[]>([])
const cityRows = ref<TrendPoint[]>([])
const refTypeRows = ref<TrendPoint[]>([])
const utmLoading = ref(false)
const utmStats = ref<UTMStatsResult | null>(null)

/** ISO 3166-1 alpha-2 → 中文名 + 旗帜 emoji（地域分布展示） */
const COUNTRY_NAMES: Record<string, string> = {
  CN: '中国',
  HK: '中国香港',
  MO: '中国澳门',
  TW: '中国台湾',
  US: '美国',
  JP: '日本',
  KR: '韩国',
  SG: '新加坡',
  GB: '英国',
  DE: '德国',
  FR: '法国',
  IT: '意大利',
  ES: '西班牙',
  RU: '俄罗斯',
  NL: '荷兰',
  CA: '加拿大',
  AU: '澳大利亚',
  NZ: '新西兰',
  IN: '印度',
  MY: '马来西亚',
  TH: '泰国',
  VN: '越南',
  ID: '印度尼西亚',
  PH: '菲律宾',
  BR: '巴西',
  TR: '土耳其',
  AE: '阿联酋',
  SA: '沙特阿拉伯',
  MX: '墨西哥',
  CH: '瑞士',
  SE: '瑞典',
  NO: '挪威',
  FI: '芬兰',
  DK: '丹麦',
  PL: '波兰',
  UA: '乌克兰',
  IE: '爱尔兰',
  AT: '奥地利',
  PT: '葡萄牙',
  GR: '希腊',
  CZ: '捷克',
  IL: '以色列',
  AR: '阿根廷',
  CL: '智利',
  ZA: '南非',
  EG: '埃及',
  PK: '巴基斯坦',
  KZ: '哈萨克斯坦'
}

function countryName(code: string): string {
  return COUNTRY_NAMES[code.toUpperCase()] ?? code.toUpperCase()
}

function countryFlag(code: string): string {
  const c = code.toUpperCase()
  if (!/^[A-Z]{2}$/.test(c)) return '🌐'
  const base = 0x1f1e6
  return String.fromCodePoint(base + c.charCodeAt(0) - 65, base + c.charCodeAt(1) - 65)
}

function refTypeIcon(type: string): string {
  switch (type) {
    case '搜索引擎':
      return '🔍'
    case '社交媒体':
      return '📣'
    case '直接访问':
      return '🔗'
    case 'AI 助手':
      return '🤖'
    default:
      return '🌐'
  }
}

async function loadGeoDistribution() {
  geoLoading.value = true
  try {
    const [countries, provinces, cities, refTypes] = await Promise.all([
      getCountries(12),
      getProvinces(12),
      getCities(12),
      getReferrerTypes(8)
    ])
    countryRows.value = countries ?? []
    provinceRows.value = provinces ?? []
    cityRows.value = cities ?? []
    refTypeRows.value = refTypes ?? []
  } catch {
    countryRows.value = []
    provinceRows.value = []
    cityRows.value = []
    refTypeRows.value = []
  } finally {
    geoLoading.value = false
  }
}

async function loadUTM() {
  utmLoading.value = true
  try {
    utmStats.value = (await getUTMStats({ limit: 8, ...dateParams() })) ?? null
  } catch {
    utmStats.value = null
  } finally {
    utmLoading.value = false
  }
}

const utmDimensions = computed(() => {
  const data = utmStats.value
  if (!data) return []
  return [
    { key: 'sources', title: t('来源'), code: 'utm_source', label: t('来源'), rows: data.sources ?? [] },
    { key: 'mediums', title: t('媒介'), code: 'utm_medium', label: t('媒介'), rows: data.mediums ?? [] },
    { key: 'campaigns', title: t('活动'), code: 'utm_campaign', label: t('活动'), rows: data.campaigns ?? [] }
  ]
})

function utmValueText(values?: Record<string, number>): string {
  if (!values) return '—'
  const parts = Object.entries(values).filter(([, value]) => Number(value) !== 0)
  if (!parts.length) return '—'
  return parts
    .map(([currency, value]) => {
      const amount = Number(value).toLocaleString(undefined, { minimumFractionDigits: 0, maximumFractionDigits: 2 })
      return `${currency || t('未指定币种')} ${amount}`
    })
    .join(' / ')
}

function utmLabel(label: string): string {
  return label === '未标记' ? t('未标记') : label
}

/** #rrggbb → rgba(r,g,b,a)，用于 areaStyle 渐变与主题色保持一致 */
function hexToRgba(hex: string, alpha: number): string {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim())
  if (!m) return hex
  const n = parseInt(m[1], 16)
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`
}

function dateParams() {
  return {
    date_from: dateRange.value?.[0] ? dayjs(dateRange.value[0]).format('YYYY-MM-DD') : undefined,
    date_to: dateRange.value?.[1] ? dayjs(dateRange.value[1]).format('YYYY-MM-DD') : undefined
  }
}

async function loadTrend() {
  loading.value = true
  try {
    const points = (await getTrend({ granularity: granularity.value, ...dateParams() })) ?? []
    const c = chart.value
    let prevSeries: number[] = []
    compareSummary.value = null
    if (comparePrev.value) {
      const dp = dateParams()
      const pr = previousRange(dp.date_from ?? '', dp.date_to ?? '')
      if (pr) {
        try {
          const prevPoints =
            (await getTrend({ granularity: granularity.value, date_from: pr.from, date_to: pr.to })) ?? []
          prevSeries = alignPreviousSeries(points, prevPoints)
          const cur = sumClicks(points)
          const prev = sumClicks(prevPoints)
          compareSummary.value = { current: cur, previous: prev, pct: changePercent(cur, prev) }
        } catch {
          prevSeries = []
        }
      }
    }
    trendOption.value = {
      tooltip: {
        trigger: 'axis',
        backgroundColor: c.tooltipBg,
        borderWidth: 0,
        textStyle: { color: c.tooltipFg, fontSize: 12.5 },
        axisPointer: { type: 'line', lineStyle: { color: c.accent, type: 'dashed' } }
      },
      grid: { left: 8, right: 18, top: 24, bottom: 8, containLabel: true },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: points.map((p) => p.label),
        axisLine: { lineStyle: { color: c.grid } },
        axisTick: { show: false },
        axisLabel: { color: c.axis, fontSize: 11, fontFamily: c.fontMono }
      },
      yAxis: [
        {
          type: 'value',
          name: '点击量',
          minInterval: 1,
          axisLabel: { color: c.axis, fontSize: 11, fontFamily: c.fontMono },
          splitLine: { lineStyle: { color: c.grid, type: 'dashed' } }
        },
        {
          // 「新增短链」量级通常远小于点击量，单独用次轴，避免被压成贴底直线
          type: 'value',
          name: '新增',
          minInterval: 1,
          axisLabel: { color: c.accent, fontSize: 11, fontFamily: c.fontMono },
          splitLine: { show: false }
        }
      ],
      series: [
        {
          name: '点击量',
          type: 'line',
          smooth: true,
          symbol: 'circle',
          symbolSize: 6,
          data: points.map((p) => p.clicks),
          lineStyle: { width: 3, color: c.primary },
          itemStyle: { color: c.primary, borderColor: c.tooltipBg, borderWidth: 2 },
          areaStyle: {
            color: {
              type: 'linear',
              x: 0,
              y: 0,
              x2: 0,
              y2: 1,
              colorStops: [
                { offset: 0, color: hexToRgba(c.primary, 0.22) },
                { offset: 1, color: hexToRgba(c.primary, 0.01) }
              ]
            }
          }
        },
        {
          name: '新增短链',
          type: 'line',
          yAxisIndex: 1,
          smooth: true,
          symbol: 'circle',
          symbolSize: 5,
          data: points.map((p) => p.new_urls ?? 0),
          lineStyle: { width: 2, color: c.accent, type: 'dashed' },
          itemStyle: { color: c.accent, borderColor: c.tooltipBg, borderWidth: 1.5 }
        },
        ...(comparePrev.value
          ? [
              {
                name: '上期点击',
                type: 'line' as const,
                smooth: true,
                symbol: 'none',
                data: prevSeries,
                lineStyle: { width: 2, color: c.axis, type: 'dashed' as const },
                itemStyle: { color: c.axis }
              }
            ]
          : [])
      ]
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '趋势数据加载失败')
  } finally {
    loading.value = false
  }
}

async function loadTop() {
  topLoading.value = true
  try {
    const tops = (await getTop({ limit: 10, ...dateParams() })) ?? []
    const items = [...tops].reverse()
    const c = chart.value
    topOption.value = {
      tooltip: {
        trigger: 'axis',
        axisPointer: { type: 'shadow' },
        backgroundColor: c.tooltipBg,
        borderWidth: 0,
        textStyle: { color: c.tooltipFg, fontSize: 12.5 },
        formatter: (params: unknown) => {
          const p = (params as { dataIndex: number; value: number }[])[0]
          const item = items[p.dataIndex]
          return `<b class="mono">${item.uid}</b><br/>点击 ${p.value.toLocaleString()} 次`
        }
      },
      grid: { left: 8, right: 40, top: 8, bottom: 8, containLabel: true },
      xAxis: {
        type: 'value',
        minInterval: 1,
        axisLabel: { color: c.axis, fontSize: 11, fontFamily: c.fontMono },
        splitLine: { lineStyle: { color: c.grid, type: 'dashed' } }
      },
      yAxis: {
        type: 'category',
        data: items.map((t) => t.title || t.uid),
        axisLine: { show: false },
        axisTick: { show: false },
        axisLabel: {
          color: c.label,
          fontSize: 11.5,
          fontFamily: c.fontMono,
          width: 110,
          overflow: 'truncate'
        }
      },
      series: [
        {
          name: '点击量',
          type: 'bar',
          barWidth: 14,
          data: items.map((t) => t.clicks),
          itemStyle: {
            borderRadius: [0, 6, 6, 0],
            color: {
              type: 'linear',
              x: 0,
              y: 0,
              x2: 1,
              y2: 0,
              colorStops: [
                { offset: 0, color: c.primary },
                { offset: 1, color: c.primary2 }
              ]
            }
          },
          label: {
            show: true,
            position: 'right',
            color: c.axis,
            fontSize: 11,
            fontFamily: c.fontMono,
            formatter: (p: { value?: unknown }) => Number(p.value ?? 0).toLocaleString()
          }
        }
      ]
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : 'Top 榜单加载失败')
  } finally {
    topLoading.value = false
  }
}

async function loadRecent() {
  recentLoading.value = true
  try {
    const res = await getRecent(20)
    recentRows.value = Array.isArray(res) ? res : ((res as unknown as { list: RecentUrl[] })?.list ?? [])
  } catch (err) {
    recentRows.value = []
    ElMessage.error(err instanceof Error ? err.message : '最近创建加载失败')
  } finally {
    recentLoading.value = false
  }
}

function reload() {
  loadTrend()
  loadTop()
  loadRecent()
  loadUTM()
}

function handleFilterChange() {
  loadTrend()
  loadTop()
  loadUTM()
}

async function handleCopy(row: RecentUrl) {
  const url = shortUrlOf(row)
  if (!url) {
    ElMessage.error('后端未返回该短链的完整地址，请刷新后重试')
    return
  }
  try {
    await copyText(url)
    ElMessage.success('已复制短链')
  } catch {
    ElMessage.error('复制失败')
  }
}

/* ---------------- 实时访问（SSE，v1.17） ---------------- */
const liveEvents = ref<ClickStreamEvent[]>([])
const liveCount = ref(0)
const liveStatus = ref<ClickStreamStatus>('connecting')
const livePaused = ref(false)
let stopStream: (() => void) | null = null

function startLive() {
  if (stopStream) return
  stopStream = startClickStream({
    onStatus: (st) => {
      liveStatus.value = st
    },
    onEvent: (evt) => {
      if (livePaused.value) return
      liveCount.value += 1
      liveEvents.value = [evt, ...liveEvents.value].slice(0, 30)
    }
  })
}

function stopLive() {
  if (stopStream) {
    stopStream()
    stopStream = null
  }
  liveStatus.value = 'closed'
}

function toggleLive() {
  livePaused.value = !livePaused.value
  if (livePaused.value) {
    stopLive()
  } else {
    startLive()
  }
}

/* ---------------- 自定义报表 / 保存筛选（v1.19） ---------------- */
const presets = ref<ReportPreset[]>([])
const presetSel = ref('')

async function saveCurrentPreset() {
  let name = ''
  try {
    const res = await ElMessageBox.prompt(
      '给当前筛选起个名字（保存统计粒度与日期范围，便于之后一键回填并导出 CSV 报表）',
      '保存筛选 / 报表',
      {
        confirmButtonText: '保存',
        cancelButtonText: '取消',
        inputPlaceholder: '例如：周报 / 双十二活动',
        inputValidator: (v: string) => (v && v.trim() ? true : '名称不能为空')
      }
    )
    name = String(res.value || '').trim()
  } catch {
    return
  }
  if (!name) return
  const dp = dateParams()
  presets.value = saveReportPreset({
    name,
    granularity: granularity.value,
    date_from: dp.date_from ?? '',
    date_to: dp.date_to ?? ''
  })
  presetSel.value = name
  ElMessage.success(`已保存筛选：${name}`)
}

function applyPreset(name: string | undefined) {
  if (!name) return
  const preset = presets.value.find((p) => p.name === name)
  if (!preset) return
  granularity.value = preset.granularity
  if (preset.date_from && preset.date_to) {
    dateRange.value = [preset.date_from, preset.date_to]
  }
  reload()
  ElMessage.success(`已应用筛选：${preset.name}`)
}

function deletePreset() {
  if (!presetSel.value) return
  presets.value = removeReportPreset(presetSel.value)
  presetSel.value = ''
  ElMessage.success('已删除保存的筛选')
}

/* ---------------- 分享筛选（v1.20） ---------------- */
async function copyShareLink() {
  const dp = dateParams()
  try {
    const url = buildStatsShareUrl(window.location.href, {
      granularity: granularity.value,
      date_from: dp.date_from,
      date_to: dp.date_to
    })
    await copyText(url)
    ElMessage.success('已复制当前筛选的分享链接')
  } catch {
    ElMessage.error('复制失败，请手动复制地址栏链接')
  }
}

/* ---------------- 定时邮件报表（v1.20） ---------------- */
const schedules = ref<ReportSchedule[]>([])
const scheduleLoading = ref(false)
const scheduleDialog = ref(false)
const scheduleSubmitting = ref(false)
const scheduleEditingId = ref<number | null>(null)
const scheduleForm = ref<{
  name: string
  frequency: 'daily' | 'weekly' | 'monthly'
  recipients: string
  enabled: boolean
}>({
  name: '',
  frequency: 'weekly',
  recipients: '',
  enabled: true
})
const FREQ_LABELS: Record<string, string> = { daily: '每日', weekly: '每周', monthly: '每月' }

async function loadSchedules() {
  scheduleLoading.value = true
  try {
    const res = await listReportSchedules()
    schedules.value = Array.isArray(res) ? res : []
  } catch {
    schedules.value = []
  } finally {
    scheduleLoading.value = false
  }
}

function openScheduleDialog(raw?: unknown) {
  const row = raw as ReportSchedule | undefined
  scheduleEditingId.value = row?.id ?? null
  scheduleForm.value = row
    ? { name: row.name, frequency: row.frequency, recipients: row.recipients, enabled: row.enabled }
    : { name: '', frequency: 'weekly', recipients: '', enabled: true }
  scheduleDialog.value = true
}

async function submitSchedule() {
  const f = scheduleForm.value
  if (!f.name.trim()) {
    ElMessage.warning('请填写报表名称')
    return
  }
  if (!f.recipients.trim()) {
    ElMessage.warning('请填写至少一个收件人邮箱')
    return
  }
  scheduleSubmitting.value = true
  try {
    const payload = { name: f.name.trim(), frequency: f.frequency, recipients: f.recipients.trim(), enabled: f.enabled }
    if (scheduleEditingId.value) {
      await updateReportSchedule(scheduleEditingId.value, payload)
      ElMessage.success('定时报表已更新')
    } else {
      await createReportSchedule(payload)
      ElMessage.success('定时报表已创建')
    }
    scheduleDialog.value = false
    await loadSchedules()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存定时报表失败')
  } finally {
    scheduleSubmitting.value = false
  }
}

async function toggleSchedule(raw: unknown) {
  const row = raw as ReportSchedule
  try {
    await updateReportSchedule(row.id, {
      name: row.name,
      frequency: row.frequency,
      recipients: row.recipients,
      enabled: !row.enabled
    })
    ElMessage.success(!row.enabled ? '定时报表已启用' : '定时报表已停用')
    await loadSchedules()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '更新定时报表失败')
  }
}

async function removeSchedule(raw: unknown) {
  const row = raw as ReportSchedule
  try {
    await ElMessageBox.confirm(`确定删除定时报表「${row.name}」吗？删除后不会再发送邮件。`, '删除定时报表', {
      confirmButtonText: '删除',
      cancelButtonText: '取消',
      type: 'warning'
    })
  } catch {
    return
  }
  try {
    await deleteReportSchedule(row.id)
    ElMessage.success('定时报表已删除')
    await loadSchedules()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '删除定时报表失败')
  }
}

async function runScheduleNow(raw: unknown) {
  const row = raw as ReportSchedule
  try {
    const updated = await runReportSchedule(row.id)
    if (updated?.last_status) ElMessage.success(`已执行：${updated.last_status}`)
    else ElMessage.success('已触发发送')
    await loadSchedules()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '立即发送失败')
  }
}

onMounted(() => {
  const shared = parseStatsShareQuery(window.location.search)
  if (shared.granularity) granularity.value = shared.granularity
  if (shared.date_from && shared.date_to) dateRange.value = [shared.date_from, shared.date_to]
  presets.value = loadReportPresets()
  reload()
  loadGeoDistribution()
  startLive()
  loadSchedules()
})

onUnmounted(() => {
  stopLive()
})
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('数据分析') }}</h1>
      </div>
      <div class="filter-bar">
        <el-radio-group v-model="granularity" size="default" @change="handleFilterChange">
          <el-radio-button value="hour">按小时</el-radio-button>
          <el-radio-button value="day">按天</el-radio-button>
          <el-radio-button value="month">按月</el-radio-button>
        </el-radio-group>
        <el-date-picker
          v-model="dateRange"
          type="daterange"
          range-separator="至"
          start-placeholder="开始"
          end-placeholder="结束"
          value-format="YYYY-MM-DD"
          :shortcuts="[
            { text: '近 7 天', value: () => [dayjs().subtract(6, 'day').toDate(), new Date()] },
            { text: '近 30 天', value: () => [dayjs().subtract(29, 'day').toDate(), new Date()] },
            { text: '近 90 天', value: () => [dayjs().subtract(89, 'day').toDate(), new Date()] }
          ]"
          class="filter-range"
          @change="handleFilterChange"
        />
        <el-select
          v-model="presetSel"
          placeholder="已保存筛选"
          clearable
          class="preset-select"
          data-testid="stats-preset-select"
          @change="applyPreset"
        >
          <el-option v-for="p in presets" :key="p.name" :label="p.name" :value="p.name" />
        </el-select>
        <el-button data-testid="stats-preset-save" @click="saveCurrentPreset">保存筛选</el-button>
        <el-button v-if="presetSel" data-testid="stats-preset-delete" @click="deletePreset">删除</el-button>
        <el-button data-testid="stats-share-link" @click="copyShareLink">分享链接</el-button>
        <el-button :icon="Refresh" circle aria-label="刷新" title="刷新" @click="reload" />
        <el-button
          v-if="canExport"
          :icon="Download"
          :loading="exporting"
          title="按当前筛选导出 CSV"
          @click="exportCsv()"
          >导出</el-button
        >
      </div>
    </div>

    <SectionTabs :items="analysisTabs" aria-label="数据分析分区" />

    <!-- 实时访问（SSE，v1.17）：展示当前工作区最新发生的非机器人点击 -->
    <section class="app-card live-card" data-testid="live-clicks-card">
      <header class="live-head">
        <div class="live-title-wrap">
          <h3 class="chart-card__title">
            <span
              class="live-dot"
              :class="{ 'live-dot--on': liveStatus === 'open' && !livePaused }"
              aria-hidden="true"
            ></span>
            实时访问
          </h3>
          <span class="chart-card__sub">
            {{ livePaused ? '已暂停' : liveStatus === 'open' ? '实时连接中 · 仅统计非机器人点击' : '连接中…' }}
          </span>
        </div>
        <div class="live-meta">
          <span class="live-count-label">本次会话</span>
          <span class="live-count mono" data-testid="live-clicks-count">{{ liveCount }}</span>
          <el-button size="small" :data-testid="livePaused ? 'live-resume' : 'live-pause'" @click="toggleLive">
            {{ livePaused ? '继续' : '暂停' }}
          </el-button>
        </div>
      </header>
      <ul v-if="liveEvents.length" class="live-list" data-testid="live-clicks-list">
        <li v-for="(evt, i) in liveEvents" :key="`${evt.at}-${evt.uid}-${i}`" class="live-item">
          <a v-if="evt.short_url" :href="evt.short_url" target="_blank" rel="noopener" class="mono live-uid">{{
            evt.uid
          }}</a>
          <span v-else class="mono live-uid">{{ evt.uid }}</span>
          <span class="mono live-time">{{
            evt.at ? dayjs.unix(evt.at).format('HH:mm:ss') : dayjs().format('HH:mm:ss')
          }}</span>
        </li>
      </ul>
      <p v-else class="live-empty">等待新的点击…（打开短链后这里会实时出现）</p>
    </section>

    <!-- 趋势图 -->
    <section class="app-card chart-card">
      <header class="chart-card__head chart-card__head--wrap">
        <h3 class="chart-card__title">点击趋势</h3>
        <div class="chart-card__tools">
          <span v-if="compareSummary" class="compare-summary" data-testid="compare-summary">
            较上期
            <b
              :class="
                compareSummary.pct === null
                  ? 'is-up'
                  : compareSummary.pct > 0
                    ? 'is-up'
                    : compareSummary.pct < 0
                      ? 'is-down'
                      : ''
              "
            >
              {{ compareSummary.pct === null ? '新增' : `${compareSummary.pct > 0 ? '+' : ''}${compareSummary.pct}%` }}
            </b>
            <span class="mono">（本期 {{ compareSummary.current }} / 上期 {{ compareSummary.previous }}）</span>
          </span>
          <label class="compare-toggle">
            <el-switch v-model="comparePrev" size="small" data-testid="stats-compare-toggle" @change="loadTrend" />
            <span>对比上期</span>
          </label>
          <span class="chart-card__legend mono"
            ><i class="lg lg--clicks"></i>点击量<i class="lg lg--new"></i>新增短链</span
          >
        </div>
      </header>
      <div v-loading="loading" class="chart-box">
        <VChart v-if="Object.keys(trendOption).length" :option="trendOption" autoresize class="chart" />
        <el-empty v-else-if="!loading" description="暂无数据" />
      </div>
    </section>

    <div class="split">
      <!-- Top 10 -->
      <section class="app-card chart-card">
        <header class="chart-card__head">
          <h3 class="chart-card__title">热门 Top 10</h3>
          <span class="chart-card__sub">按点击量排序</span>
        </header>
        <div v-loading="topLoading" class="chart-box chart-box--bar">
          <VChart v-if="Object.keys(topOption).length" :option="topOption" autoresize class="chart" />
          <el-empty v-else-if="!topLoading" description="暂无数据" />
        </div>
      </section>

      <!-- 最近创建 -->
      <section class="app-card chart-card">
        <header class="chart-card__head">
          <h3 class="chart-card__title">最近创建</h3>
          <span class="chart-card__sub">最近 20 条</span>
        </header>
        <div v-loading="recentLoading" class="recent-wrap">
          <table class="recent">
            <tbody>
              <tr v-for="row in recentRows" :key="row.id">
                <td>
                  <a :href="shortUrlOf(row)" target="_blank" rel="noopener" class="mono recent__uid">
                    {{ row.uid }}
                  </a>
                </td>
                <td class="recent__src">
                  <el-tag size="small" effect="plain" round>{{ SOURCE_LABELS[row.source] ?? row.source }}</el-tag>
                </td>
                <td class="mono recent__clicks">{{ row.clicks.toLocaleString() }}</td>
                <td class="mono recent__time">{{ dayjs(row.created_at).format('MM-DD HH:mm') }}</td>
                <td>
                  <button class="mini-btn" aria-label="复制短链" title="复制" @click="handleCopy(row)">
                    <el-icon :size="12"><DocumentCopy /></el-icon>
                  </button>
                </td>
              </tr>
            </tbody>
          </table>
          <el-empty v-if="!recentLoading && !recentRows.length" description="暂无数据" />
        </div>
      </section>
    </div>

    <div class="split">
      <!-- 地域分布 -->
      <section class="app-card chart-card">
        <header class="chart-card__head">
          <h3 class="chart-card__title">地域分布</h3>
          <span class="chart-card__sub">近 30 天 · 前 12 名</span>
        </header>
        <div v-loading="geoLoading" class="dist-wrap">
          <el-table v-if="countryRows.length" :data="countryRows" size="small">
            <el-table-column label="国家/地区" min-width="140">
              <template #default="{ row }">
                <span>{{ countryFlag(row.label) }}</span>
                <span class="dist-name">{{ countryName(row.label) }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="clicks" label="次数" width="90" align="center" />
          </el-table>
          <el-empty v-else-if="!geoLoading" description="暂无地域数据" />
        </div>
      </section>

      <!-- 来源类型 -->
      <section class="app-card chart-card">
        <header class="chart-card__head">
          <h3 class="chart-card__title">来源类型</h3>
          <span class="chart-card__sub">近 30 天</span>
        </header>
        <div v-loading="geoLoading" class="dist-wrap">
          <el-table v-if="refTypeRows.length" :data="refTypeRows" size="small">
            <el-table-column label="类型" min-width="120">
              <template #default="{ row }">
                <span>{{ refTypeIcon(row.label) }}</span>
                <span class="dist-name">{{ row.label }}</span>
              </template>
            </el-table-column>
            <el-table-column prop="clicks" label="次数" width="90" align="center" />
          </el-table>
          <el-empty v-else-if="!geoLoading" description="暂无来源数据" />
        </div>
      </section>
    </div>

    <!-- UTM 投放分析（v1.39）：点击时快照最终目标 URL 的 utm_*，并按来源/媒介/活动归因点击与转化 -->
    <section class="app-card chart-card utm-card" data-testid="stats-utm-card">
      <header class="chart-card__head utm-head">
        <div>
          <h3 class="chart-card__title">{{ t('UTM 投放分析') }}</h3>
          <p class="utm-sub">
            {{
              t(
                '按跳转最终目标的 utm_source / utm_medium / utm_campaign 归因；旧点击与未带 UTM 的链接计入「未标记」，转化按 click_id 关联。'
              )
            }}
          </p>
        </div>
        <span v-if="utmStats" class="utm-meta mono">
          {{
            t('已标记 {tagged} / 共 {total} 次点击 · {conversions} 次转化', {
              tagged: utmStats.tagged_clicks.toLocaleString(),
              total: utmStats.total_clicks.toLocaleString(),
              conversions: utmStats.total_conversions.toLocaleString()
            })
          }}
        </span>
      </header>
      <div v-loading="utmLoading" class="utm-body">
        <div v-if="utmStats && utmStats.total_clicks > 0" class="utm-grid">
          <div v-for="dim in utmDimensions" :key="dim.key" class="utm-col" :data-testid="`utm-${dim.key}`">
            <h4 class="utm-col__title">
              {{ dim.title }}<span class="utm-code mono">{{ dim.code }}</span>
            </h4>
            <el-table v-if="dim.rows.length" :data="dim.rows" size="small">
              <el-table-column :label="dim.label" min-width="86" show-overflow-tooltip>
                <template #default="{ row }">{{ utmLabel(row.label) }}</template>
              </el-table-column>
              <el-table-column prop="clicks" :label="t('点击')" width="62" align="center" />
              <el-table-column prop="conversions" :label="t('转化')" width="62" align="center" />
              <el-table-column :label="t('转化金额')" min-width="100">
                <template #default="{ row }">
                  <span class="mono utm-values">{{ utmValueText(row.values) }}</span>
                </template>
              </el-table-column>
            </el-table>
            <p v-else class="utm-empty">{{ t('暂无数据') }}</p>
          </div>
        </div>
        <el-empty v-else-if="!utmLoading" :description="t('当前区间暂无 UTM 数据')" :image-size="56" />
      </div>
    </section>

    <div class="split">
      <!-- 省份分布（v1.31） -->
      <section class="app-card chart-card" data-testid="stats-provinces-card">
        <header class="chart-card__head">
          <h3 class="chart-card__title">省份分布</h3>
          <span class="chart-card__sub">近 30 天 · 前 12 名</span>
        </header>
        <div v-loading="geoLoading" class="dist-wrap">
          <el-table v-if="provinceRows.length" :data="provinceRows" size="small">
            <el-table-column prop="label" label="省份" min-width="140" />
            <el-table-column prop="clicks" label="次数" width="90" align="center" />
          </el-table>
          <el-empty v-else-if="!geoLoading" description="暂无省份数据（需配置 GeoIP 数据库）" />
        </div>
      </section>

      <!-- 城市分布（v1.31） -->
      <section class="app-card chart-card" data-testid="stats-cities-card">
        <header class="chart-card__head">
          <h3 class="chart-card__title">城市分布</h3>
          <span class="chart-card__sub">近 30 天 · 前 12 名</span>
        </header>
        <div v-loading="geoLoading" class="dist-wrap">
          <el-table v-if="cityRows.length" :data="cityRows" size="small">
            <el-table-column prop="label" label="城市" min-width="140" />
            <el-table-column prop="clicks" label="次数" width="90" align="center" />
          </el-table>
          <el-empty v-else-if="!geoLoading" description="暂无城市数据（需配置 GeoIP 数据库）" />
        </div>
      </section>
    </div>

    <!-- 定时邮件报表（v1.20）：日/周/月自动把概览 + 趋势 + Top 链接发送到指定收件人 -->
    <section class="app-card schedule-card" data-testid="report-schedules-card">
      <header class="chart-card__head">
        <div>
          <h3 class="chart-card__title">定时邮件报表</h3>
          <span class="chart-card__sub"
            >按日 / 周 / 月自动把概览、趋势与 Top 链接发送到指定邮箱（复用系统 SMTP 配置）</span
          >
        </div>
        <el-button v-if="canExport" type="primary" data-testid="report-schedule-new" @click="openScheduleDialog()"
          >新建定时报表</el-button
        >
      </header>
      <div v-loading="scheduleLoading" class="schedule-wrap">
        <el-table v-if="schedules.length" :data="schedules" size="small" data-testid="report-schedule-table">
          <el-table-column prop="name" label="名称" min-width="130" />
          <el-table-column label="频率" width="84">
            <template #default="{ row }">{{ FREQ_LABELS[row.frequency] ?? row.frequency }}</template>
          </el-table-column>
          <el-table-column prop="recipients" label="收件人" min-width="180" show-overflow-tooltip />
          <el-table-column label="状态" width="84">
            <template #default="{ row }">
              <el-tag size="small" :type="row.enabled ? 'success' : 'info'" effect="plain" round>{{
                row.enabled ? '已启用' : '已停用'
              }}</el-tag>
            </template>
          </el-table-column>
          <el-table-column label="下次发送" width="152">
            <template #default="{ row }">{{
              row.next_run_at ? dayjs(row.next_run_at).format('YYYY-MM-DD HH:mm') : '—'
            }}</template>
          </el-table-column>
          <el-table-column label="上次结果" min-width="160" show-overflow-tooltip>
            <template #default="{ row }">{{ row.last_status || '尚未发送' }}</template>
          </el-table-column>
          <el-table-column label="操作" width="236" fixed="right">
            <template #default="{ row }">
              <el-button
                link
                type="primary"
                size="small"
                :data-testid="`report-schedule-run-${row.id}`"
                @click="runScheduleNow(row)"
                >立即发送</el-button
              >
              <el-button
                link
                size="small"
                :data-testid="`report-schedule-toggle-${row.id}`"
                @click="toggleSchedule(row)"
                >{{ row.enabled ? '停用' : '启用' }}</el-button
              >
              <el-button link size="small" @click="openScheduleDialog(row)">编辑</el-button>
              <el-button
                link
                type="danger"
                size="small"
                :data-testid="`report-schedule-delete-${row.id}`"
                @click="removeSchedule(row)"
                >删除</el-button
              >
            </template>
          </el-table-column>
        </el-table>
        <el-empty
          v-else-if="!scheduleLoading"
          description="暂无定时报表，点击右上角「新建定时报表」按日/周/月自动发送统计邮件"
        />
      </div>
    </section>

    <el-dialog
      v-model="scheduleDialog"
      :title="scheduleEditingId ? '编辑定时报表' : '新建定时报表'"
      width="480px"
      :close-on-click-modal="false"
    >
      <el-form label-position="top">
        <el-form-item label="报表名称" required>
          <el-input
            v-model="scheduleForm.name"
            maxlength="64"
            placeholder="例如：每周运营周报"
            data-testid="report-schedule-name"
          />
        </el-form-item>
        <el-form-item label="发送频率" required>
          <el-select v-model="scheduleForm.frequency" class="u-w-full" data-testid="report-schedule-frequency">
            <el-option label="每日（每天 09:00）" value="daily" />
            <el-option label="每周（每周一 09:00）" value="weekly" />
            <el-option label="每月（每月 1 日 09:00）" value="monthly" />
          </el-select>
        </el-form-item>
        <el-form-item label="收件人邮箱" required>
          <el-input
            v-model="scheduleForm.recipients"
            placeholder="多个邮箱用逗号分隔，最多 10 个"
            data-testid="report-schedule-recipients"
          />
        </el-form-item>
        <el-form-item label="启用">
          <el-switch v-model="scheduleForm.enabled" data-testid="report-schedule-enabled" />
        </el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="scheduleDialog = false">取消</el-button>
        <el-button
          type="primary"
          :loading="scheduleSubmitting"
          data-testid="report-schedule-submit"
          @click="submitSchedule"
          >保存</el-button
        >
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.filter-bar {
  display: flex;
  align-items: center;
  gap: 12px;
  flex-wrap: wrap;
}

.chart-card {
  padding: 18px 20px 12px;
}

.chart-card:not(:last-child) {
  margin-bottom: 16px;
}

.chart-card__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 6px;
}

.chart-card__title {
  margin: 0;
  font-size: 15.5px;
  font-weight: 800;
  color: var(--dwz-ink);
}

.chart-card__sub {
  font-size: 10px;
  letter-spacing: 0.2em;
  color: var(--dwz-text-dim);
}

.chart-card__legend {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}

.lg {
  display: inline-block;
  width: 14px;
  height: 4px;
  border-radius: 2px;
  margin-left: 8px;
}

.lg--clicks {
  background: var(--dwz-petrol);
  margin-left: 0;
}
.lg--new {
  background: var(--dwz-amber);
}

.chart-box {
  height: 320px;
}

.chart-box--bar {
  height: 380px;
}

.chart {
  width: 100%;
  height: 100%;
}

.split {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  align-items: start;
}

@media (max-width: 1100px) {
  .split {
    grid-template-columns: 1fr;
  }
}

/* UTM 投放分析（v1.39） */
.utm-card {
  margin-bottom: 16px;
}

.utm-head {
  align-items: flex-start;
  gap: 12px;
  flex-wrap: wrap;
}

.utm-sub {
  max-width: 860px;
  margin: 4px 0 0;
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--dwz-text-dim);
}

.utm-meta {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
  white-space: nowrap;
}

.utm-body {
  min-height: 80px;
  padding-top: 6px;
}

.utm-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 14px;
  align-items: start;
}

.utm-col {
  min-width: 0;
}

.utm-col__title {
  display: flex;
  align-items: center;
  gap: 6px;
  margin: 4px 0 8px;
  font-size: 12.5px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.utm-code {
  font-size: 10.5px;
  font-weight: 500;
  color: var(--dwz-text-dim);
}

.utm-values {
  font-size: 11px;
  color: var(--dwz-text-dim-strong);
  word-break: break-word;
}

.utm-empty {
  margin: 10px 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
}

@media (max-width: 1100px) {
  .utm-grid {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 640px) {
  .utm-head {
    gap: 4px;
  }
  .utm-meta {
    white-space: normal;
  }
}

/* 最近创建紧凑表格 */
.recent-wrap {
  max-height: 392px;
  overflow-y: auto;
}

.recent {
  width: 100%;
  border-collapse: collapse;
  font-size: 12.5px;
}

.recent td {
  padding: 8px 6px;
  border-bottom: 1px solid #eef3f4;
  vertical-align: middle;
}

.recent tr:last-child td {
  border-bottom: none;
}

.recent tr {
  transition: background-color 0.14s ease;
}

.recent tr:hover {
  background: #f4f9f9;
}

.recent__uid {
  color: var(--dwz-petrol);
  font-weight: 700;
  text-decoration: none;
}

.recent__uid:hover {
  color: var(--dwz-amber-deep);
}

.recent__clicks {
  text-align: right;
  font-weight: 700;
  color: var(--dwz-ink);
  white-space: nowrap;
}

.recent__time {
  color: var(--dwz-text-dim);
  white-space: nowrap;
  text-align: right;
}

.recent__src {
  text-align: center;
}

.mini-btn {
  display: inline-grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border: 1px solid var(--dwz-line);
  border-radius: 6px;
  background: var(--el-bg-color);
  color: var(--dwz-text-dim);
  cursor: pointer;
  transition: all 0.15s ease;
}

.mini-btn:hover {
  color: var(--dwz-petrol);
  border-color: var(--dwz-petrol);
}

/* 地域分布 / 来源类型的国家名与图标间距（原为内联 style，CSP 收紧后改为类名） */
.dist-name {
  margin-left: 6px;
}

/* ≤640px：筛选条与紧凑表格收缩，保证无横向溢出 */
@media (max-width: 640px) {
  .filter-bar {
    gap: 8px;
    width: 100%;
  }
  .filter-bar .filter-range {
    width: 100% !important;
  }
  .filter-bar .el-radio-group {
    flex: 1 1 auto;
  }
  .chart-card {
    padding: 14px 12px 10px;
  }
  .chart-card__head {
    flex-wrap: wrap;
    gap: 4px 10px;
  }
  .recent {
    font-size: 12px;
  }
  .recent td {
    padding: 7px 4px;
  }
  .recent__src {
    display: none;
  }
}

.live-card {
  padding: 16px 20px;
  margin-bottom: 16px;
}

.live-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
}

.live-title-wrap {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.live-dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  margin-right: 6px;
  border-radius: 50%;
  background: var(--dwz-text-dim, #94a3b8);
  vertical-align: middle;
}

.live-dot--on {
  background: #16a34a;
  box-shadow: 0 0 0 4px rgba(22, 163, 74, 0.18);
  animation: live-pulse 1.6s ease-in-out infinite;
}

@keyframes live-pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.45;
  }
}

.live-meta {
  display: flex;
  align-items: center;
  gap: 8px;
}

.live-count-label {
  font-size: 12px;
  color: var(--dwz-text-dim, #64748b);
}

.live-count {
  font-size: 20px;
  font-weight: 700;
  min-width: 28px;
  text-align: right;
}

.live-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 12px 0 0;
  padding: 0;
  list-style: none;
  max-height: 92px;
  overflow-y: auto;
}

.live-item {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 4px 10px;
  border: 1px solid var(--dwz-line, #e2e8f0);
  border-radius: 999px;
  font-size: 12px;
  background: var(--el-bg-color, #fff);
}

.live-uid {
  font-weight: 600;
  text-decoration: none;
  color: var(--dwz-petrol, #155ef0);
}

.live-time {
  color: var(--dwz-text-dim, #64748b);
}

.live-empty {
  margin: 10px 0 0;
  font-size: 12.5px;
  color: var(--dwz-text-dim, #64748b);
}

.preset-select {
  width: 140px;
}

@media (max-width: 640px) {
  .preset-select {
    width: 100%;
  }
}

.chart-card__head--wrap {
  flex-wrap: wrap;
  gap: 8px;
}

.chart-card__tools {
  display: flex;
  align-items: center;
  gap: 14px;
  flex-wrap: wrap;
}

.compare-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  font-size: 12px;
  color: var(--dwz-text-dim);
  cursor: pointer;
}

.compare-summary {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.compare-summary .is-up {
  color: #cf1322;
}
.compare-summary .is-down {
  color: #237804;
}

.schedule-card {
  margin-top: 16px;
  padding: 18px 20px 16px;
}

.schedule-wrap {
  margin-top: 8px;
  min-height: 60px;
}
</style>
