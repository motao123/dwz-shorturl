<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, computed } from 'vue'
import { ElMessage } from 'element-plus/es/components/message/index'
import { copyText } from '@/utils/clipboard'
import {
  Refresh,
  Cpu,
  Connection,
  DataBoard,
  Timer,
  Odometer,
  Files,
  Coin,
  Bell,
  Operation
} from '@element-plus/icons-vue'
import dayjs from 'dayjs'
import { t } from '@/i18n'
import {
  getMonitorStatus,
  ensurePartitions,
  getUpdateCheck,
  getMailStatus,
  getLinkHealthStatus,
  getWebhookQueueStatus,
  runTask,
  getGeoIPCheck,
  type GeoIPCheckResult,
  type MonitorStatus,
  type PartitionStatus,
  type UpdateCheckResult,
  type MailDeliverySummary,
  type LinkHealthSummary,
  type WebhookQueueSummary
} from '@/api/monitor'
import { ElMessageBox } from 'element-plus/es/components/message-box/index'
import {
  backupAlertType,
  backupTagText,
  backupTagType,
  drillAgeText,
  drillTagType,
  drillText,
  formatAge,
  formatBytes,
  formatTime as fmtBackupTime,
  hasBackupAlert,
  maxAgeText
} from '@/utils/backupStatus'
import CardSkeleton from '@/components/CardSkeleton.vue'
import TableSkeleton from '@/components/TableSkeleton.vue'

/** 首屏加载：仅此时展示骨架屏 */
const loading = ref(false)
/** 静默刷新：轮询/手动刷新时不遮罩，仅显示局部指示 */
const refreshing = ref(false)
/** 首次加载是否已完成（首屏骨架 → 内容的切换开关） */
const initialized = ref(false)
const status = ref<MonitorStatus | null>(null)
/** 补齐分区请求在途（按钮 loading） */
const partitionBusy = ref(false)

/* ---------------- 运维操作（v1.35：从系统配置迁入监控页） ---------------- */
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
    void load(true)
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '任务执行失败')
  } finally {
    runningTask.value = ''
  }
}

/* ---------------- 版本与更新 ---------------- */
const appVersion = typeof __APP_VERSION__ === 'string' ? __APP_VERSION__ : ''
const updateInfo = ref<UpdateCheckResult | null>(null)
const updateChecking = ref(false)
/** 版本号与最新 tag 不一致（去掉前导 v 比较）即认为有新版本 */
const hasNewVersion = computed(() => {
  const latest = (updateInfo.value?.latest_tag || '').replace(/^v/i, '')
  return Boolean(latest && appVersion && latest !== appVersion)
})
const updateText = computed(() => {
  if (updateChecking.value) return t('检查中…')
  const u = updateInfo.value
  if (!u) return t('尚未检查')
  if (u.error) return t('检查失败：{error}', { error: u.error })
  return hasNewVersion.value
    ? t('{version}（有新版本）', { version: u.latest_tag })
    : t('{version}（已是最新）', { version: u.latest_tag })
})
/** 新版本标签（统一带 v 前缀，用于提示与手动更新命令） */
const latestVersionTag = computed(() => {
  const raw = (updateInfo.value?.latest_tag || '').trim()
  if (!raw) return ''
  return /^v/i.test(raw) ? raw : `v${raw}`
})
const dockerUpdateCommand = computed(() =>
  latestVersionTag.value
    ? `DWZ_IMAGE_TAG=${latestVersionTag.value} docker compose -f docker-compose.deploy.yml up -d --force-recreate init backend frontend`
    : ''
)
const sourceUpdateCommand = computed(() =>
  latestVersionTag.value ? `git fetch --tags && git checkout ${latestVersionTag.value}` : ''
)
async function copyUpdateCommand(command: string) {
  try {
    await copyText(command)
    ElMessage.success('更新命令已复制')
  } catch {
    ElMessage.error('复制失败，请手动选择命令复制')
  }
}
async function checkUpdate() {
  updateChecking.value = true
  try {
    updateInfo.value = await getUpdateCheck()
  } catch (err) {
    updateInfo.value = {
      latest_tag: '',
      checked_at: new Date().toISOString(),
      cached: false,
      error: err instanceof Error ? err.message : '检查更新失败'
    }
  } finally {
    updateChecking.value = false
  }
}

const CRON_LABELS: Record<string, string> = {
  mark_expired: '过期链接标记',
  cleanup_click_logs: '点击日志清理',
  remind_expiring: '到期邮件提醒',
  reconcile_dual_write: '双写对账',
  reconcile_clicks: '点击数对账',
  ensure_partitions: '分区维护',
  check_link_health: '短链健康巡检',
  cleanup_webhook_jobs: '清理 Webhook 投递队列'
}

/** 定时任务表骨架列宽，与真实列（任务自适应 / 上次运行 200px）对齐 */
const cronSkeletonWidths = ['minmax(120px, 1fr)', '200px']

const REFRESH_INTERVAL = 30_000
let timer: ReturnType<typeof setInterval> | null = null
/** 防止慢请求叠加：同一时刻只允许一个在途请求 */
let inFlight: Promise<void> | null = null

const isFirstLoad = computed(() => loading.value && !initialized.value)

/**
 * 拉取监控数据。
 * @param silent 静默模式（轮询）：不显示骨架/遮罩，只在顶部显示 2px 进度条
 */
/* ---------------- GeoIP 一键检测（v1.20） ---------------- */
const geoIP = ref<GeoIPCheckResult | null>(null)
const geoIPBusy = ref(false)
const geoIPText = computed(() => {
  const r = geoIP.value
  if (!r) return ''
  if (r.ready)
    return `已就绪 · ${formatBytes(r.size_bytes)} · 样例 ${r.sample_ip} → ${r.sample_region || r.sample_country}`
  return r.error || '未找到 GeoIP 数据库'
})

