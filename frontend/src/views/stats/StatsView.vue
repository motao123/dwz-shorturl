<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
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
import { getTrend, getTop, getRecent, getCountries, getReferrerTypes, exportStatsCsv, type TrendGranularity, type RecentUrl, type TrendPoint } from '@/api/stats'
import { SOURCE_LABELS, shortUrlOf } from '@/utils/constants'
import { copyText } from '@/utils/clipboard'
import { useChartTheme } from '@/composables/useChartTheme'
import { useExportCsv } from '@/composables/useExportCsv'
import { useAuthStore } from '@/stores/auth'
import { hasPermission } from '@/utils/permission'

const auth = useAuthStore()
const canExport = computed(() => auth.isSuperAdmin || hasPermission('stats.export'))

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

const trendOption = ref<ECOption>({})
const topOption = ref<ECOption>({})
const recentRows = ref<RecentUrl[]>([])
const countryRows = ref<TrendPoint[]>([])
const refTypeRows = ref<TrendPoint[]>([])

/** ISO 3166-1 alpha-2 → 中文名 + 旗帜 emoji（地域分布展示） */
const COUNTRY_NAMES: Record<string, string> = {
  CN: '中国', HK: '中国香港', MO: '中国澳门', TW: '中国台湾', US: '美国', JP: '日本',
  KR: '韩国', SG: '新加坡', GB: '英国', DE: '德国', FR: '法国', IT: '意大利',
  ES: '西班牙', RU: '俄罗斯', NL: '荷兰', CA: '加拿大', AU: '澳大利亚', NZ: '新西兰',
  IN: '印度', MY: '马来西亚', TH: '泰国', VN: '越南', ID: '印度尼西亚', PH: '菲律宾',
  BR: '巴西', TR: '土耳其', AE: '阿联酋', SA: '沙特阿拉伯', MX: '墨西哥', CH: '瑞士',
  SE: '瑞典', NO: '挪威', FI: '芬兰', DK: '丹麦', PL: '波兰', UA: '乌克兰',
  IE: '爱尔兰', AT: '奥地利', PT: '葡萄牙', GR: '希腊', CZ: '捷克', IL: '以色列',
  AR: '阿根廷', CL: '智利', ZA: '南非', EG: '埃及', PK: '巴基斯坦', KZ: '哈萨克斯坦'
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
    case '搜索引擎': return '🔍'
    case '社交媒体': return '📣'
    case '直接访问': return '🔗'
    default: return '🌐'
  }
}

async function loadGeoDistribution() {
  geoLoading.value = true
  try {
    countryRows.value = await getCountries(12)
    refTypeRows.value = await getReferrerTypes(8)
  } catch {
    countryRows.value = []
    refTypeRows.value = []
  } finally {
    geoLoading.value = false
  }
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
              x: 0, y: 0, x2: 0, y2: 1,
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
        }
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
              x: 0, y: 0, x2: 1, y2: 0,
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
}

function handleFilterChange() {
  loadTrend()
  loadTop()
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

onMounted(() => {
  reload()
  loadGeoDistribution()
})
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">
          统计分析
          <small>ANALYTICS · 趋势 / Top 榜 / 最近创建</small>
        </h1>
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
        <el-button :icon="Refresh" circle aria-label="刷新" title="刷新" @click="reload" />
        <el-button v-if="canExport" :icon="Download" :loading="exporting" title="按当前筛选导出 CSV" @click="exportCsv()">导出</el-button>
      </div>
    </div>

    <!-- 趋势图 -->
    <section class="app-card chart-card">
      <header class="chart-card__head">
        <h3 class="chart-card__title">点击趋势</h3>
        <span class="chart-card__legend mono"><i class="lg lg--clicks"></i>点击量<i class="lg lg--new"></i>新增短链</span>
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
          <span class="chart-card__sub mono">BY CLICKS</span>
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
          <span class="chart-card__sub mono">RECENT 20</span>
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
          <span class="chart-card__sub mono">近 30 天 · TOP 12</span>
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
          <span class="chart-card__sub mono">近 30 天</span>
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

.lg--clicks { background: var(--dwz-petrol); margin-left: 0; }
.lg--new { background: var(--dwz-amber); }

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
</style>
