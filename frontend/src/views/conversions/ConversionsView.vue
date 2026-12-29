<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import dayjs from 'dayjs'
import { Refresh, Search, Aim, TrendCharts, Coin } from '@element-plus/icons-vue'
import { t } from '@/i18n'
import { copyText } from '@/utils/clipboard'
import { hasPermission } from '@/utils/permission'
import SectionTabs from '@/components/SectionTabs.vue'
import {
  listConversions,
  getConversionSummary,
  type ConversionEvent,
  type ConversionSummaryResult
} from '@/api/conversions'

const loading = ref(false)
const analysisTabs = computed(() => {
  if (!hasPermission('stats.read')) return []
  return [
    { label: t('点击分析'), to: '/stats' },
    { label: t('转化分析'), to: '/conversions' }
  ]
})
const rows = ref<ConversionEvent[]>([])
const total = ref(0)
const page = ref(1)
const perPage = ref(20)
const summary = ref<ConversionSummaryResult>({
  total_events: 0,
  total_value: 0,
  by_event: [],
  by_link: []
})
const dateRange = ref<[string, string] | null>(null)

const query = reactive({
  event: '',
  uid: '',
  keyword: ''
})

const dateParams = computed(() => {
  if (!dateRange.value || dateRange.value.length !== 2) return {}
  return { date_from: dateRange.value[0], date_to: dateRange.value[1] }
})

function formatValue(v: number): string {
  const n = Number(v || 0)
  return n.toLocaleString(undefined, { minimumFractionDigits: 0, maximumFractionDigits: 2 })
}

async function loadSummary() {
  try {
    const res = await getConversionSummary(dateParams.value)
    if (res) {
      summary.value = {
        total_events: res.total_events ?? 0,
        total_value: res.total_value ?? 0,
        by_event: Array.isArray(res.by_event) ? res.by_event : [],
        by_link: Array.isArray(res.by_link) ? res.by_link : []
      }
    }
  } catch {
    /* 汇总失败不阻塞列表展示 */
  }
}

async function loadList() {
  loading.value = true
  try {
    const res = await listConversions({
      event: query.event.trim() || undefined,
      uid: query.uid.trim() || undefined,
      keyword: query.keyword.trim() || undefined,
      ...dateParams.value,
      page: page.value,
      per_page: perPage.value
    })
    rows.value = Array.isArray(res?.list) ? res.list : []
    total.value = res?.total ?? 0
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : t('加载转化事件失败'))
  } finally {
    loading.value = false
  }
}

async function reload(resetPage = true) {
  if (resetPage) page.value = 1
  await Promise.all([loadSummary(), loadList()])
}

function resetFilters() {
  query.event = ''
  query.uid = ''
  query.keyword = ''
  dateRange.value = null
  void reload(true)
}

function handlePage(p: number) {
  page.value = p
  void loadList()
}

function handleSize(size: number) {
  perPage.value = size
  page.value = 1
  void loadList()
}

function metadataText(raw: string): string {
  const s = (raw || '').trim()
  if (!s) return '—'
  return s.length > 120 ? s.slice(0, 120) + '…' : s
}

const snippetBase = computed(() => window.location.origin)
// Split the closing tag so the Vue SFC parser does not treat it as the end of
// this <script setup> block, and ESLint does not flag an unnecessary escape.
const CLOSE_SCRIPT_TAG = '<' + '/script>'
const snippetCode = computed(
  () =>
    `<script src="${snippetBase.value}/conv.js">${CLOSE_SCRIPT_TAG}\n<script>\n  dwzTrack('signup', { value: 99, currency: 'CNY', metadata: { plan: 'pro' } });\n${CLOSE_SCRIPT_TAG}`
)

async function copySnippet() {
  try {
    await copyText(snippetCode.value)
    ElMessage.success(t('已复制接入代码'))
  } catch {
    ElMessage.error(t('复制失败，请手动复制'))
  }
}

onMounted(() => {
  void reload(true)
})
</script>

