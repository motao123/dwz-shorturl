<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { Link, Sunny, Pointer, PieChart, Refresh, ArrowRight } from '@element-plus/icons-vue'
import VChart from 'vue-echarts'
import { use } from 'echarts/core'
import { CanvasRenderer } from 'echarts/renderers'
import { LineChart } from 'echarts/charts'
import { GridComponent, TooltipComponent, DataZoomComponent } from 'echarts/components'
import type { ComposeOption } from 'echarts/core'
import type { LineSeriesOption } from 'echarts/charts'
import type { GridComponentOption, TooltipComponentOption, DataZoomComponentOption } from 'echarts/components'
import { getOverview, getTrend } from '@/api/stats'
import type { StatsOverview } from '@/api/stats'
import { useChartTheme } from '@/composables/useChartTheme'
import { getTodo, type TodoSummary } from '@/api/todo'

use([CanvasRenderer, LineChart, GridComponent, TooltipComponent, DataZoomComponent])
type ECOption = ComposeOption<LineSeriesOption | GridComponentOption | TooltipComponentOption | DataZoomComponentOption>

const chart = useChartTheme()
const router = useRouter()

const loading = ref(false)
const chartLoading = ref(false)

const todo = ref<TodoSummary | null>(null)
const todoLoading = ref(false)

async function loadTodo() {
  todoLoading.value = true
  try {
    todo.value = await getTodo()
  } catch {
    todo.value = null
  } finally {
    todoLoading.value = false
  }
}

function openTodo(link: string) {
  if (link) router.push(link)
}

const overview = reactive<StatsOverview>({
  total_urls: 0,
  total_clicks: 0,
  today_new: 0,
  today_clicks: 0,
  active_rate: 0
})

/** 数字滚动动画 */
const display = reactive({ total: 0, newToday: 0, clicksToday: 0, rate: 0 })
const animTimers: number[] = []

function animateTo(key: keyof typeof display, target: number, decimals = 0, duration = 900) {
  const start = display[key]
  const startTime = performance.now()
  const step = (now: number) => {
    const t = Math.min((now - startTime) / duration, 1)
    const eased = 1 - Math.pow(1 - t, 3)
    const value = start + (target - start) * eased
    display[key] = decimals > 0 ? Number(value.toFixed(decimals)) : Math.round(value)
    if (t < 1) animTimers.push(requestAnimationFrame(step))
  }
  animTimers.push(requestAnimationFrame(step))
}

// 后端 service/stats.go 已经把 active_rate 算成百分数（clicked/total*100）。
// 这里原来又做了一次 `rate > 1 ? rate : rate*100`：真实活跃率 0.8% 会被放大成
// 80%，运维据此会以为健康度良好。现在只做格式化，不再二次放大。
function rateToPercent(rate: number): number {
  return Number(rate.toFixed(1))
}

async function loadOverview() {
  loading.value = true
  try {
    const data = await getOverview()
    if (data) {
      Object.assign(overview, data)
      animateTo('total', data.total_urls ?? 0)
      animateTo('newToday', data.today_new ?? 0)
      animateTo('clicksToday', data.today_clicks ?? 0)
      animateTo('rate', rateToPercent(data.active_rate ?? 0), 1)
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '概览数据加载失败')
  } finally {
    loading.value = false
  }
}