async function checkGeoIP() {
  geoIPBusy.value = true
  try {
    geoIP.value = await getGeoIPCheck()
    if (geoIP.value.ready) ElMessage.success('GeoIP 数据库可用')
    else ElMessage.warning(geoIP.value.error || '未找到 GeoIP 数据库')
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : 'GeoIP 检测失败')
  } finally {
    geoIPBusy.value = false
  }
}

async function load(silent = false) {
  if (inFlight) return inFlight

  if (silent) {
    refreshing.value = true
  } else {
    loading.value = true
  }

  inFlight = (async () => {
    try {
      const [st] = await Promise.all([getMonitorStatus(), loadMail(), loadLinkHealth(), loadWebhooks()])
      status.value = st
      initialized.value = true
    } catch (err) {
      // 轮询失败保持上一次数据，避免整页闪空
      if (!silent) {
        ElMessage.error(err instanceof Error ? err.message : '加载监控数据失败')
      }
    } finally {
      loading.value = false
      refreshing.value = false
      inFlight = null
    }
  })()

  return inFlight
}

/** 手动刷新按钮：已有数据时走静默刷新，避免整页遮罩 */
function handleRefresh() {
  load(initialized.value)
}

/** 把 pYYYYMM 分区名渲染成 YYYY-MM 可读文本 */
function fmtMonth(name: string): string {
  return /^p\d{6}$/.test(name) ? `${name.slice(1, 5)}-${name.slice(5)}` : name
}

// --- 备份与恢复演练（P2-3） ---

const backup = computed(() => status.value?.backup ?? null)
const backupHasAlert = computed(() => hasBackupAlert(backup.value))

// --- 邮件投递（持久化 outbox） ---
const mail = ref<MailDeliverySummary | null>(null)
const MAIL_KIND_LABELS: Record<string, string> = {
  test_mail: '测试邮件',
  verification: '邮箱验证',
  password_reset: '找回密码',
  expiry_reminder: '到期提醒',
  violation_feedback: '举报反馈',
  generic: '通知邮件'
}
const MAIL_STATUS_LABELS: Record<string, string> = {
  pending: '排队中',
  sending: '发送中',
  sent: '已发送',
  failed: '发送失败'
}
function mailKindLabel(kind: string): string {
  return MAIL_KIND_LABELS[kind] ?? '邮件通知'
}
function mailStatusLabel(st: string): string {
  return MAIL_STATUS_LABELS[st] ?? st
}
const mailStatusTagType = computed(() => {
  if (!mail.value) return 'info'
  if (mail.value.failed_24h > 0) return 'warning'
  return mail.value.enabled ? 'success' : 'info'
})
const mailStatusText = computed(() => {
  if (!mail.value) return '加载中'
  if (!mail.value.enabled) return '未配置'
  if (mail.value.failed_24h > 0) return '有失败'
  return '运行正常'
})
async function loadMail() {
  try {
    mail.value = await getMailStatus()
  } catch {
    // 邮件状态单独接口失败时不影响监控主数据；卡片保持上次/空状态
  }
}

// --- Webhook 持久化投递队列 ---
const webhookQueue = ref<WebhookQueueSummary | null>(null)
const webhookTagType = computed(() => {
  const w = webhookQueue.value
  if (!w || !w.available) return 'info'
  if (w.failed_24h > 0) return 'warning'
  if (w.pending > 0 || w.processing > 0) return 'info'
  return 'success'
})
const webhookStatusText = computed(() => {
  const w = webhookQueue.value
  if (!w) return '加载中'
  if (!w.available) return '不可用'
  if (w.failed_24h > 0) return '有失败'
  if (w.pending > 0 || w.processing > 0) return '投递中'
  return '运行正常'
})
async function loadWebhooks() {
  try {
    webhookQueue.value = await getWebhookQueueStatus()
  } catch {
    // 队列状态接口失败不影响监控主数据
  }
}

// --- 短链健康巡检（P1-5，只观测不自动停用） ---
const linkHealth = ref<LinkHealthSummary | null>(null)
const healthRunning = ref(false)
const healthTagType = computed(() => {
  const h = linkHealth.value
  if (!h || !h.available) return 'info'
  if (h.broken > 0) return 'danger'
  if (h.warning > 0) return 'warning'
  if (h.active_total > 0 && h.unknown === h.active_total) return 'info'
  return 'success'
})
const healthStatusText = computed(() => {
  const h = linkHealth.value
  if (!h) return '加载中'
  if (!h.available) return '不可用'
  if (h.active_total === 0) return '暂无启用短链'
  if (h.unknown === h.active_total) return '尚未巡检'
  if (h.broken > 0) return '发现失效'
  if (h.warning > 0) return '有待观察'
  return '全部正常'
})
async function loadLinkHealth() {
  try {
    linkHealth.value = await getLinkHealthStatus()
  } catch {
    // 健康摘要接口失败不影响监控主数据
  }
}
async function handleRunHealthCheck() {
  healthRunning.value = true
  try {
    await runTask('check_link_health')
    ElMessage.success('已执行一轮短链健康巡检')
    await loadLinkHealth()
  } catch (err) {
    ElMessage.error(err instanceof Error ? err.message : '健康巡检执行失败')
  } finally {
    healthRunning.value = false
  }
}

// --- click_logs 分区覆盖 ---

const partitions = computed<PartitionStatus | null>(() => status.value?.partitions ?? null)

