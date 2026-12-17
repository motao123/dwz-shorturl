import { describe, expect, it } from 'vitest'
import {
  backupAlertType,
  backupTagText,
  backupTagType,
  drillAgeText,
  drillTagType,
  drillText,
  formatAge,
  formatBytes,
  formatTime,
  hasBackupAlert,
  maxAgeText
} from '../backupStatus'
import type { BackupStatus } from '@/api/monitor'

const base: BackupStatus = {
  configured: true,
  dir_available: true,
  backup_count: 4,
  total_size_bytes: 4096,
  latest_at: '2026-12-17T03:00:00Z',
  latest_size_bytes: 2048,
  latest_name: 'dwz_admin-20261217-030000.sql.gz',
  age_hours: 6,
  databases: ['dwz_admin', 'dwz_public'],
  max_age_hours: 48,
  alert_level: 'ok',
  alerts: []
}

describe('formatBytes', () => {
  it('按单位换算', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1024)).toBe('1.0 KB')
    expect(formatBytes(1024 * 1024)).toBe('1.0 MB')
    expect(formatBytes(1536 * 1024)).toBe('1.5 MB')
    expect(formatBytes(1024 ** 3)).toBe('1.0 GB')
  })

  it('空值/非法值回落为 0 B', () => {
    expect(formatBytes(null)).toBe('0 B')
    expect(formatBytes(undefined)).toBe('0 B')
    expect(formatBytes(Number.NaN)).toBe('0 B')
    expect(formatBytes(-5)).toBe('0 B')
  })
})

describe('formatAge', () => {
  it('分钟 / 小时 / 天', () => {
    expect(formatAge(0.5)).toBe('30 分钟前')
    expect(formatAge(6)).toBe('6 小时前')
    expect(formatAge(72)).toBe('3 天前')
  })

  it('没有备份时给出明确文案', () => {
    expect(formatAge(null)).toBe('无备份')
    expect(formatAge(undefined)).toBe('无备份')
  })
})

describe('formatTime', () => {
  it('有效时间格式化，空值显示破折号', () => {
    expect(formatTime('2026-12-17T03:00:00Z')).toMatch(/^2026-12-17 \d{2}:\d{2}$/)
    expect(formatTime(null)).toBe('—')
    expect(formatTime('')).toBe('—')
  })
})

describe('状态标签', () => {
  it('三档告警映射', () => {
    expect(backupTagType('ok')).toBe('success')
    expect(backupTagType('warning')).toBe('warning')
    expect(backupTagType('critical')).toBe('danger')
    expect(backupTagText('ok')).toBe('正常')
    expect(backupTagText('warning')).toBe('需关注')
    expect(backupTagText('critical')).toBe('需处理')
    expect(backupAlertType('critical')).toBe('error')
    expect(backupAlertType('warning')).toBe('warning')
    expect(backupAlertType('ok')).toBe('success')
  })
})

describe('hasBackupAlert', () => {
  it('有告警或级别非 ok 即为告警', () => {
    expect(hasBackupAlert(base)).toBe(false)
    expect(hasBackupAlert({ ...base, alert_level: 'warning' })).toBe(true)
    expect(hasBackupAlert({ ...base, alerts: ['最近备份已过期'] })).toBe(true)
    expect(hasBackupAlert(null)).toBe(false)
  })
})

describe('maxAgeText', () => {
  it('使用后端下发的阈值', () => {
    expect(maxAgeText(base)).toBe('48 小时')
    expect(maxAgeText({ ...base, max_age_hours: 24 })).toBe('24 小时')
    expect(maxAgeText(null)).toBe('48 小时')
  })
})

describe('drillText / drillTagType / drillAgeText', () => {
  it('无演练记录时提示未找到', () => {
    expect(drillText(null)).toBe('未找到演练记录')
    expect(drillTagType(null)).toBe('warning')
    expect(drillAgeText(null)).toBe('—')
  })

  it('演练通过并列出校验过的库', () => {
    const drill = {
      status: 'pass',
      at: '2026-12-16T03:00:00Z',
      checked: ['dwz_admin', 'dwz_public'],
      age_days: 1.2,
      stale: false,
      passed: true
    }
    expect(drillText(drill)).toBe('通过（dwz_admin、dwz_public）')
    expect(drillTagType(drill)).toBe('success')
    expect(drillAgeText(drill)).toBe('1 天前')
  })

  it('演练失败时带出失败原因', () => {
    const drill = {
      status: 'fail',
      at: '2026-12-16T03:00:00Z',
      message: '恢复后表数不足',
      age_days: 0.2,
      stale: false,
      passed: false
    }
    expect(drillText(drill)).toContain('失败')
    expect(drillText(drill)).toContain('恢复后表数不足')
    expect(drillTagType(drill)).toBe('danger')
    expect(drillAgeText(drill)).toBe('5 小时内')
  })

  it('演练通过但已过期 → 提示重新演练（warning）', () => {
    const drill = {
      status: 'pass',
      at: '2026-10-01T03:00:00Z',
      age_days: 45,
      stale: true,
      passed: false
    }
    expect(drillText(drill)).toContain('已过期')
    expect(drillTagType(drill)).toBe('warning')
    expect(drillAgeText(drill)).toBe('45 天前')
  })
})
