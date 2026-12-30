<script setup lang="ts">
import { onMounted, reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage } from 'element-plus/es/components/message/index'
import { Link, Sunny, Pointer, PieChart, ArrowRight, ArrowDown, Plus, TrendCharts } from '@element-plus/icons-vue'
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
import { t, todoText } from '@/i18n'
import { seedDemoData, cleanupDemoData } from '@/api/short-urls'
import { useAuthStore } from '@/stores/auth'

use([CanvasRenderer, LineChart, GridComponent, TooltipComponent, DataZoomComponent])
type ECOption = ComposeOption<LineSeriesOption | GridComponentOption | TooltipComponentOption | DataZoomComponentOption>

const chart = useChartTheme()
const router = useRouter()
const authStore = useAuthStore()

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
    ElMessage.error(err instanceof Error ? err.message : t('概览数据加载失败'))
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
          name: t('点击量'),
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
        }
      ]
    }
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('趋势数据加载失败'))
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
  icon: typeof Link
  tone: string
  suffix?: string
}

const statCards: StatCard[] = [
  { key: 'total', label: t('短链总数'), icon: Link, tone: 'petrol' },
  { key: 'newToday', label: t('今日新增'), icon: Sunny, tone: 'amber' },
  { key: 'clicksToday', label: t('今日点击'), icon: Pointer, tone: 'green' },
  { key: 'rate', label: t('活跃率'), icon: PieChart, tone: 'steel', suffix: '%' }
]

/* ---------------- 新装引导（v1.19） ---------------- */
const ONBOARDING_KEY = 'dwz_onboarding_dismissed'
const onboardingVisible = ref(false)
const onboardingSteps = [
  {
    key: 'link',
    title: '创建第一条短链',
    desc: '在短链管理生成短链，复制链接或下载二维码即可分享',
    to: '/short-urls',
    action: '去创建'
  },
  {
    key: 'domain',
    title: '配置域名与访问安全',
    desc: '绑定品牌域名提升信任度，并开启管理员两步验证保护账号安全',
    to: '/domains',
    action: '配置域名'
  },
  {
    key: 'data',
    title: '查看数据与集成',
    desc: '在数据分析查看点击与转化，或用 API 密钥、Webhook 接入业务系统',
    to: '/stats',
    action: '查看数据'
  }
]

function dismissOnboarding() {
  try {
    localStorage.setItem(ONBOARDING_KEY, '1')
  } catch {
    /* 隐私模式下忽略持久化失败 */
  }
  onboardingVisible.value = false
}

/* ---------------- 示例数据（v1.20）：一键生成 / 清理 is_demo=1 的演示短链 ---------------- */
const demoBusy = ref(false)

async function handleSeedDemo() {
  demoBusy.value = true
  try {
    const res = await seedDemoData()
    if (res.created > 0) ElMessage.success(`已生成 ${res.created} 条示例短链，可在短链管理中查看`)
    else ElMessage.info(`当前工作区已有 ${res.existing} 条示例短链`)
    reload()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '生成示例数据失败')
  } finally {
    demoBusy.value = false
  }
}

async function handleCleanupDemo() {
  demoBusy.value = true
  try {
    const res = await cleanupDemoData()
    ElMessage.success(res.deleted > 0 ? `已清理 ${res.deleted} 条示例短链` : '当前工作区没有示例数据')
    reload()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '清理示例数据失败')
  } finally {
    demoBusy.value = false
  }
}

function handleOnboardingCommand(command: string) {
  if (command === 'seed') void handleSeedDemo()
  else if (command === 'cleanup') void handleCleanupDemo()
}

function goOnboardingStep(to: string) {
  if (to) {
    router.push(to)
    return
  }
  ElMessage.info('在右上角账号菜单中打开「两步验证」即可绑定动态口令')
}

onMounted(() => {
  reload()
  try {
    onboardingVisible.value = localStorage.getItem(ONBOARDING_KEY) !== '1'
  } catch {
    onboardingVisible.value = true
  }
})
</script>