/** 分区状态标签：ok 绿 / warning 黄 / critical 红 */
const partitionTagType = computed(() => {
  const level = partitions.value?.alert_level
  if (level === 'critical') return 'danger'
  if (level === 'warning') return 'warning'
  return 'success'
})

const partitionTagText = computed(() => {
  const level = partitions.value?.alert_level
  if (level === 'critical') return t('异常')
  if (level === 'warning') return t('需关注')
  return t('正常')
})

/** 已覆盖区间：YYYY-MM ~ YYYY-MM */
const coverageText = computed(() => {
  const p = partitions.value
  if (!p) return '—'
  if (!p.available) return t('未分区')
  if (!p.earliest_month || !p.latest_month) return t('无月度分区')
  return `${fmtMonth(p.earliest_month)} ~ ${fmtMonth(p.latest_month)}`
})

/** 距目标月的差距描述 */
const behindText = computed(() => {
  const p = partitions.value
  if (!p) return '—'
  if (p.behind_months <= 0) return t('已达标（目标 {month}）', { month: fmtMonth(p.required_month) })
  return t('落后 {n} 个月（目标 {month}）', {
    n: p.behind_months,
    month: fmtMonth(p.required_month)
  })
})

/** p_future 行数占比：兜底分区涨了说明月度分区没跟上 */
const futureText = computed(() => {
  const p = partitions.value
  if (!p) return '—'
  return `${p.future_rows} / ${p.total_rows}（${(p.future_ratio * 100).toFixed(2)}%）`
})

/**
 * 补齐分区：先让用户确认（大表有 DDL 锁风险），再执行幂等补齐。
 * 连续失败时会额外提示失败次数，避免运维在不了解状态时直接触发。
 */
async function handleEnsurePartitions() {
  const p = partitions.value
  const failures = p?.consecutive_failures ?? 0
  try {
    await ElMessageBox.confirm(
      failures > 0
        ? `分区维护任务已连续失败 ${failures} 次。ALTER TABLE 在大表上存在 DDL 锁风险，` +
            '建议先确认数据库负载与磁盘空间。将按目标月补齐缺失分区（幂等，已存在月份不会重复创建）。'
        : '将按目标月（当前月 + 2 个月）补齐缺失的 click_logs 月度分区，已存在的月份不会重复创建。',
      '补齐分区',
      { type: 'warning', confirmButtonText: '开始补齐', cancelButtonText: '取消' }
    )
  } catch {
    return
  }
  partitionBusy.value = true
  try {
    const res = await ensurePartitions()
    const created = res.created ?? []
    if (created.length > 0) {
      ElMessage.success(`已创建 ${created.length} 个分区：${created.map(fmtMonth).join('、')}`)
    } else {
      ElMessage.success('分区已覆盖至目标月，无需创建')
    }
    await load(initialized.value)
  } catch (err) {
    // 部分成功也会返回结构化结果：已创建的月份已落库，刷新后展示进度
    ElMessage.error(err instanceof Error ? err.message : '补齐分区未完成，请查看服务端日志')
    await load(initialized.value)
  } finally {
    partitionBusy.value = false
  }
}

function fmtTime(iso: string | null | undefined): string {
  if (!iso) return '从未运行'
  return dayjs(iso).format('YYYY-MM-DD HH:mm:ss')
}

// 30s 自动刷新（静默），组件卸载时清理定时器与在途标记
onMounted(() => {
  load()
  // 更新检查独立请求，失败不影响监控主数据
  void checkUpdate()
  timer = setInterval(() => load(true), REFRESH_INTERVAL)
})
onBeforeUnmount(() => {
  if (timer) {
    clearInterval(timer)
    timer = null
  }
  inFlight = null
})
</script>

