/**
 * 备份与恢复演练卡片的展示逻辑（P2-3）。
 * 纯函数，便于单测；数据来自后端 /admin/api/monitor/backup（只含派生事实）。
 */
import dayjs from 'dayjs'
import type { BackupDrillStatus, BackupStatus } from '@/api/monitor'
import { locale, t } from '@/i18n'

/** 字节数 → 人类可读（1.0 KB / 2.3 MB / 1.2 GB） */
export function formatBytes(bytes?: number | null): string {
  const n = Number(bytes ?? 0)
  if (!Number.isFinite(n) || n <= 0) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${i === 0 ? v : v.toFixed(1)} ${units[i]}`
}

/** 备份时间：显示「N 小时前」+ 绝对时间，便于一眼判断新鲜度 */
export function formatAge(hours?: number | null): string {
  if (hours === null || hours === undefined) return t('无备份')
  if (hours < 1) return t('{n} 分钟前', { n: Math.max(1, Math.round(hours * 60)) })
  if (hours < 48) return t('{n} 小时前', { n: Math.round(hours) })
  return t('{n} 天前', { n: Math.round(hours / 24) })
}

/** 备份时间戳 → YYYY-MM-DD HH:mm */
export function formatTime(iso?: string | null): string {
  if (!iso) return '—'
  const t = dayjs(iso)
  return t.isValid() ? t.format('YYYY-MM-DD HH:mm') : String(iso)
}

/** 备份卡片状态标签：ok 绿 / warning 黄 / critical 红 */
export function backupTagType(level?: BackupStatus['alert_level']): 'success' | 'warning' | 'danger' {
  if (level === 'critical') return 'danger'
  if (level === 'warning') return 'warning'
  return 'success'
}

export function backupTagText(level?: BackupStatus['alert_level']): string {
  if (level === 'critical') return t('需处理')
  if (level === 'warning') return t('需关注')
  return t('正常')
}

/** 备份新鲜度阈值描述（后端默认 48 小时） */
export function maxAgeText(status?: BackupStatus | null): string {
  const h = status?.max_age_hours ?? 48
  return t('{n} 小时', { n: h })
}

/** 最近一次恢复演练的展示文案 */
export function drillText(drill?: BackupDrillStatus | null): string {
  if (!drill) return t('未找到演练记录')
  if (!drill.passed) {
    if (drill.status !== 'pass') {
      const sep = locale.value === 'en-US' ? ': ' : '：'
      return t('失败') + (drill.message ? sep + drill.message : '')
    }
    return t('结果已过期，请重新演练')
  }
  const checked = drill.checked?.length
    ? locale.value === 'en-US'
      ? ` (${drill.checked.join(', ')})`
      : `（${drill.checked.join('、')}）`
    : ''
  return t('通过') + checked
}

/** 演练结果的标签类型 */
export function drillTagType(drill?: BackupDrillStatus | null): 'success' | 'warning' | 'danger' {
  if (!drill) return 'warning'
  if (!drill.passed) return drill.status === 'pass' ? 'warning' : 'danger'
  return 'success'
}

/** 演练距今多久（天） */
export function drillAgeText(drill?: BackupDrillStatus | null): string {
  if (!drill) return '—'
  const days = Number(drill.age_days ?? 0)
  if (!Number.isFinite(days)) return '—'
  if (days < 1) return t('{n} 小时内', { n: Math.max(1, Math.round(days * 24)) })
  return t('{n} 天前', { n: Math.round(days) })
}

/** 备份卡片是否有需要一眼看到的告警 */
export function hasBackupAlert(status?: BackupStatus | null): boolean {
  if (!status) return false
  return status.alert_level !== 'ok' || (status.alerts?.length ?? 0) > 0
}

/** 告警级别 → el-alert 类型 */
export function backupAlertType(level?: BackupStatus['alert_level']): 'error' | 'warning' | 'success' {
  if (level === 'critical') return 'error'
  if (level === 'warning') return 'warning'
  return 'success'
}
