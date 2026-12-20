import { describe, expect, it } from 'vitest'
import { buildStatsShareQuery, buildStatsShareUrl, parseStatsShareQuery } from '../statsShare'

describe('statsShare', () => {
  it('builds and parses share query strings', () => {
    const q = buildStatsShareQuery({ granularity: 'day', date_from: '2026-12-01', date_to: '2026-12-20' })
    expect(q).toBe('granularity=day&date_from=2026-12-01&date_to=2026-12-20')
    expect(parseStatsShareQuery('?' + q)).toEqual({
      granularity: 'day',
      date_from: '2026-12-01',
      date_to: '2026-12-20'
    })
  })
  it('ignores invalid values', () => {
    expect(parseStatsShareQuery('granularity=year&date_from=bad&date_to=2026-12-20')).toEqual({})
    expect(parseStatsShareQuery('granularity=week&date_from=2026-12-20&date_to=2026-12-01')).toEqual({})
    expect(buildStatsShareQuery({ granularity: 'month', date_from: 'bad' })).toBe('granularity=month')
  })
  it('replaces existing query and drops the hash', () => {
    expect(
      buildStatsShareUrl('https://s.example/admin/stats?x=1#top', {
        granularity: 'hour',
        date_from: '2026-12-20',
        date_to: '2026-12-20'
      })
    ).toBe('https://s.example/admin/stats?granularity=hour&date_from=2026-12-20&date_to=2026-12-20')
  })
})
