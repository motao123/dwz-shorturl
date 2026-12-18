<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import dayjs from 'dayjs'
import { ElMessage } from 'element-plus/es/components/message/index'
import { confirmDanger } from '@/utils/confirm'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import { Refresh, Check, Operation, Clock } from '@element-plus/icons-vue'
import { getAllConfigs, batchUpdateConfigs, getConfigHistory, rollbackConfig, type ConfigItem, type ConfigHistoryItem } from '@/api/configs'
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
/** 编辑缓冲：config_key -> 字符串值 */
const edits = ref<Record<string, string>>({})
/** 记录已被修改的 key */
const dirtyKeys = ref<Set<string>>(new Set())

const GROUP_LABELS: Record<string, string> = {
  site: '站点信息',
  seo: 'SEO 与分享',
  shorturl: '短链规则',
  batch: '批量生成',
  member: '会员策略',
  stats: '统计页面',
  url: '短链规则',
  security: '安全策略',
  rate: '限流策略',
  cache: '缓存配置',
  notify: '通知配置',
  storage: '存储配置',
  other: '其他'
}

/** 长文本配置项：用多行输入避免 SEO 描述/关键词在单行里截断 */
const LONG_TEXT_KEYS = new Set([
  'seo.description',
  'seo.keywords',
  'seo.og_description',
  'site.copyright'
])

/** 取值有限的配置项渲染为下拉框（值 -> 展示文案） */
const ENUM_OPTIONS: Record<string, { value: string; label: string }[]> = {
  'shorturl.default_expire_days': [
    { value: '0', label: '永久有效' },
    { value: '1', label: '1 天' },
    { value: '7', label: '7 天' },
    { value: '30', label: '30 天' },
    { value: '365', label: '1 年' }
  ]
}