<template>
  <div class="app-page">
    <div class="app-page__head">
      <div>
        <h1 class="app-page__title">系统监控</h1>
        <p class="app-page__desc">数据库 · Redis · 点击队列 · 定时任务</p>
      </div>
      <el-button
        type="primary"
        :icon="Refresh"
        :loading="loading"
        aria-label="刷新（系统监控数据）"
        @click="handleRefresh"
      >
        刷新<span v-if="refreshing" class="dwz-silent__dot" aria-hidden="true" />
      </el-button>
    </div>

    <!-- 首屏骨架：与真实卡片结构（标题 + 3/4/1 行键值 + 表格）同尺寸 -->
    <div v-if="isFirstLoad" class="monitor-grid" role="status" aria-busy="true" aria-label="监控数据加载中">
      <section class="app-card app-card--content monitor-card"><CardSkeleton :lines="3" title-width="84px" /></section>
      <section class="app-card app-card--content monitor-card"><CardSkeleton :lines="3" title-width="60px" /></section>
      <section class="app-card app-card--content monitor-card"><CardSkeleton :lines="1" title-width="60px" /></section>
      <section class="app-card app-card--content monitor-card"><CardSkeleton :lines="1" title-width="72px" /></section>
      <section class="app-card app-card--content wide monitor-card">
        <CardSkeleton :lines="4" title-width="120px" />
      </section>
      <section class="app-card app-card--content wide">
        <TableSkeleton header :rows="8" :widths="cronSkeletonWidths" />
      </section>
    </div>

    <div
      v-else-if="status"
      class="monitor-grid dwz-silent"
      :class="{ 'is-refreshing': refreshing }"
      :aria-busy="refreshing"
    >
      <!-- 静默刷新指示：顶部 2px 进度条，不遮罩内容、不阻塞交互 -->
      <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />

      <!-- 系统信息 -->
      <section class="app-card app-card--content monitor-card">
        <h3 class="card-title">
          <el-icon><Cpu /></el-icon>系统信息
        </h3>
        <dl class="kv">
          <div>
            <dt>运行时长</dt>
            <dd class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">{{ status.uptime }}</dd>
          </div>
          <div>
            <dt>启动时间</dt>
            <dd class="mono">{{ fmtTime(status.start_time) }}</dd>
          </div>
          <div>
            <dt>Goroutine 数</dt>
            <dd class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">{{ status.goroutines }}</dd>
          </div>
        </dl>
      </section>

      <!-- 数据库 -->
      <section class="app-card app-card--content monitor-card">
        <h3 class="card-title">
          <el-icon><DataBoard /></el-icon>数据库
          <el-tag
            :type="status.db?.healthy ? 'success' : 'danger'"
            size="small"
            round
            :aria-label="t(status.db?.healthy ? '数据库状态：正常' : '数据库状态：异常')"
          >
            {{ status.db?.healthy ? '正常' : '异常' }}
          </el-tag>
        </h3>
        <dl class="kv">
          <div>
            <dt>连接数</dt>
            <dd class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">
              {{ status.db?.open_conns ?? 0 }}
            </dd>
          </div>
          <div>
            <dt>使用中</dt>
            <dd class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">{{ status.db?.in_use ?? 0 }}</dd>
          </div>
          <div>
            <dt>空闲</dt>
            <dd class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">{{ status.db?.idle ?? 0 }}</dd>
          </div>
          <div v-if="status.db?.error">
            <dt>错误</dt>
            <dd>{{ status.db.error }}</dd>
          </div>
        </dl>
      </section>

      <!-- Redis -->
      <section class="app-card app-card--content monitor-card">
        <h3 class="card-title">
          <el-icon><Connection /></el-icon>Redis
          <el-tag
            :type="status.redis?.healthy ? 'success' : 'danger'"
            size="small"
            round
            :aria-label="t(status.redis?.healthy ? 'Redis 状态：正常' : 'Redis 状态：异常')"
          >
            {{ status.redis?.healthy ? '正常' : '异常' }}
          </el-tag>
        </h3>
        <dl class="kv">
          <div v-if="status.redis?.error">
            <dt>错误</dt>
            <dd>{{ status.redis.error }}</dd>
          </div>
          <div v-else>
            <dt>状态</dt>
            <dd>连接正常</dd>
          </div>
        </dl>
      </section>

      <!-- 点击队列 -->
      <section class="app-card app-card--content monitor-card">
        <h3 class="card-title">
          <el-icon><Odometer /></el-icon>点击队列
        </h3>
        <dl class="kv">
          <div>
            <dt>待处理</dt>
            <dd class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">
              {{ status.queue?.pending ?? 0 }}
            </dd>
          </div>
        </dl>
      </section>

      <!-- 版本与更新：整行宽卡，避免提醒命令在窄列里被逐字挤断 -->
      <section class="app-card app-card--content wide monitor-card monitor-card--update">
        <h3 class="card-title">
          <el-icon><Refresh /></el-icon>版本与更新
          <el-tag v-if="hasNewVersion" type="warning" size="small" round>可升级</el-tag>
        </h3>
        <dl class="kv">
          <div>
            <dt>当前版本</dt>
            <dd class="mono">v{{ appVersion || '未知' }}</dd>
          </div>
          <div>
            <dt>最新发布</dt>
            <dd class="mono" data-testid="update-status">{{ updateText }}</dd>
          </div>
          <div v-if="updateInfo?.release_url && !updateInfo?.error">
            <dt>发布页</dt>
            <dd><a :href="updateInfo.release_url" target="_blank" rel="noopener">查看更新说明</a></dd>
          </div>
        </dl>
        <el-alert
          v-if="hasNewVersion"
          type="warning"
          show-icon
          :closable="false"
          class="update-alert"
          data-testid="update-notice"
        >
          <template #title>检测到新版本 {{ latestVersionTag }}，请手动拉取更新</template>
          <p class="update-alert__desc">系统不会自动升级。请按当前部署方式执行对应命令，完成迁移并重启服务：</p>
          <div class="update-cmd">
            <div class="update-cmd__head">
              <span class="update-cmd__label">Docker 镜像部署</span>
              <el-button link type="primary" size="small" @click="copyUpdateCommand(dockerUpdateCommand)"
                >复制</el-button
              >
            </div>
            <code data-testid="update-cmd-docker">{{ dockerUpdateCommand }}</code>
          </div>
          <div class="update-cmd">
            <div class="update-cmd__head">
              <span class="update-cmd__label">源码部署</span>
              <el-button link type="primary" size="small" @click="copyUpdateCommand(sourceUpdateCommand)"
                >复制</el-button
              >
            </div>
            <code data-testid="update-cmd-source">{{ sourceUpdateCommand }}</code>
          </div>
        </el-alert>
        <p class="update-hint">更新检查经后端缓存 6 小时请求 GitHub Releases；仅提示，不会自动升级。</p>
      </section>

      <!-- click_logs 分区覆盖率 -->
      <section class="app-card app-card--content wide">
        <h3 class="card-title">
          <el-icon><Files /></el-icon>点击日志分区
          <el-tag
            :type="partitionTagType"
            size="small"
            round
            :aria-label="t('点击日志分区状态：{status}', { status: partitionTagText })"
          >
            {{ partitionTagText }}
          </el-tag>
          <el-button
            class="partition-fix"
            size="small"
            type="warning"
            plain
            :loading="partitionBusy"
            aria-label="补齐分区（补齐缺失的点击日志分区至目标月）"
            @click="handleEnsurePartitions"
          >
            补齐分区
          </el-button>
        </h3>

        <!-- 覆盖不足时给出醒目提示：分区耗尽后新行会全部落入 p_future，
             click_logs 静默退化为单一大表，查询与清理的性能会持续劣化 -->
        <el-alert
          v-for="(msg, i) in partitions?.alerts ?? []"
          :key="i"
          :type="partitions?.alert_level === 'critical' ? 'error' : 'warning'"
          show-icon
          :closable="false"
          class="partition-alert"
          :title="msg"
        />

        <dl class="kv">
          <div>
            <dt>覆盖区间</dt>
            <dd class="mono">{{ coverageText }}</dd>
          </div>
          <div>
            <dt>覆盖目标</dt>
            <dd class="mono">{{ behindText }}</dd>
          </div>
          <div>
            <dt>p_future 行数占比</dt>
            <dd class="mono">{{ futureText }}</dd>
          </div>
          <div v-if="partitions?.pending_months?.length">
            <dt>待建分区</dt>
            <dd class="mono">{{ partitions?.pending_months?.map(fmtMonth).join('、') }}</dd>
          </div>
          <div>
            <dt>最近维护</dt>
            <dd class="mono">
              {{ fmtTime(partitions?.last_run_at) }}
              <template v-if="partitions?.created_last_run"> （新建 {{ partitions?.created_last_run }} 个） </template>
            </dd>
          </div>
          <div v-if="partitions?.last_error">
            <dt>最近失败</dt>
            <dd>
              {{ partitions?.last_error }}
              <template v-if="partitions?.consecutive_failures">
                （连续 {{ partitions?.consecutive_failures }} 次）
              </template>
            </dd>
          </div>
        </dl>
      </section>

      <!-- 备份与恢复演练：读部署约定的备份目录/演练状态文件，只展示派生事实 -->
      <section class="app-card app-card--content wide backup-card" data-testid="backup-card">
        <h3 class="card-title">
          <el-icon><Coin /></el-icon>备份与恢复演练
          <el-tag
            :type="backupTagType(backup?.alert_level)"
            size="small"
            round
            data-testid="backup-status-tag"
            :aria-label="t('备份状态：{status}', { status: backupTagText(backup?.alert_level) })"
          >
            {{ backupTagText(backup?.alert_level) }}
          </el-tag>
        </h3>

        <el-alert
          v-for="(msg, i) in backup?.alerts ?? []"
          :key="i"
          :type="backupAlertType(backup?.alert_level)"
          show-icon
          :closable="false"
          class="backup-alert"
          :title="msg"
        />

        <dl class="kv">
          <div>
            <dt>最近备份</dt>
            <dd class="mono" data-testid="backup-latest">
              {{ backup?.latest_at ? fmtBackupTime(backup?.latest_at) : '无备份' }}
              <template v-if="backup?.latest_at">（{{ formatAge(backup?.age_hours) }}）</template>
            </dd>
          </div>
          <div>
            <dt>最近备份大小</dt>
            <dd class="mono">{{ backup?.latest_at ? formatBytes(backup?.latest_size_bytes) : '—' }}</dd>
          </div>
          <div>
            <dt>备份数量</dt>
            <dd class="mono" data-testid="backup-count">
              {{ t('{n} 份', { n: backup?.backup_count ?? 0 }) }}
              <template v-if="backup?.total_size_bytes">{{
                t('· 合计 {size}', { size: formatBytes(backup?.total_size_bytes) })
              }}</template>
            </dd>
          </div>
          <div v-if="backup?.databases?.length">
            <dt>覆盖库</dt>
            <dd class="mono">{{ backup?.databases?.join('、') }}</dd>
          </div>
          <div>
            <dt>备份新鲜度要求</dt>
            <dd class="mono">{{ maxAgeText(backup) }}</dd>
          </div>
          <div>
            <dt>最近恢复演练</dt>
            <dd data-testid="backup-drill">
              <el-tag :type="drillTagType(backup?.drill)" size="small" round>
                {{
                  backup?.drill?.passed
                    ? '通过'
                    : backup?.drill
                      ? backup?.drill?.status === 'pass'
                        ? '已过期'
                        : '失败'
                      : '无记录'
                }}
              </el-tag>
              <span class="backup-drill__text">{{ drillText(backup?.drill) }}</span>
            </dd>
          </div>
          <div v-if="backup?.drill">
            <dt>演练时间</dt>
            <dd class="mono">{{ fmtBackupTime(backup?.drill?.at) }}（{{ drillAgeText(backup?.drill) }}）</dd>
          </div>
        </dl>

        <p v-if="backupHasAlert" class="backup-hint">
          备份目录由部署配置约定（<code>backup.dir</code>），备份由 <code>deploy/backup.sh</code> 生成、 恢复演练由
          <code>deploy/restore.sh --check</code> 执行。本页不展示绝对路径。
        </p>
      </section>

      <!-- 短链健康巡检：目标 URL 最近检查结果（P1-5），仅观测不自动停用 -->
      <section class="app-card app-card--content wide" data-testid="health-card">
        <h3 class="card-title">
          <el-icon><Connection /></el-icon>短链健康巡检
          <el-tag :type="healthTagType" size="small" round data-testid="health-status-tag">
            {{ healthStatusText }}
          </el-tag>
          <el-button
            class="health-run"
            size="small"
            type="primary"
            plain
            :loading="healthRunning"
            aria-label="立即巡检短链目标"
            data-testid="health-run"
            @click="handleRunHealthCheck"
          >
            立即巡检
          </el-button>
        </h3>
        <el-alert
          v-if="linkHealth && linkHealth.broken > 0"
          type="error"
          show-icon
          :closable="false"
          class="backup-alert"
          data-testid="health-alert"
          :title="
            t('有 {n} 条启用中的短链目标地址失效，系统不会自动停用；请在短链管理中复核后手动停用或修复目标地址', {
              n: linkHealth.broken
            })
          "
        />
        <dl class="kv">
          <div>
            <dt>启用短链</dt>
            <dd class="mono" data-testid="health-total">{{ linkHealth?.active_total ?? 0 }}</dd>
          </div>
          <div>
            <dt>目标正常</dt>
            <dd class="mono" data-testid="health-healthy">{{ linkHealth?.healthy ?? 0 }}</dd>
          </div>
          <div>
            <dt>待观察</dt>
            <dd class="mono" data-testid="health-warning">{{ linkHealth?.warning ?? 0 }}</dd>
          </div>
          <div>
            <dt>目标失效</dt>
            <dd class="mono" data-testid="health-broken">{{ linkHealth?.broken ?? 0 }}</dd>
          </div>
          <div>
            <dt>未巡检</dt>
            <dd class="mono" data-testid="health-unknown">{{ linkHealth?.unknown ?? 0 }}</dd>
          </div>
          <div>
            <dt>最近检查</dt>
            <dd class="mono">{{ linkHealth?.last_checked_at ? fmtTime(linkHealth.last_checked_at) : '尚未检查' }}</dd>
          </div>
        </dl>
        <div v-if="linkHealth && linkHealth.recent_broken.length" class="health-broken">
          <p class="backup-hint">最近判定的失效目标（连续检查失败，需人工复核）：</p>
          <ul class="health-broken__list">
            <li v-for="b in linkHealth.recent_broken" :key="b.id" class="health-broken__item">
              <router-link :to="{ path: '/short-urls', query: { keyword: b.uid } }" class="mono health-broken__uid">
                {{ b.uid }}
              </router-link>
              <span class="mono health-broken__url">{{ b.long_url }}</span>
              <span class="health-broken__err">{{
                b.health_error || (b.health_http_status ? `HTTP ${b.health_http_status}` : '请求失败')
              }}</span>
            </li>
          </ul>
        </div>
        <p class="backup-hint">
          每 2 小时自动巡检一批启用中的短链（经 SSRF 防护客户端请求，超时与响应体均有上限）；连续失败 2 次或返回 404/410
          判定为失效。 巡检只记录结果，不会自动停用短链，可在「短链管理」按目标状态筛选复核。
        </p>
      </section>

      <!-- 邮件投递：持久化 outbox 的 24 小时统计与最近记录（脱敏、无正文） -->
      <section class="app-card app-card--content wide" data-testid="mail-card">
        <h3 class="card-title">
          <el-icon><Coin /></el-icon>邮件投递
          <el-tag :type="mailStatusTagType" size="small" round data-testid="mail-status-tag">
            {{ mailStatusText }}
          </el-tag>
        </h3>
        <el-alert
          v-if="mail && mail.failed_24h > 0"
          type="warning"
          show-icon
          :closable="false"
          class="backup-alert"
          data-testid="mail-failed-alert"
          :title="t('近 24 小时有 {n} 封邮件投递失败，请检查最近失败原因与 SMTP 配置', { n: mail.failed_24h })"
        />
        <el-alert
          v-else-if="mail && !mail.enabled"
          type="info"
          show-icon
          :closable="false"
          class="backup-alert"
          title="尚未配置或已关闭 SMTP 邮件推送：会员验证 / 找回密码 / 到期提醒 / 举报反馈不会发信"
        />
        <dl class="kv">
          <div>
            <dt>待发送</dt>
            <dd class="mono" data-testid="mail-pending">{{ (mail?.pending ?? 0) + (mail?.sending ?? 0) }}</dd>
          </div>
          <div>
            <dt>近 24 小时已发送</dt>
            <dd class="mono" data-testid="mail-sent">{{ mail?.sent_24h ?? 0 }}</dd>
          </div>
          <div>
            <dt>近 24 小时失败</dt>
            <dd class="mono" data-testid="mail-failed">{{ mail?.failed_24h ?? 0 }}</dd>
          </div>
          <div>
            <dt>最近成功发送</dt>
            <dd class="mono">{{ mail?.last_sent_at ? fmtTime(mail.last_sent_at) : '无记录' }}</dd>
          </div>
          <div v-if="mail && !mail.outbox_available">
            <dt>投递日志</dt>
            <dd>未启用持久化队列（仅实时发送）</dd>
          </div>
        </dl>
        <div v-if="mail && (mail.recent?.length ?? 0) > 0" class="mail-recent">
          <p class="backup-hint">最近投递记录（收件人已脱敏，不展示邮件正文）：</p>
          <ul class="mail-recent__list">
            <li
              v-for="r in mail.recent.slice(0, 6)"
              :key="r.id"
              class="mail-recent__item"
              :class="{ 'mail-recent__item--fail': r.status === 'failed' }"
            >
              <span class="mono mail-recent__time">{{ fmtTime(r.created_at) }}</span>
              <span class="mail-recent__kind">{{ mailKindLabel(r.kind) }}</span>
              <span>{{ mailStatusLabel(r.status) }}</span>
              <span class="mono mail-recent__to">{{ r.recipient }}</span>
              <span class="mail-recent__subj">{{ r.subject }}</span>
              <span v-if="r.last_error" class="mail-recent__err">{{ r.last_error }}</span>
            </li>
          </ul>
        </div>
      </section>

      <!-- Webhook 持久化投递队列：待投递/投递中与 24 小时结果 -->
      <section class="app-card app-card--content wide" data-testid="webhook-queue-card">
        <h3 class="card-title">
          <el-icon><Bell /></el-icon>Webhook 投递队列
          <el-tag :type="webhookTagType" size="small" round data-testid="webhook-queue-tag">
            {{ webhookStatusText }}
          </el-tag>
        </h3>
        <el-alert
          v-if="webhookQueue && webhookQueue.failed_24h > 0"
          type="warning"
          show-icon
          :closable="false"
          class="backup-alert"
          data-testid="webhook-queue-alert"
          :title="
            t('近 24 小时有 {n} 个 Webhook 投递任务重试耗尽，可在「Webhook 推送 → 投递队列」手动重试', {
              n: webhookQueue.failed_24h
            })
          "
        />
        <dl class="kv">
          <div>
            <dt>待投递</dt>
            <dd class="mono" data-testid="webhook-queue-pending">{{ webhookQueue?.pending ?? 0 }}</dd>
          </div>
          <div>
            <dt>投递中</dt>
            <dd class="mono">{{ webhookQueue?.processing ?? 0 }}</dd>
          </div>
          <div>
            <dt>近 24 小时已送达</dt>
            <dd class="mono" data-testid="webhook-queue-success">{{ webhookQueue?.success_24h ?? 0 }}</dd>
          </div>
          <div>
            <dt>近 24 小时失败</dt>
            <dd class="mono" data-testid="webhook-queue-failed">{{ webhookQueue?.failed_24h ?? 0 }}</dd>
          </div>
          <div>
            <dt>最近成功投递</dt>
            <dd class="mono">{{ webhookQueue?.last_success_at ? fmtTime(webhookQueue.last_success_at) : '无记录' }}</dd>
          </div>
        </dl>
        <div v-if="webhookQueue && (webhookQueue.recent_failed?.length ?? 0) > 0" class="mail-recent">
          <p class="backup-hint">最近失败任务（新事件先落库再由后台 worker 异步投递，重启/多实例不丢）：</p>
          <ul class="mail-recent__list">
            <li
              v-for="j in webhookQueue.recent_failed.slice(0, 5)"
              :key="j.id"
              class="mail-recent__item mail-recent__item--fail"
            >
              <span class="mono mail-recent__time">{{ fmtTime(j.created_at) }}</span>
              <span class="mail-recent__kind">#{{ j.id }} · {{ j.event }}</span>
              <span>{{ t('尝试 {n}/{m}', { n: j.attempts, m: j.max_attempts }) }}</span>
              <span class="mono">Webhook #{{ j.webhook_id }}</span>
              <span class="mail-recent__subj">{{ j.last_error || '投递失败' }}</span>
            </li>
          </ul>
        </div>
      </section>

      <!-- GeoIP 数据库一键检测（v1.20） -->
      <section class="app-card app-card--content wide" data-testid="geoip-card">
        <h3 class="card-title">
          <el-icon><Connection /></el-icon>GeoIP 数据库
        </h3>
        <p class="geoip-desc mono">
          国家/地区统计与条件重定向的国家条件依赖 ip2region 数据库；点击检测确认当前部署是否可用（样例 IP 8.8.8.8）。
        </p>
        <div class="geoip-actions">
          <el-button size="small" :loading="geoIPBusy" data-testid="geoip-check-btn" @click="checkGeoIP"
            >一键检测</el-button
          >
          <span
            v-if="geoIP"
            data-testid="geoip-check-result"
            :data-ready="geoIP.ready ? '1' : '0'"
            class="geoip-result"
          >
            {{ geoIPText }}
          </span>
        </div>
      </section>

      <section class="app-card app-card--content wide">
        <h3 class="card-title">
          <el-icon><Timer /></el-icon>定时任务
        </h3>
        <div class="dwz-silent">
          <span v-if="refreshing" class="dwz-silent__bar" aria-hidden="true" />
          <el-table :data="status.cron ?? []" size="small" stripe>
            <el-table-column label="任务">
              <template #default="{ row }">
                {{ CRON_LABELS[row.name] ?? row.name }}
              </template>
            </el-table-column>
            <el-table-column label="上次运行" width="200">
              <template #default="{ row }">
                <span class="mono dwz-silent-value" :class="{ 'is-refreshing': refreshing }">{{
                  fmtTime(row.last_run)
                }}</span>
              </template>
            </el-table-column>
          </el-table>
        </div>
      </section>
    </div>

    <el-empty v-else-if="initialized" description="暂无监控数据" />

    <!-- 运维操作（v1.35：从「系统配置」迁入；与上方定时任务同源，手动立即执行一次） -->
    <section class="app-card app-card--content ops-panel" data-testid="ops-card">
      <h3 class="card-title">
        <el-icon><Operation /></el-icon>运维操作
      </h3>
      <p class="ops-hint">
        以下操作与上方定时任务同源，点击后立即执行一次；带「谨慎操作」标记的任务会删除历史数据，请确认后执行。
      </p>
      <div class="ops-grid">
        <div
          v-for="task in OPS_TASKS"
          :key="task.name"
          class="ops-card"
          :class="{ 'ops-card--danger': task.danger }"
          :data-testid="`ops-task-${task.name}`"
        >
          <div class="ops-card__head">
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
    </section>
  </div>