<template>
  <div class="app-page conversions-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">{{ t('数据分析') }}</h1>
        <p class="app-page__desc">
          {{
            t(
              '为短链开启「转化追踪」后，跳转目标会附带 dwz_cid；落地页引入 /conv.js 并调用 dwzTrack() 即可把注册、付费等目标事件归因回对应短链。'
            )
          }}
        </p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" :loading="loading" data-testid="conv-refresh" @click="reload(false)">
          {{ t('刷新') }}
        </el-button>
      </div>
    </div>

    <SectionTabs :items="analysisTabs" aria-label="数据分析分区" />

    <div class="conv-metrics">
      <section class="app-card conv-metric" data-testid="conv-total-events">
        <span class="conv-metric__icon" aria-hidden="true"
          ><el-icon :size="20"><Aim /></el-icon
        ></span>
        <div>
          <span class="conv-metric__label">{{ t('转化事件总数') }}</span>
          <strong class="conv-metric__value">{{ formatValue(summary.total_events) }}</strong>
        </div>
      </section>
      <section class="app-card conv-metric" data-testid="conv-total-value">
        <span class="conv-metric__icon" aria-hidden="true"
          ><el-icon :size="20"><Coin /></el-icon
        ></span>
        <div>
          <span class="conv-metric__label">{{ t('转化价值合计') }}</span>
          <strong class="conv-metric__value">{{ formatValue(summary.total_value) }}</strong>
        </div>
      </section>
      <section class="app-card conv-metric" data-testid="conv-total-events-count">
        <span class="conv-metric__icon" aria-hidden="true"
          ><el-icon :size="20"><TrendCharts /></el-icon
        ></span>
        <div>
          <span class="conv-metric__label">{{ t('归因短链数') }}</span>
          <strong class="conv-metric__value">{{ summary.by_link.length }}</strong>
        </div>
      </section>
    </div>

    <section class="app-card conv-filter-card">
      <div class="conv-filters">
        <el-input
          v-model="query.event"
          :placeholder="t('事件名，如 signup')"
          clearable
          data-testid="conv-filter-event"
          @keyup.enter="reload(true)"
        />
        <el-input
          v-model="query.uid"
          :placeholder="t('短码，如 abc123')"
          clearable
          data-testid="conv-filter-uid"
          @keyup.enter="reload(true)"
        />
        <el-input
          v-model="query.keyword"
          :placeholder="t('关键词（短码 / 事件 / 页面地址）')"
          clearable
          data-testid="conv-filter-keyword"
          @keyup.enter="reload(true)"
        />
        <el-date-picker
          v-model="dateRange"
          type="daterange"
          value-format="YYYY-MM-DD"
          :start-placeholder="t('开始日期')"
          :end-placeholder="t('结束日期')"
          class="conv-date"
          @change="reload(true)"
        />
        <el-button type="primary" :icon="Search" data-testid="conv-search" @click="reload(true)">
          {{ t('查询') }}
        </el-button>
        <el-button @click="resetFilters">{{ t('重置') }}</el-button>
      </div>
    </section>

    <div class="conv-split">
      <section class="app-card conv-summary-card">
        <header class="conv-card-head">
          <h2 class="conv-card-title">{{ t('按事件汇总') }}</h2>
        </header>
        <el-table
          :data="summary.by_event"
          size="small"
          data-testid="conv-event-summary"
          :empty-text="t('暂无转化数据')"
        >
          <el-table-column prop="event_name" :label="t('事件名')" min-width="120" />
          <el-table-column prop="count" :label="t('次数')" width="86" />
          <el-table-column :label="t('价值合计')" width="120">
            <template #default="{ row }">{{ formatValue(row.total_value) }}</template>
          </el-table-column>
        </el-table>
      </section>
      <section class="app-card conv-summary-card">
        <header class="conv-card-head">
          <h2 class="conv-card-title">{{ t('按短链汇总') }}</h2>
        </header>
        <el-table :data="summary.by_link" size="small" data-testid="conv-link-summary" :empty-text="t('暂无转化数据')">
          <el-table-column prop="uid" :label="t('短码')" min-width="110" />
          <el-table-column prop="count" :label="t('次数')" width="86" />
          <el-table-column :label="t('价值合计')" width="120">
            <template #default="{ row }">{{ formatValue(row.total_value) }}</template>
          </el-table-column>
        </el-table>
      </section>
    </div>

    <section class="app-card conv-list-card">
      <header class="conv-card-head">
        <h2 class="conv-card-title">{{ t('转化事件明细') }}</h2>
        <span class="conv-total">{{ t('共 {n} 条', { n: total }) }}</span>
      </header>
      <el-table v-loading="loading" :data="rows" data-testid="conv-event-table" :empty-text="t('暂无转化事件')">
        <el-table-column :label="t('时间')" width="164">
          <template #default="{ row }">{{
            row.created_at ? dayjs(row.created_at).format('YYYY-MM-DD HH:mm:ss') : '—'
          }}</template>
        </el-table-column>
        <el-table-column prop="event_name" :label="t('事件名')" width="120" />
        <el-table-column prop="uid" :label="t('短码')" width="104" />
        <el-table-column :label="t('价值')" width="110">
          <template #default="{ row }">
            {{ formatValue(row.value) }}<span v-if="row.currency" class="conv-currency"> {{ row.currency }}</span>
          </template>
        </el-table-column>
        <el-table-column :label="t('点击标识')" width="118">
          <template #default="{ row }">
            <code class="mono conv-cid">{{ (row.click_id || '').slice(0, 10) }}…</code>
          </template>
        </el-table-column>
        <el-table-column :label="t('页面地址')" min-width="190" show-overflow-tooltip>
          <template #default="{ row }">{{ row.url || '—' }}</template>
        </el-table-column>
        <el-table-column :label="t('附加数据')" min-width="170" show-overflow-tooltip>
          <template #default="{ row }">{{ metadataText(row.metadata) }}</template>
        </el-table-column>
      </el-table>
      <div v-if="total > perPage" class="conv-pager">
        <el-pagination
          :current-page="page"
          :page-size="perPage"
          :total="total"
          :page-sizes="[20, 50, 100]"
          layout="total, sizes, prev, pager, next"
          @current-change="handlePage"
          @size-change="handleSize"
        />
      </div>
    </section>

    <section class="app-card conv-guide-card" data-testid="conv-guide">
      <header class="conv-card-head">
        <h2 class="conv-card-title">{{ t('落地页接入') }}</h2>
        <el-button size="small" data-testid="conv-copy-snippet" @click="copySnippet">{{ t('复制代码') }}</el-button>
      </header>
      <ol class="conv-steps">
        <li>{{ t('在短链编辑弹窗开启「转化追踪」，重新保存后生效；') }}</li>
        <li>{{ t('在落地页引入下方脚本，脚本会自动读取地址栏中的 dwz_cid 点击标识；') }}</li>
        <li>{{ t('在注册 / 下单成功等目标动作处调用 dwzTrack(事件名, { value, currency, metadata })。') }}</li>
      </ol>
      <pre class="conv-code mono">{{ snippetCode }}</pre>
      <p class="conv-note">
        {{
          t(
            '说明：dwzTrack 使用 sendBeacon/fetch 上报到 /public/api/v1/conversions，仅记录来自真实人类点击的事件；机器人访问不会生成点击标识。'
          )
        }}
      </p>
    </section>
  </div>