<template>
  <div class="app-page dash-page">
    <!-- v1.30 首屏：定位 + 快捷入口 -->
    <section class="dash-hero" data-testid="dash-hero">
      <div class="dash-hero__copy">
        <p class="dash-hero__eyebrow"><span class="dash-hero__dot" aria-hidden="true"></span>链接运营工作台</p>
        <h1 class="app-page__title dash-hero__title">让每条链接，都成为可追踪的增长入口</h1>
        <p class="dash-hero__sub">
          面向国内团队的自托管链接管理与归因平台：创建短链、配置分流规则、查看点击与转化，都在这一屏完成。
        </p>
        <div class="dash-hero__actions">
          <el-button type="primary" :icon="Plus" data-testid="dash-new-link" @click="router.push('/short-urls?new=1')"
            >新建短链</el-button
          >
          <el-button :icon="TrendCharts" data-testid="dash-go-stats" @click="router.push('/stats')">查看数据</el-button>
        </div>
      </div>
      <div class="dash-hero__art" aria-hidden="true">
        <span class="dash-hero__ring"></span>
        <span class="dash-hero__pill dash-hero__pill--one">/promo/2026</span>
        <span class="dash-hero__pill dash-hero__pill--two">条件分流 · 加权 A/B</span>
        <span class="dash-hero__pill dash-hero__pill--three">+128 clicks</span>
      </div>
    </section>

    <!-- 新装引导（v1.19，v1.30 视觉刷新）：首次使用展示初始化清单，可一键不再提示 -->
    <section
      v-if="onboardingVisible && !authStore.isDemoReadonly"
      class="onboarding-card app-card"
      data-testid="onboarding-card"
    >
      <header class="onboarding-head">
        <div>
          <h3 class="chart-card__title">快速上手</h3>
          <p class="chart-card__sub">按 3 步完成初始化；示例数据可在「更多」中生成或清理</p>
        </div>
        <div class="onboarding-head__actions">
          <el-dropdown trigger="click" @command="handleOnboardingCommand">
            <el-button link type="primary" data-testid="onboarding-more">
              更多<el-icon class="el-icon--right"><ArrowDown /></el-icon>
            </el-button>
            <template #dropdown>
              <el-dropdown-menu>
                <el-dropdown-item command="seed" :icon="Plus" :disabled="demoBusy" data-testid="demo-seed"
                  >生成示例数据</el-dropdown-item
                >
                <el-dropdown-item command="cleanup" :disabled="demoBusy" data-testid="demo-cleanup"
                  >清理示例数据</el-dropdown-item
                >
              </el-dropdown-menu>
            </template>
          </el-dropdown>
          <el-button link type="primary" data-testid="onboarding-dismiss" @click="dismissOnboarding"
            >不再提示</el-button
          >
        </div>
      </header>
      <div class="onboarding-steps">
        <button
          v-for="(step, i) in onboardingSteps"
          :key="step.key"
          type="button"
          class="onboarding-step"
          @click="goOnboardingStep(step.to)"
        >
          <span class="onboarding-num">{{ i + 1 }}</span>
          <span class="onboarding-body">
            <strong>{{ step.title }}</strong>
            <span>{{ step.desc }}</span>
          </span>
          <span class="onboarding-action">{{ step.action }} →</span>
        </button>
      </div>
    </section>

    <!-- 指标卡 -->
    <div class="stats-grid">
      <div v-for="card in statCards" :key="card.key" class="stat" :class="`stat--${card.tone}`">
        <div class="stat__icon">
          <el-icon :size="22"><component :is="card.icon" /></el-icon>
        </div>
        <div class="stat__body">
          <span class="stat__label">{{ card.label }}</span>
          <span class="stat__value mono">
            <template v-if="loading">··</template>
            <template v-else>
              {{ display[card.key].toLocaleString() }}<i v-if="card.suffix">{{ card.suffix }}</i>
            </template>
          </span>
        </div>
      </div>
    </div>

    <div class="dash-grid">
      <!-- 待办工作台 -->
      <section class="todo-card app-card">
        <header class="chart-card__head">
          <div>
            <h3 class="chart-card__title">{{ t('待办工作台') }}</h3>
            <p class="chart-card__sub">{{ t('需要关注和处理的异常与待办') }}</p>
          </div>
          <span class="todo-total" :class="{ 'todo-total--clear': (todo?.total ?? 0) === 0 }">
            {{ (todo?.total ?? 0) === 0 ? t('全部正常') : t('{n} 项待处理', { n: todo?.total ?? 0 }) }}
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
              <b>{{ todoText(item.key, item.label) }}</b>
              <small>
                <template v-if="item.count > 0"
                  ><span class="mono">{{ item.count }}</span> {{ todoText(item.key, item.description) }}</template
                >
                <template v-else>{{ t('暂无待处理事项') }}</template>
              </small>
            </span>
            <el-icon class="todo-arrow"><ArrowRight /></el-icon>
          </button>
          <el-empty v-if="!todoLoading && !todo" :description="t('待办数据加载失败')" :image-size="60" />
        </div>
      </section>

      <!-- 趋势图 -->
      <section class="chart-card app-card">
        <header class="chart-card__head">
          <div>
            <h3 class="chart-card__title">{{ t('近 7 日点击趋势') }}</h3>
            <p class="chart-card__sub">{{ t('最近 7 天每日点击量') }}</p>
          </div>
          <span class="chart-card__legend"> <i></i>{{ t('点击量') }} </span>
        </header>
        <div v-loading="chartLoading" class="chart-card__body">
          <VChart v-if="Object.keys(chartOption).length" :option="chartOption" autoresize class="chart" />
          <el-empty v-else-if="!chartLoading" :description="t('暂无趋势数据')" />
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
  transition:
    transform 0.2s ease,
    box-shadow 0.2s ease;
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