</template>

<style scoped>
.monitor-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 16px;
  align-items: start;
}

.monitor-grid .wide {
  grid-column: 1 / -1;
}

/* ---------------- 运维操作（从系统配置迁入） ---------------- */
.ops-panel {
  margin-top: 16px;
}

.ops-hint {
  margin: 0 0 14px;
  color: var(--dwz-text-dim);
  font-size: 13px;
  line-height: 1.6;
}

.ops-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(240px, 100%), 1fr));
  gap: 12px;
}

.ops-card {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  min-width: 0;
  padding: 14px 16px;
  border: 1px solid var(--dwz-line);
  border-radius: 10px;
  background: var(--dwz-surface-2);
}

.ops-card--danger {
  border-color: color-mix(in srgb, var(--dwz-bad) 28%, var(--dwz-line));
}

.ops-card__head {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px;
  color: var(--dwz-text);
  font-size: 13.5px;
}

.ops-card__hint {
  flex: 1;
  margin: 0;
  color: var(--dwz-text-dim);
  font-size: 12px;
  line-height: 1.55;
}

.ops-danger-tag {
  padding: 1px 8px;
  border-radius: 999px;
  background: var(--dwz-bad-soft);
  /* 浅色底上 --dwz-bad 只有 4.44:1，11px 小字需 ≥4.5:1；用更深的红保证可读 */
  color: #b42318;
  font-size: 11px;
  font-weight: 600;
  white-space: nowrap;
}