/** #rrggbb → rgba(r,g,b,a)，保持渐变与主题色一致 */
function hexToRgba(hex: string, alpha: number): string {
  const m = /^#?([0-9a-f]{6})$/i.exec(hex.trim())
  if (!m) return hex
  const n = parseInt(m[1], 16)
  return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`
}

const chartOption = ref<ECOption>({})

async function loadTrend() {
  chartLoading.value = true
  try {
    const points = (await getTrend({ granularity: 'day', days: 7 })) ?? []
    const c = chart.value
    chartOption.value = {
      tooltip: {
        trigger: 'axis',
        backgroundColor: c.tooltipBg,
        borderWidth: 0,
        textStyle: { color: c.tooltipFg, fontSize: 12.5 },
        axisPointer: { type: 'line', lineStyle: { color: c.accent, width: 1, type: 'dashed' } }
      },
      grid: { left: 8, right: 18, top: 26, bottom: 6, containLabel: true },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: points.map((p) => p.label),
        axisLine: { lineStyle: { color: c.grid } },
        axisTick: { show: false },
        axisLabel: { color: c.axis, fontSize: 11.5, fontFamily: c.fontMono }
      },
      yAxis: {
        type: 'value',
        minInterval: 1,
        axisLabel: { color: c.axis, fontSize: 11.5, fontFamily: c.fontMono },
        splitLine: { lineStyle: { color: c.grid, type: 'dashed' } }
      },
      series: [
        {
          name: '点击量',
          type: 'line',
          smooth: true,
          symbol: 'circle',
          symbolSize: 7,
          data: points.map((p) => p.clicks),
          lineStyle: { width: 3, color: c.primary },
          itemStyle: { color: c.primary, borderColor: c.tooltipBg, borderWidth: 2 },
          emphasis: { itemStyle: { color: c.accent, borderColor: c.tooltipBg } },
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
        }
      ]
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '趋势数据加载失败')
  } finally {
    chartLoading.value = false
  }
}

function reload() {
  loadOverview()
  loadTrend()
  loadTodo()
}

interface StatCard {
  key: keyof typeof display
  label: string
  sub: string
  icon: typeof Link
  tone: string
  suffix?: string
}

const statCards: StatCard[] = [
  { key: 'total', label: '短链总数', sub: 'SHORT URLS', icon: Link, tone: 'petrol' },
  { key: 'newToday', label: '今日新增', sub: 'NEW TODAY', icon: Sunny, tone: 'amber' },
  { key: 'clicksToday', label: '今日点击', sub: 'CLICKS TODAY', icon: Pointer, tone: 'green' },
  { key: 'rate', label: '活跃率', sub: 'ACTIVE RATE', icon: PieChart, tone: 'steel', suffix: '%' }
]

onMounted(reload)
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">
          仪表盘
          <small>OVERVIEW · 运营全景</small>
        </h1>
      </div>
      <el-button :icon="Refresh" circle aria-label="刷新数据" @click="reload" title="刷新数据" />
    </div>

    <!-- 指标卡 -->
    <div class="stats-grid">
      <div v-for="card in statCards" :key="card.key" class="stat" :class="`stat--${card.tone}`">
        <div class="stat__icon">
          <el-icon :size="22"><component :is="card.icon" /></el-icon>
        </div>
        <div class="stat__body">
          <span class="stat__label mono">{{ card.sub }}</span>
          <span class="stat__value mono">
            <template v-if="loading">··</template>
            <template v-else>
              {{ display[card.key].toLocaleString() }}<i v-if="card.suffix">{{ card.suffix }}</i>
            </template>
          </span>
          <span class="stat__name">{{ card.label }}</span>
        </div>
      </div>
    </div>

    <div class="dash-grid">
      <!-- 待办工作台 -->
      <section class="todo-card app-card">
        <header class="chart-card__head">
          <div>
            <h3 class="chart-card__title">待办工作台</h3>
            <p class="chart-card__sub mono">ACTION REQUIRED · 需要处理的事项</p>
          </div>
          <span class="todo-total" :class="{ 'todo-total--clear': (todo?.total ?? 0) === 0 }">
            {{ (todo?.total ?? 0) === 0 ? '全部正常' : `${todo?.total ?? 0} 项待处理` }}
          </span>
        </header>
        <div v-loading="todoLoading" class="todo-list">
          <button
            v-for="item in todo?.items ?? []"
            :key="item.key"
            type="button"
            class="todo-item"
            :class="`todo-item--${item.severity}`"
            @click="openTodo(item.link)"
          >
            <span class="todo-dot" aria-hidden="true"></span>
            <span class="todo-body">
              <b>{{ item.label }}</b>
              <small>
                <template v-if="item.count > 0"><span class="mono">{{ item.count }}</span> {{ item.description }}</template>
                <template v-else>暂无待处理事项</template>
              </small>
            </span>
            <el-icon class="todo-arrow"><ArrowRight /></el-icon>
          </button>
          <el-empty v-if="!todoLoading && !todo" description="待办数据加载失败" :image-size="60" />
        </div>
      </section>

      <!-- 趋势图 -->
      <section class="chart-card app-card">
      <header class="chart-card__head">
        <div>
          <h3 class="chart-card__title">近 7 日点击趋势</h3>
          <p class="chart-card__sub mono">CLICK TREND · DAILY</p>
        </div>
        <span class="chart-card__legend mono">
          <i></i>点击量
        </span>
      </header>
      <div v-loading="chartLoading" class="chart-card__body">
        <VChart v-if="Object.keys(chartOption).length" :option="chartOption" autoresize class="chart" />
        <el-empty v-else-if="!chartLoading" description="暂无趋势数据" />
      </div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.stats-grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(230px, 1fr));
  gap: 16px;
  margin-bottom: 18px;
}

.stat {
  position: relative;
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 18px 20px;
  background: var(--dwz-surface);
  border: 1px solid var(--dwz-line);
  box-shadow: 0 1px 2px rgba(16, 24, 40, 0.04);
  border-radius: 14px;
  overflow: hidden;
  transition: transform 0.2s ease, box-shadow 0.2s ease;
}

.stat::before {
  content: '';
  position: absolute;
  inset: 0 auto 0 0;
  width: 4px;
  background: var(--tone);
}

.stat:hover {
  transform: translateY(-3px);
  box-shadow: 0 12px 28px rgba(16, 24, 40, 0.09);
}

.stat--petrol { --tone: var(--dwz-petrol); }
.stat--amber { --tone: var(--dwz-amber); }
.stat--green { --tone: var(--dwz-good); }
.stat--steel { --tone: #3d6b9e; }

.stat__icon {
  width: 48px;
  height: 48px;
  flex-shrink: 0;
  display: grid;
  place-items: center;
  border-radius: 13px;
  color: var(--tone);
  background: color-mix(in srgb, var(--tone) 10%, var(--dwz-surface));
  border: 1px solid color-mix(in srgb, var(--tone) 20%, var(--dwz-surface));
}

.stat__body {
  display: flex;
  flex-direction: column;
  line-height: 1.3;
  min-width: 0;
}

.stat__label {
  font-size: 9.5px;
  letter-spacing: 0.18em;
  color: var(--dwz-text-dim);
}

.stat__value {
  font-size: 30px;
  font-weight: 700;
  letter-spacing: -0.03em;
  color: var(--dwz-ink);
  font-variant-numeric: tabular-nums;
}

.stat__value i {
  font-style: normal;
  font-size: 16px;
  color: var(--dwz-text-dim);
  margin-left: 1px;
}

.stat__name {
  font-size: 12.5px;
  color: var(--dwz-text-dim);
}

/* ---------------- 图表卡 ---------------- */

.chart-card {
  padding: 20px 22px 14px;
}

.chart-card__head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  margin-bottom: 8px;
}

.chart-card__title {
  margin: 0;
  font-size: 16.5px;
  font-weight: 800;
  color: var(--dwz-ink);
}

.chart-card__sub {
  margin: 3px 0 0;
  font-size: 10px;
  letter-spacing: 0.2em;
  color: var(--dwz-text-dim);
}

.chart-card__legend {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}

.chart-card__legend i {
  width: 16px;
  height: 4px;
  border-radius: 2px;
  background: linear-gradient(90deg, var(--dwz-petrol), var(--dwz-amber));
}

.chart-card__body {
  height: 340px;
}

.chart {
  width: 100%;
  height: 100%;
}

/* ---------------- 待办工作台 ---------------- */
.dash-grid {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1.05fr);
  gap: 16px;
}
.todo-card {
  padding: 20px 22px 14px;
}
.todo-total {
  display: inline-flex;
  align-items: center;
  height: 24px;
  padding: 0 10px;
  border-radius: 999px;
  background: var(--dwz-coral-soft);
  /* 用 --dwz-amber-deep 而不是 --dwz-amber：后者（#f0553d）压在 --dwz-coral-soft
     上只有 3.14:1，11px 粗体也不够 4.5:1；深一档在同样底色上是 4.7:1。 */
  color: var(--dwz-amber-deep);
  font-size: 11px;
  font-weight: 700;
  white-space: nowrap;
}
.todo-total--clear { background: color-mix(in srgb, var(--dwz-good) 12%, transparent); color: var(--dwz-good); }
.todo-list { display: grid; gap: 0; min-height: 120px; }
.todo-item {
  display: flex;
  align-items: center;
  gap: 10px;
  width: 100%;
  padding: 11px 4px;
  border: 0;
  border-bottom: 1px solid var(--dwz-line);
  background: transparent;
  text-align: left;
  cursor: pointer;
  transition: background-color 0.15s ease;
}
.todo-item:last-child { border-bottom: 0; }
.todo-item:hover { background: var(--dwz-surface-2); }
.todo-dot { width: 8px; height: 8px; border-radius: 50%; flex: none; background: var(--dwz-text-dim); }
.todo-item--warn .todo-dot { background: var(--dwz-warn); }
.todo-item--bad .todo-dot { background: var(--dwz-bad); }
.todo-item--ok .todo-dot { background: var(--dwz-good); }
.todo-body { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 2px; }
.todo-body b { font-size: 12.5px; font-weight: 650; color: var(--dwz-ink); }
.todo-body small { font-size: 11.5px; color: var(--dwz-text-dim); }
.todo-arrow { color: var(--dwz-text-dim); font-size: 13px; flex: none; }
.todo-item--ok .todo-arrow { opacity: 0.45; }
@media (max-width: 1100px) {
  .dash-grid { grid-template-columns: 1fr; }
}
</style>