</template>

<style scoped>
.conv-metrics {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 14px;
}

.conv-metric {
  display: flex;
  align-items: center;
  gap: 14px;
  padding: 18px 20px;
}

.conv-metric__icon {
  width: 40px;
  height: 40px;
  border-radius: 10px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background: var(--el-color-primary-light-9, #ecf5ff);
  color: var(--el-color-primary, #409eff);
  flex: 0 0 40px;
}

.conv-metric__label {
  display: block;
  font-size: 12px;
  color: var(--dwz-text-dim, #6b7280);
}

.conv-metric__value {
  display: block;
  margin-top: 2px;
  font-size: 24px;
  line-height: 1.2;
  font-weight: 700;
}

.conv-filter-card {
  padding: 14px 16px;
}

.conv-filters {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr)) minmax(240px, 1.2fr) auto auto;
  gap: 10px;
  align-items: center;
}

.conv-date {
  width: 100%;
}

.conv-split {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 14px;
}

.conv-summary-card,
.conv-list-card,
.conv-guide-card {
  padding: 16px 18px;
}

.conv-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 10px;
}

.conv-card-title {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}

.conv-total {
  font-size: 12px;
  color: var(--dwz-text-dim, #6b7280);
}

.conv-currency {
  font-size: 11px;
  color: var(--dwz-text-dim, #6b7280);
}

.conv-cid {
  font-size: 11.5px;
  color: var(--dwz-text-dim, #6b7280);
}

.conv-pager {
  display: flex;
  justify-content: flex-end;
  margin-top: 12px;
}

.conv-steps {
  margin: 0 0 10px;
  padding-left: 18px;
  font-size: 13px;
  line-height: 1.9;
  color: var(--dwz-text-dim, #4b5563);
}

.conv-code {
  margin: 0;
  padding: 12px 14px;
  border-radius: 8px;
  background: var(--el-fill-color-light, #f5f7fa);
  font-size: 12.5px;
  line-height: 1.7;
  overflow-x: auto;
  white-space: pre-wrap;
  word-break: break-all;
}

.conv-note {
  margin: 10px 0 0;
  font-size: 12px;
  line-height: 1.7;
  color: var(--dwz-text-dim, #6b7280);
}

@media (max-width: 1100px) {
  .conv-filters {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 760px) {
  .conv-metrics,
  .conv-split {
    grid-template-columns: 1fr;
  }
  .conv-filters {
    grid-template-columns: 1fr;
  }
}
</style>