:global(html.dark) .ops-danger-tag {
  color: var(--dwz-bad);
}

.monitor-card {
  min-width: 0;
}

.card-title {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 0 0 14px;
  font-size: 15px;
  font-weight: 700;
  color: var(--dwz-ink);
}

.card-title .el-tag {
  margin-left: auto;
}

.kv {
  margin: 0;
}

.kv div {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  padding: 8px 0;
  border-bottom: 1px solid var(--dwz-line);
}

.kv div:last-child {
  border-bottom: none;
}

.kv dt {
  flex: 0 0 auto;
}

.kv dd {
  min-width: 0;
  text-align: right;
  overflow-wrap: anywhere;
}

.kv dt {
  font-size: 13px;
  color: var(--dwz-text-dim);
}

.kv dd {
  margin: 0;
  font-size: 13px;
  color: var(--dwz-ink);
}

.backup-hint {
  margin: 10px 0 0;
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--dwz-text-dim);
}

.backup-hint code {
  font-size: 11px;
  padding: 1px 4px;
  border-radius: 4px;
  background: var(--el-fill-color-light);
}

.health-run {
  margin-left: auto;
}

.health-broken {
  margin-top: 12px;
}

.health-broken__list {
  list-style: none;
  margin: 8px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.health-broken__item {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 10px;
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid color-mix(in srgb, var(--dwz-bad) 26%, var(--dwz-line));
  border-radius: 8px;
  font-size: 12px;
}

.health-broken__uid {
  font-weight: 700;
  color: var(--dwz-petrol);
  text-decoration: none;
}

.health-broken__url {
  color: var(--dwz-text);
  overflow-wrap: anywhere;
}

.health-broken__err {
  color: var(--dwz-bad);
  overflow-wrap: anywhere;
}

.mail-recent {
  margin-top: 12px;
}

.mail-recent__list {
  list-style: none;
  margin: 8px 0 0;
  padding: 0;
  display: flex;
  flex-direction: column;
  gap: 6px;
}

.mail-recent__item {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 10px;
  min-width: 0;
  padding: 8px 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  font-size: 12px;
  color: var(--dwz-text-dim-strong);
}

.mail-recent__item--fail {
  border-color: color-mix(in srgb, var(--dwz-bad) 30%, var(--dwz-line));
  background: color-mix(in srgb, var(--dwz-bad-soft) 60%, transparent);
}

.mail-recent__time {
  white-space: nowrap;
}

.mail-recent__kind {
  font-weight: 600;
  color: var(--dwz-text);
}

.mail-recent__subj {
  color: var(--dwz-text);
  overflow-wrap: anywhere;
}

.mail-recent__err {
  flex-basis: 100%;
  color: var(--dwz-bad);
  overflow-wrap: anywhere;
}

.backup-alert {
  margin-bottom: 10px;
}

.backup-drill__text {
  margin-left: 8px;
  font-size: 12.5px;
  color: var(--dwz-text-dim);
}

.update-hint {
  margin: 10px 0 0;
  font-size: 11.5px;
  line-height: 1.55;
  color: var(--dwz-text-dim);
}

.update-alert {
  margin-top: 12px;
}

.update-alert__desc {
  margin: 4px 0 10px;
  line-height: 1.55;
}

.update-cmd {
  margin-top: 8px;
  padding: 8px 10px;
  border: 1px solid var(--dwz-line);
  border-radius: 8px;
  background: var(--dwz-surface);
}

.update-cmd__head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 4px;
}

