<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { Search, Refresh, RefreshLeft } from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { listWebhookJobs, retryWebhookJob, WEBHOOK_EVENTS, type WebhookJob } from '@/api/webhooks'
import TableSkeleton from '@/components/TableSkeleton.vue'

const loading = ref(false)
const refreshing = ref(false)
const initialized = ref(false)
const retrying = ref<number | null>(null)
const rows = ref<WebhookJob[]>([])
const total = ref(0)

const query = reactive({
  page: 1,
  per_page: 20,
  event: '',
  status: ''
})

const skeletonRows = computed(() => Math.min(query.per_page || 20, 20))
const skeletonWidths = ['70px', '150px', '150px', '90px', '90px', '100px', '220px', '90px']
const showSkeleton = computed(() => loading.value && !initialized.value)
const isBusy = computed(() => loading.value || refreshing.value)

const STATUS_LABELS: Record<string, string> = {
  pending: '待投递',
  processing: '投递中',
  success: '已送达',
  failed: '重试耗尽'
}
const STATUS_TAG: Record<string, 'info' | 'warning' | 'success' | 'danger'> = {
  pending: 'info',
  processing: 'warning',
  success: 'success',
  failed: 'danger'
}

function statusLabel(s: string): string {
  return STATUS_LABELS[s] ?? s
}

function eventLabel(v: string): string {
  return WEBHOOK_EVENTS.find((e) => e.value === v)?.label ?? v
}

async function loadData(silent = initialized.value) {
  if (silent) refreshing.value = true
  else loading.value = true
  try {
    const res = await listWebhookJobs({
      page: query.page,
      per_page: query.per_page,
      event: query.event || undefined,
      status: query.status || undefined
    })
    rows.value = res?.list ?? []
    total.value = res?.total ?? 0
    initialized.value = true
  } catch (err) {
    if (!silent) {
      rows.value = []
      total.value = 0
    }
    ElMessage.error(err instanceof Error ? err.message : '加载投递队列失败')
  } finally {
    loading.value = false
    refreshing.value = false
  }
}

function handleSearch() {
  query.page = 1
  void loadData()
}

function handleReset() {
  query.event = ''
  query.status = ''
  handleSearch()
}

async function handleRetry(row: WebhookJob) {
  retrying.value = row.id
  try {
    await retryWebhookJob(row.id)
    ElMessage.success(`任务 #${row.id} 已重新加入队列`)
    await loadData()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '重试失败')
  } finally {
    retrying.value = null
  }
}

function prettyPayload(p: string): string {
  try {
    return JSON.stringify(JSON.parse(p), null, 2)
  } catch {
    return p
  }
}

onMounted(() => loadData(false))
</script>

<template>
  <section class="app-card">
    <div class="app-toolbar">
      <el-select v-model="query.event" placeholder="事件" clearable class="u-w-200" @change="handleSearch">
        <el-option v-for="e in WEBHOOK_EVENTS" :key="e.value" :label="e.label" :value="e.value" />
      </el-select>
      <el-select v-model="query.status" placeholder="队列状态" clearable class="u-w-140" @change="handleSearch">
        <el-option label="待投递" value="pending" />
        <el-option label="投递中" value="processing" />
        <el-option label="已送达" value="success" />
        <el-option label="重试耗尽" value="failed" />
      </el-select>
      <el-button type="primary" :icon="Search" @click="handleSearch">查询</el-button>
      <el-button :icon="Refresh" @click="handleReset">重置</el-button>
    </div>

    <div class="app-table-wrap dwz-silent" :class="{ 'is-loading': showSkeleton }">
      <TableSkeleton v-if="showSkeleton" :rows="skeletonRows" :widths="skeletonWidths" />
      <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
      <el-table v-show="!showSkeleton" :data="rows" row-key="id" stripe>
        <el-table-column type="expand">
          <template #default="{ row }">
            <div class="job-detail">
              <div class="job-detail__head">请求内容</div>
              <pre class="job-detail__json mono">{{ prettyPayload(row.payload) }}</pre>
              <div v-if="row.last_error" class="job-detail__head">最近错误</div>
              <pre v-if="row.last_error" class="job-detail__err mono">{{ row.last_error }}</pre>
            </div>
          </template>
        </el-table-column>
        <el-table-column label="任务" width="80">
          <template #default="{ row }"
            ><span class="mono">#{{ row.id }}</span></template
          >
        </el-table-column>
        <el-table-column label="创建时间" width="165">
          <template #default="{ row }">
            <span class="mono">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm:ss') }}</span>
          </template>
        </el-table-column>
        <el-table-column label="事件" width="150">
          <template #default="{ row }">
            <el-tag size="small" effect="plain" round>{{ eventLabel(row.event) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="Webhook" width="100">
          <template #default="{ row }"
            ><span class="mono">#{{ row.webhook_id }}</span></template
          >
        </el-table-column>
        <el-table-column label="状态" width="110">
          <template #default="{ row }">
            <el-tag :type="STATUS_TAG[row.status] ?? 'info'" size="small" round>{{ statusLabel(row.status) }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="尝试" width="90">
          <template #default="{ row }">
            <span class="mono">{{ row.attempts }}/{{ row.max_attempts }}</span>
          </template>
        </el-table-column>
        <el-table-column label="最近结果" min-width="200">
          <template #default="{ row }">
            <span v-if="row.last_error" class="job-err">{{ row.last_error }}</span>
            <span v-else-if="row.last_http_status" class="mono">HTTP {{ row.last_http_status }}</span>
            <span v-else class="job-muted">
              {{
                row.status === 'pending' && row.next_attempt_at
                  ? `下次重试 ${dayjs(row.next_attempt_at).format('HH:mm:ss')}`
                  : '—'
              }}
            </span>
          </template>
        </el-table-column>
        <el-table-column label="操作" width="100" align="center" fixed="right">
          <template #default="{ row }">
            <el-button
              v-if="row.status === 'failed'"
              size="small"
              type="primary"
              plain
              :icon="RefreshLeft"
              :loading="retrying === row.id"
              :data-testid="`job-retry-${row.id}`"
              @click="handleRetry(row as WebhookJob)"
              >重试</el-button
            >
            <span v-else class="job-muted">—</span>
          </template>
        </el-table-column>
        <template #empty>
          <el-empty description="投递队列为空：新事件会先落库，再由后台 worker 异步投递" />
        </template>
      </el-table>
    </div>

    <div class="app-pager">
      <el-pagination
        :current-page="query.page"
        :page-size="query.per_page"
        :total="total"
        layout="total, prev, pager, next"
        :disabled="isBusy"
        background
        @current-change="
          (p: number) => {
            query.page = p
            loadData()
          }
        "
      />
    </div>
  </section>
</template>

<style scoped>
.job-detail {
  padding: 4px 12px 8px;
}

.job-detail__head {
  font-size: 12px;
  font-weight: 650;
  color: var(--dwz-text-dim);
  margin: 6px 0 4px;
}

.job-detail__json,
.job-detail__err {
  margin: 0;
  padding: 10px 12px;
  border-radius: 8px;
  background: var(--dwz-surface-2);
  font-size: 12px;
  line-height: 1.55;
  white-space: pre-wrap;
  word-break: break-all;
  max-height: 240px;
  overflow: auto;
}

.job-detail__err {
  color: var(--el-color-danger);
}

.job-err {
  font-size: 12px;
  color: var(--el-color-danger);
  overflow-wrap: anywhere;
}

.job-muted {
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.u-w-140 {
  width: 140px;
}
.u-w-200 {
  width: 200px;
}
</style>
