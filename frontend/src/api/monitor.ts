import request from './request'

export interface DBStatus {
  healthy: boolean
  open_conns: number
  in_use: number
  idle: number
  error?: string
}

export interface RedisStatus {
  healthy: boolean
  error?: string
}

export interface QueueStatus {
  pending: number
}

export interface CronStatus {
  name: string
  last_run: string
  /** 任务最近一次执行是否失败（当前仅分区维护任务上报） */
  failed?: boolean
  error?: string
  consecutive_failures?: number
}

/** click_logs 月度分区覆盖与维护健康状态 */
export interface PartitionStatus {
  table: string
  /** 表存在且按 RANGE 分区 */
  available: boolean
  months: string[]
  earliest_month: string
  latest_month: string
  /** 必须覆盖到的最远月份（当前月 + ahead 个月） */
  required_month: string
  /** 落后目标月的月数，0 表示已达标 */
  behind_months: number
  /** 下一次维护将创建的月份 */
  pending_months: string[] | null
  future_rows: number
  total_rows: number
  /** p_future 行数占全表比例，0~1 */
  future_ratio: number
  has_future: boolean
  /** 结构异常：table_not_partitioned / future_partition_missing */
  mismatch?: string
  healthy: boolean
  last_error?: string
  last_error_at?: string
  last_run_at?: string
  created_last_run: number
  consecutive_failures: number
  failing: boolean
  /** ok / warning / critical */
  alert_level: 'ok' | 'warning' | 'critical'
  alerts?: string[] | null
}

/** 手动补齐分区的结果（支持部分成功） */
export interface PartitionEnsureResult {
  created: string[]
  pending: string[] | null
  dry_run: boolean
  failed_month?: string
  error?: string
  status?: PartitionStatus
  alerts?: string[] | null
  alert_level?: string
}

/** 最近一次恢复演练（deploy/restore.sh --check 写入的状态文件） */
export interface BackupDrillStatus {
  /** pass / fail / unknown */
  status: string
  at: string
  duration_seconds?: number
  checked?: string[]
  message?: string
  tables_restored?: number
  age_days: number
  stale: boolean
  passed: boolean
}

/**
 * 备份与恢复演练卡片数据（P2-3）。
 * 只包含派生事实（时间/大小/数量/告警），绝不包含备份目录的绝对路径。
 */
export interface BackupStatus {
  configured: boolean
  dir_available: boolean
  backup_count: number
  total_size_bytes: number
  latest_at?: string | null
  latest_size_bytes: number
  /** 最新备份的文件名（不含任何目录） */
  latest_name?: string
  age_hours?: number | null
  databases: string[]
  max_age_hours: number
  drill?: BackupDrillStatus | null
  alert_level: 'ok' | 'warning' | 'critical'
  alerts?: string[] | null
}

export interface MonitorStatus {
  uptime: string
  start_time: string
  goroutines: number
  db: DBStatus
  redis: RedisStatus
  queue: QueueStatus
  cron: CronStatus[]
  partitions?: PartitionStatus
  backup?: BackupStatus
}

/** 备份与恢复演练状态（只读，按 monitor.read 权限保护） */
export function getBackupStatus(): Promise<BackupStatus> {
  return request.get<BackupStatus>('/monitor/backup')
}

/** 系统监控状态 */
export function getMonitorStatus(): Promise<MonitorStatus> {
  return request.get<MonitorStatus>('/monitor')
}

/** 邮件投递记录（持久化 outbox，收件人脱敏且不含正文） */
export interface MailDeliveryView {
  id: number
  kind: string
  recipient: string
  subject: string
  status: 'pending' | 'sending' | 'sent' | 'failed' | string
  attempts: number
  last_error?: string
  created_at: string
  updated_at: string
  sent_at?: string
}

/** 邮件投递卡片数据（24 小时统计 + 最近记录） */
export interface MailDeliverySummary {
  enabled: boolean
  outbox_available: boolean
  pending: number
  sending: number
  sent_24h: number
  failed_24h: number
  last_sent_at?: string
  recent: MailDeliveryView[]
}

/** 邮件投递状态（只读，按 monitor.read 权限保护） */
export function getMailStatus(): Promise<MailDeliverySummary> {
  return request.get<MailDeliverySummary>('/monitor/mail')
}

/** 失效短链摘要行（监控健康卡片） */
export interface BrokenLinkView {
  id: number
  uid: string
  short_url: string
  long_url: string
  health_http_status: number
  health_error: string
  health_checked_at?: string | null
}

/** 短链健康巡检摘要（P1-5）：启用中未过期短链的最近一次目标检查结果 */
export interface LinkHealthSummary {
  available: boolean
  healthy: number
  warning: number
  broken: number
  unknown: number
  active_total: number
  last_checked_at?: string | null
  recent_broken: BrokenLinkView[]
}

/** 短链健康巡检摘要（只读，按 monitor.read 权限保护） */
export function getLinkHealthStatus(): Promise<LinkHealthSummary> {
  return request.get<LinkHealthSummary>('/monitor/link-health')
}

/**
 * 手动补齐 click_logs 月度分区（幂等，months=0 时使用后端默认 2 个月）。
 * dry_run=true 时只返回将创建的月份，不加 DDL 锁。
 */
export function ensurePartitions(months = 0, dryRun = false): Promise<PartitionEnsureResult> {
  return request.post<PartitionEnsureResult>('/monitor/ensure-partitions', null, {
    params: { months, dry_run: dryRun }
  })
}

/** click_logs 分区覆盖状态（只读，不触发 DDL） */
export function getPartitionStatus(): Promise<PartitionStatus> {
  return request.get<PartitionStatus>('/monitor/partitions')
}

export interface RunTaskResult {
  task: string
  ran: boolean
}

/** 手动触发一个 cron 任务（运维操作，同步执行） */
export function runTask(name: string): Promise<RunTaskResult> {
  return request.post<RunTaskResult>('/monitor/run-task', { name })
}

export interface UpdateCheckResult {
  latest_tag: string
  release_url?: string
  published_at?: string
  checked_at: string
  cached: boolean
  /** 非空表示本次检查失败（网络受限/接口异常），不影响监控页其余数据 */
  error?: string
}

/** 查询 GitHub 最新发布 tag（后端缓存 6 小时；失败以 error 字段返回） */
export function getUpdateCheck(): Promise<UpdateCheckResult> {
  return request.get<UpdateCheckResult>('/monitor/update-check')
}

/** Webhook 持久化投递队列卡片 */
export interface WebhookQueueSummary {
  available: boolean
  pending: number
  processing: number
  success_24h: number
  failed_24h: number
  last_success_at?: string | null
  recent_failed: {
    id: number
    webhook_id: number
    event: string
    status: string
    attempts: number
    max_attempts: number
    last_http_status: number
    last_error: string
    created_at: string
    finished_at?: string | null
  }[]
}

/** Webhook 队列状态（只读，按 monitor.read 权限保护） */
export function getWebhookQueueStatus(): Promise<WebhookQueueSummary> {
  return request.get<WebhookQueueSummary>('/monitor/webhooks')
}

/** GeoIP 一键检测结果（v1.20） */
export interface GeoIPCheckResult {
  ready: boolean
  path: string
  exists: boolean
  size_bytes: number
  configured_path: string
  sample_ip: string
  sample_region: string
  sample_country: string
  error?: string
}

export function getGeoIPCheck(): Promise<GeoIPCheckResult> {
  return request.get<GeoIPCheckResult>('/system/geoip-check')
}