.stat--petrol {
  --tone: var(--dwz-petrol);
}
.stat--amber {
  --tone: var(--dwz-amber);
}
.stat--green {
  --tone: var(--dwz-good);
}
.stat--steel {
  --tone: #3d6b9e;
}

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
  font-size: 12px;
  font-weight: 500;
  color: var(--dwz-text-dim);
}

.stat__value {
  font-size: 28px;
  font-weight: 700;
  letter-spacing: -0.03em;
  color: var(--dwz-ink);
  font-variant-numeric: tabular-nums;
}

.stat__value i {
  font-style: normal;
  font-size: 15px;
  color: var(--dwz-text-dim);
  margin-left: 1px;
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
  width: 14px;
  height: 4px;
  border-radius: 2px;
  background: var(--dwz-petrol);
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
.todo-total--clear {
  background: color-mix(in srgb, var(--dwz-good) 12%, transparent);
  color: var(--dwz-good);
}
.todo-list {
  display: grid;
  gap: 0;
  min-height: 120px;
}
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
.todo-item:last-child {
  border-bottom: 0;
}
.todo-item:hover {
  background: var(--dwz-surface-2);
}
.todo-dot {
  width: 8px;
  height: 8px;
  border-radius: 50%;
  flex: none;
  background: var(--dwz-text-dim);
}
.todo-item--warn .todo-dot {
  background: var(--dwz-warn);
}
.todo-item--bad .todo-dot {
  background: var(--dwz-bad);
}
.todo-item--ok .todo-dot {
  background: var(--dwz-good);
}
.todo-body {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.todo-body b {
  font-size: 12.5px;
  font-weight: 650;
  color: var(--dwz-ink);
}
.todo-body small {
  font-size: 11.5px;
  color: var(--dwz-text-dim);
}
.todo-arrow {
  color: var(--dwz-text-dim);
  font-size: 13px;
  flex: none;
}
.todo-item--ok .todo-arrow {
  opacity: 0.45;
}
@media (max-width: 1100px) {
  .dash-grid {
    grid-template-columns: 1fr;
  }
}

.onboarding-card {
  padding: 16px 20px;
  margin-bottom: 16px;
}

.onboarding-head {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 8px;
}

.onboarding-head__actions {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 12px;
}

.onboarding-steps {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 10px;
  margin-top: 12px;
}

.onboarding-step {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 10px 12px;
  border: 1px solid var(--dwz-line, #e2e8f0);
  border-radius: 10px;
  background: var(--el-bg-color, #fff);
  text-align: left;
  cursor: pointer;
  transition:
    border-color 0.15s ease,
    box-shadow 0.15s ease;
  font: inherit;
  color: inherit;
}

.onboarding-step:hover {
  border-color: var(--dwz-petrol, #155ef0);
  box-shadow: 0 4px 12px rgba(21, 94, 239, 0.12);
}

.onboarding-num {
  flex: 0 0 22px;
  width: 22px;
  height: 22px;
  display: grid;
  place-items: center;
  border-radius: 50%;
  background: var(--dwz-petrol, #155ef0);
  color: #fff;
  font-size: 12px;
  font-weight: 700;
}

.onboarding-body {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
  flex: 1;
}

.onboarding-body strong {
  font-size: 13px;
}

.onboarding-body span {
  font-size: 12px;
  line-height: 1.55;
  color: var(--dwz-text-dim, #64748b);
}

.onboarding-action {
  font-size: 12px;
  color: var(--dwz-petrol, #155ef0);
  white-space: nowrap;
  align-self: center;
}

.onboarding-demo {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  flex-wrap: wrap;
  margin-top: 12px;
  padding-top: 12px;
  border-top: 1px dashed var(--dwz-line, #e5e7eb);
}

.onboarding-demo__hint {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.onboarding-demo__actions {
  display: flex;
  gap: 8px;
}

/* ---------------- v1.30 视觉刷新：首屏与引导 ---------------- */
.dash-hero {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 24px;
  margin-bottom: 16px;
  padding: 24px 26px;
  overflow: hidden;
  border: 1px solid var(--dwz-line);
  border-radius: 18px;
  background:
    radial-gradient(circle at 100% 0%, rgba(21, 94, 239, 0.1), transparent 46%),
    linear-gradient(135deg, var(--dwz-surface) 0%, var(--dwz-surface-2) 100%);
  box-shadow: 0 10px 30px rgba(16, 24, 40, 0.05);
}

.dash-hero__copy {
  min-width: 0;
  flex: 1;
}

.dash-hero__eyebrow {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  margin: 0;
  color: var(--dwz-petrol-strong);
  font-size: 12px;
  font-weight: 700;
  letter-spacing: 0.04em;
}

.dash-hero__dot {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--dwz-petrol);
}

.dash-hero__title {
  margin: 8px 0;
  font-size: clamp(22px, 2.3vw, 29px);
  font-weight: 800;
  letter-spacing: -0.025em;
  color: var(--dwz-ink);
}

.dash-hero__sub {
  max-width: 640px;
  margin: 0;
  color: var(--dwz-text-dim-strong);
  font-size: 13.5px;
  line-height: 1.7;
}

.dash-hero__actions {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin-top: 16px;
}

.dash-hero__art {
  position: relative;
  flex: none;
  width: 230px;
  height: 134px;
}

.dash-hero__ring {
  position: absolute;
  top: 16px;
  left: 6px;
  width: 96px;
  height: 96px;
  border-radius: 50%;
  background: radial-gradient(circle at 35% 35%, rgba(21, 94, 239, 0.16), transparent 72%);
}

.dash-hero__pill {
  position: absolute;
  display: inline-flex;
  align-items: center;
  padding: 8px 13px;
  border: 1px solid var(--dwz-line);
  border-radius: 999px;
  background: var(--dwz-surface);
  box-shadow: 0 8px 22px rgba(16, 24, 40, 0.08);
  color: var(--dwz-ink);
  font-family: var(--dwz-font-mono);
  font-size: 11.5px;
  font-weight: 600;
  white-space: nowrap;
}

.dash-hero__pill::before {
  content: '';
  width: 6px;
  height: 6px;
  margin-right: 7px;
  border-radius: 50%;
  background: var(--dwz-petrol);
}

.dash-hero__pill--one {
  top: 4px;
  right: 10px;
}

.dash-hero__pill--two {
  top: 52px;
  right: 44px;
}

.dash-hero__pill--two::before {
  background: var(--dwz-amber);
}

.dash-hero__pill--three {
  right: 4px;
  bottom: 4px;
}

.dash-hero__pill--three::before {
  background: var(--dwz-good);
}

.onboarding-steps {
  grid-template-columns: repeat(auto-fit, minmax(260px, 1fr));
}

.onboarding-card {
  padding: 18px 22px;
  border-radius: 16px;
}

.onboarding-step {
  border-radius: 12px;
  background: var(--dwz-surface-2);
  padding: 11px 12px;
}

.onboarding-num {
  border-radius: 9px;
}

.onboarding-demo {
  margin-top: 14px;
  padding: 12px 14px;
  border: 1px solid var(--dwz-line);
  border-radius: 12px;
  background: var(--dwz-surface-2);
}

.stats-grid {
  gap: 14px;
  margin-bottom: 16px;
}

.stat {
  border-radius: 16px;
}

.stat__value {
  font-size: 30px;
}

.chart-card,
.todo-card {
  border-radius: 16px;
}

.chart-card__sub {
  font-size: 12px;
  letter-spacing: normal;
}

@media (max-width: 960px) {
  .dash-hero__art {
    display: none;
  }
}

@media (max-width: 600px) {
  .dash-hero {
    padding: 18px 16px;
    border-radius: 14px;
  }
}

:global(html.dark) .dash-hero {
  box-shadow: none;
}
</style>