.update-cmd__label {
  font-size: 12.5px;
  font-weight: 600;
  color: var(--dwz-ink);
}

.update-cmd code {
  display: block;
  padding: 6px 8px;
  border-radius: 6px;
  background: var(--dwz-surface-2);
  color: var(--dwz-ink);
  font-family: var(--dwz-font-mono);
  font-size: 12px;
  line-height: 1.55;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.update-hint a,
.kv a {
  color: var(--dwz-petrol);
  text-decoration: underline;
  text-underline-offset: 2px;
}

/* 中等宽度：状态卡 2×2，更新提醒与其余宽卡仍占整行 */
@media (max-width: 1180px) {
  .monitor-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

/* ≤640px：单列卡片、键值行纵向排布，长值可折行，不产生横向溢出 */
@media (max-width: 640px) {
  .monitor-grid {
    grid-template-columns: 1fr;
    gap: 12px;
  }
  .card-title {
    flex-wrap: wrap;
    font-size: 14px;
  }
  .card-title .el-tag {
    margin-left: 0;
  }
  .partition-fix {
    margin-left: 0;
  }
  .kv div {
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  }
  .kv dd {
    text-align: left;
    overflow-wrap: anywhere;
  }
  .kv dt {
    font-size: 12px;
  }
}

.geoip-desc {
  margin: 4px 0 10px;
  font-size: 12px;
  color: var(--dwz-text-dim);
}

.geoip-actions {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-wrap: wrap;
}

.geoip-result {
  font-size: 12.5px;
}
</style>