/** 运维操作：手动触发后端 cron 任务（与「系统监控」页同一套任务） */
const OPS_TASKS: { name: string; label: string; hint: string; danger?: boolean }[] = [
  { name: 'mark_expired', label: '标记过期短链', hint: '扫描到期链接并置为过期状态' },
  { name: 'reconcile_dual_write', label: '双写对账', hint: '合并 PHP 前台与后台的短链数据' },
  { name: 'reconcile_clicks', label: '点击数校准', hint: '双向校准两表的点击计数' },
  { name: 'cleanup_click_logs', label: '清理过期点击日志', hint: '删除超出保留期的点击明细', danger: true },
  { name: 'remind_expiring', label: '发送到期提醒', hint: '给临期链接的属主发送提醒（需邮件服务）' },
  { name: 'ensure_partitions', label: '补齐日志分区', hint: '创建缺失的 click_logs 月度分区（幂等）' },
  { name: 'scan_violations_deep', label: '违规深度扫描', hint: '抓取短链目标页正文，关键词命中写入违规审核队列（不自动封禁）' },
  { name: 'cleanup_audit_logs', label: '清理过期审计日志', hint: '按 analytics.audit_log_retention_days 删除过期审计记录', danger: true }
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

const groups = computed<ConfigGroup[]>(() => {
  const map = new Map<string, ConfigItem[]>()
  for (const c of configs.value) {
    const prefix = c.config_key.includes('.')
      ? c.config_key.split('.')[0]
      : c.config_key.includes('_')
        ? c.config_key.split('_')[0]
        : 'other'
    const arr = map.get(prefix) ?? []
    arr.push(c)
    map.set(prefix, arr)
  }
  const known = Object.keys(GROUP_LABELS).filter((k) => k !== 'other')
  const sortedKeys = [...map.keys()].sort((a, b) => {
    const ia = known.indexOf(a)
    const ib = known.indexOf(b)
    return (ia === -1 ? 99 : ia) - (ib === -1 ? 99 : ib)
  })
  return sortedKeys.map((k) => ({
    key: k,
    label: GROUP_LABELS[k] ?? k.toUpperCase(),
    items: map.get(k)!
  }))
})

const dirtyCount = computed(() => dirtyKeys.value.size)

async function loadConfigs() {
  loading.value = true
  try {
    const res = await getAllConfigs()
    configs.value = Array.isArray(res) ? res : ((res as unknown as { list: ConfigItem[] })?.list ?? [])
    const buf: Record<string, string> = {}
    for (const c of configs.value) buf[c.config_key] = c.config_value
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
  const origin = configs.value.find((c) => c.config_key === key)?.config_value
  const next = new Set(dirtyKeys.value)
  if (origin !== value) next.add(key)
  else next.delete(key)
  dirtyKeys.value = next
}

function isDirty(key: string): boolean {
  return dirtyKeys.value.has(key)
}

function validateValue(item: ConfigItem, value: string): string | null {
  if (item.value_type === 'int' && value !== '' && !/^-?\d+$/.test(value)) {
    return `「${item.config_key}」需要整数值`
  }
  if (item.value_type === 'bool' && !['true', 'false', '0', '1'].includes(value)) {
    return `「${item.config_key}」需要布尔值（true / false）`
  }
  if (item.value_type === 'json' && value.trim()) {
    try {
      JSON.parse(value)
    } catch {
      return `「${item.config_key}」不是合法 JSON`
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
    ElMessage.success(`已保存 ${items.length} 项配置`)
    loadConfigs()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '保存配置失败')
  } finally {
    saving.value = false
  }
}

function resetAll() {
  const buf: Record<string, string> = {}
  for (const c of configs.value) buf[c.config_key] = c.config_value
  edits.value = buf
  dirtyKeys.value = new Set()
  ElMessage.info('已还原未保存的修改')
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
      `确定将「${row.config_key}」回滚到 ${dayjs(row.created_at).format('YYYY-MM-DD HH:mm')} 修改前的值吗？回滚会立即生效并记录一条新的变更历史。`,
      '配置回滚确认',
      { confirmButtonText: '确认回滚' }
    )
  } catch {
    return
  }
  rollingBack.value = row.id
  try {
    await rollbackConfig(row.id)
    ElMessage.success(`「${row.config_key}」已回滚`)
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
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">
          系统配置
          <small>CONFIGS · 全局参数</small>
        </h1>
        <p class="app-page__desc">修改后点击「保存全部」生效，带 <span class="dirty-dot"></span> 标记的为未保存项</p>
      </div>
      <div class="head-actions">
        <el-button :icon="Refresh" aria-label="刷新（重新加载系统配置）" @click="loadConfigs">刷新</el-button>
        <el-button :disabled="!dirtyCount" aria-label="还原修改（放弃未保存的系统配置修改）" @click="resetAll">
          还原修改
        </el-button>
        <el-button
          type="primary"
          :icon="Check"
          :loading="saving"
          :disabled="!dirtyCount"
          aria-label="保存全部系统配置修改"
          @click="handleSave"
        >
          保存全部<span v-if="dirtyCount" class="mono">&nbsp;({{ dirtyCount }})</span>
        </el-button>
      </div>
    </div>

    <el-tabs class="config-tabs">
      <el-tab-pane label="参数配置">
        <!-- 首屏骨架：卡片占位与真实 .config-group 同尺寸，避免 CLS -->
        <div v-if="showSkeleton" class="config-groups">
          <CardSkeleton v-for="i in 3" :key="`sk-${i}`" class="config-group app-card" :lines="4" />
        </div>
        <div v-else class="config-groups">
          <el-empty v-if="!configs.length" description="暂无配置项" />

          <section v-for="group in groups" :key="group.key" class="config-group app-card">
            <header class="config-group__head">
              <h3 class="config-group__title">{{ group.label }}</h3>
              <span class="config-group__prefix mono">{{ group.key }}.*</span>
            </header>

            <div class="config-rows">
              <div
                v-for="item in group.items"
                :key="item.config_key"
                class="config-row"
                :class="{ 'config-row--dirty': isDirty(item.config_key) }"
              >
                <div class="config-row__meta">
                  <code class="config-row__key mono">{{ item.config_key }}</code>
                  <span class="config-row__type mono">{{ item.value_type }}</span>
                  <p class="config-row__desc">{{ item.description || '—' }}</p>
                </div>
                <div class="config-row__input">
                  <template v-if="ENUM_OPTIONS[item.config_key]">
                    <el-select
                      :model-value="edits[item.config_key]"
                      :aria-label="`${item.config_key} 的配置值`"
                      @change="(v: unknown) => { edits[item.config_key] = String(v); onEdit(item.config_key, String(v)) }"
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
                    <el-switch
                      :model-value="['true', '1'].includes(edits[item.config_key] ?? '')"
                      @change="(v: string | number | boolean) => { edits[item.config_key] = String(v); onEdit(item.config_key, String(v)) }"
                    />
                  </template>
                  <template v-else-if="item.value_type === 'json'">
                    <el-input
                      v-model="edits[item.config_key]"
                      type="textarea"
                      :rows="3"
                      class="mono"
                      placeholder="JSON"
                      :aria-label="`${item.config_key} 的 JSON 值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    />
                  </template>
                  <template v-else-if="LONG_TEXT_KEYS.has(item.config_key)">
                    <el-input
                      v-model="edits[item.config_key]"
                      type="textarea"
                      :rows="2"
                      resize="vertical"
                      :aria-label="`${item.config_key} 的配置值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    />
                  </template>
                  <template v-else>
                    <el-input
                      v-model="edits[item.config_key]"
                      :class="{ mono: item.value_type === 'int' }"
                      :aria-label="`${item.config_key} 的配置值`"
                      @input="(v: string) => onEdit(item.config_key, v)"
                    >
                      <template v-if="item.is_public === 1" #suffix>
                        <el-tag size="small" effect="plain" round>公开</el-tag>
                      </template>
                    </el-input>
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
              <strong>最近 50 条配置变更</strong>
              <p class="history-sub">记录每次保存中被修改的键、旧值与新值；敏感配置的值已掩码，回滚仍会恢复真实旧值。</p>
            </div>
            <el-button :icon="Clock" :loading="historyLoading" @click="loadHistory">刷新历史</el-button>
          </div>
          <el-table v-if="!isMobile" v-loading="historyLoading" :data="history" row-key="id" stripe>
            <el-table-column label="时间" width="170">
              <template #default="{ row }">
                <span class="mono">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm:ss') }}</span>
              </template>
            </el-table-column>
            <el-table-column label="配置项" min-width="200">
              <template #default="{ row }">
                <code class="mono history-key">{{ row.config_key }}</code>
              </template>
            </el-table-column>
            <el-table-column label="修改前" min-width="160">
              <template #default="{ row }">
                <span class="mono history-val">{{ row.old_value || '（空）' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="修改后" min-width="160">
              <template #default="{ row }">
                <span class="mono history-val">{{ row.new_value || '（空）' }}</span>
              </template>
            </el-table-column>
            <el-table-column label="操作" width="110" align="center">
              <template #default="{ row }">
                <el-button size="small" plain :loading="rollingBack === row.id" @click="handleRollback(row as ConfigHistoryItem)">回滚到此</el-button>
              </template>
            </el-table-column>
            <template #empty>
              <el-empty description="暂无配置变更记录" :image-size="70" />
            </template>
          </el-table>

          <!-- 移动端卡片（≤640px）：逐条配置变更 + 回滚操作 -->
          <div v-if="isMobile" v-loading="historyLoading" class="mobile-cards history-mobile" aria-label="配置变更记录卡片列表">
            <TableSkeleton v-if="historyLoading && !history.length" :rows="3" :widths="['100%']" />
            <template v-else>
              <div v-for="row in history" :key="row.id" class="mobile-card history-item">
                <div class="mobile-card__head">
                  <code class="mono history-key">{{ row.config_key }}</code>
                  <span class="spacer"></span>
                  <span class="mono history-time">{{ dayjs(row.created_at).format('YYYY-MM-DD HH:mm:ss') }}</span>
                </div>
                <div class="mobile-card__meta history-diff">
                  <div><span class="history-label">修改前</span><span class="mono history-val">{{ row.old_value || '（空）' }}</span></div>
                  <div><span class="history-label">修改后</span><span class="mono history-val">{{ row.new_value || '（空）' }}</span></div>
                </div>
                <div class="mobile-card__ops">
                  <el-button size="small" plain :loading="rollingBack === row.id" @click="handleRollback(row as ConfigHistoryItem)">回滚到此</el-button>
                </div>
              </div>
              <el-empty v-if="!historyLoading && !history.length" description="暂无配置变更记录" :image-size="70" />
            </template>
          </div>
        </div>
      </el-tab-pane>

      <el-tab-pane label="运维操作">
        <p class="ops-hint">
          以下操作与「系统监控」页的定时任务同源，点击后<strong>立即同步执行</strong>一次；
          带 <span class="ops-danger-tag">!</span> 的操作会删除历史数据，请确认后执行。
        </p>
        <div class="ops-grid">
          <div v-for="task in OPS_TASKS" :key="task.name" class="ops-card app-card" :class="{ 'ops-card--danger': task.danger }">
            <div class="ops-card__head">
              <el-icon class="ops-card__icon"><Operation /></el-icon>
              <strong>{{ task.label }}</strong>
              <code class="mono ops-card__name">{{ task.name }}</code>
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
}

.dirty-dot {
  display: inline-block;
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--dwz-amber);
  vertical-align: 1px;
}

.config-groups {
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.config-group {
  overflow: hidden;
}

.config-group__head {
  display: flex;
  align-items: baseline;
  justify-content: space-between;
  padding: 15px 20px;
  background: linear-gradient(90deg, #f4f8f8, #ffffff);
  border-bottom: 1px solid var(--dwz-line);
}

.config-group__title {
  margin: 0;
  font-size: 15px;
  font-weight: 800;
  color: var(--dwz-ink);
}

.config-group__prefix {
  font-size: 11px;
  color: var(--dwz-text-dim);
  letter-spacing: 0.06em;
}

.config-row {
  display: grid;
  grid-template-columns: minmax(240px, 380px) 1fr;
  gap: 24px;
  align-items: center;
  padding: 14px 20px;
  border-bottom: 1px solid #eef3f4;
  transition: background-color 0.15s ease;
  position: relative;
}

.config-row:last-child {
  border-bottom: none;
}

.config-row:hover {
  background: #f8fbfb;
}

.config-row--dirty::before {
  content: '';
  position: absolute;
  left: 0;
  top: 0;
  bottom: 0;
  width: 3px;
  background: var(--dwz-amber);
}

.config-row__meta {
  min-width: 0;
}

.config-row__key {
  font-size: 13px;
  font-weight: 600;
  color: var(--dwz-petrol-strong);
  word-break: break-all;
}

.config-row__type {
  margin-left: 8px;
  padding: 1px 7px;
  border-radius: 5px;
  /* 底色不能写死 #eef3f4：暗色模式下这条浅底会留在页面上，
     而文字跟着令牌变成浅色，对比度掉到 1.64:1（axe serious）。 */
  background: color-mix(in srgb, var(--dwz-text-dim) 12%, transparent);
  /* --dwz-text-dim（#667085）压在这个浅底上只有 4.44:1，10px 也不够；
     用深一档的 --dwz-text-dim-strong（5.7:1）。 */
  color: var(--dwz-text-dim-strong);
  font-size: 10px;
  letter-spacing: 0.05em;
}

.config-row__desc {
  margin: 5px 0 0;
  font-size: 12px;
  color: var(--dwz-text-dim);
  line-height: 1.5;
}

.config-row__input {
  min-width: 0;
}

.config-row__input :deep(.el-textarea__inner),
.config-row__input :deep(.el-input__wrapper) {
  font-size: 13px;
}

@media (max-width: 900px) {
  .config-row {
    grid-template-columns: 1fr;
    gap: 10px;
  }
}

.config-tabs {
  margin-top: 4px;
}

.ops-hint {
  margin: 0 0 14px;
  font-size: 13px;
  color: var(--dwz-text-dim);
}

.ops-danger-tag {
  display: inline-block;
  width: 14px;
  height: 14px;
  line-height: 14px;
  text-align: center;
  border-radius: 50%;
  background: var(--dwz-red, #d54941);
  color: #fff;
  font-size: 10px;
  font-weight: 700;
}

.ops-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(260px, 1fr));
  gap: 14px;
}

.ops-card {
  display: flex;
  flex-direction: column;
  gap: 8px;
  padding: 16px 18px;
}

.ops-card--danger {
  border-color: rgba(213, 73, 65, 0.35);
}

.ops-card__head {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
  color: var(--dwz-ink);
}

.ops-card__icon {
  color: var(--dwz-petrol-strong);
}

.ops-card__name {
  margin-left: auto;
  font-size: 10px;
  color: var(--dwz-text-dim);
}

.ops-card__hint {
  margin: 0;
  flex: 1;
  font-size: 12px;
  line-height: 1.5;
  color: var(--dwz-text-dim);
}

.history-card { padding: 18px 20px; }
.history-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; margin-bottom: 12px; }
.history-head strong { font-size: 14px; color: var(--dwz-ink); }
.history-sub { margin: 4px 0 0; font-size: 12px; color: var(--dwz-text-dim); }
.history-key { font-size: 12px; color: var(--dwz-petrol); }
.history-val { font-size: 12px; color: var(--dwz-text-dim); word-break: break-all; }

/* 移动端变更历史卡片（≤640px） */
.history-time { font-size: 11px; color: var(--dwz-text-dim); }
.history-diff {
  display: flex;
  flex-direction: column;
  gap: 4px;
  align-items: flex-start;
}
.history-diff > div {
  display: flex;
  gap: 8px;
  align-items: baseline;
  width: 100%;
}
.history-label {
  flex: none;
  font-size: 11px;
  color: var(--dwz-text-dim);
}

@media (max-width: 640px) {
  .head-actions {
    flex-wrap: wrap;
    width: 100%;
  }
  .head-actions > .el-button {
    flex: 1 1 auto;
    margin-left: 0;
  }
  .config-group__head {
    padding: 12px 14px;
    flex-wrap: wrap;
    gap: 4px;
  }
  .config-row {
    padding: 12px 14px;
  }
  .history-card {
    padding: 14px 12px;
  }
  .history-head {
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .ops-grid {
    grid-template-columns: 1fr;
  }
}
</style>
