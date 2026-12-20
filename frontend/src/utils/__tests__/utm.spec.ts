import { describe, expect, it } from 'vitest'
import { buildUTMUrl } from '../utm'

describe('buildUTMUrl', () => {
  it('appends utm parameters and keeps existing query', () => {
    const out = buildUTMUrl('https://example.com/landing?ref=home', {
      source: ' newsletter ',
      medium: 'email',
      campaign: 'spring 2026'
    })
    const u = new URL(out)
    expect(u.origin + u.pathname).toBe('https://example.com/landing')
    expect(u.searchParams.get('ref')).toBe('home')
    expect(u.searchParams.get('utm_source')).toBe('newsletter')
    expect(u.searchParams.get('utm_medium')).toBe('email')
    expect(u.searchParams.get('utm_campaign')).toBe('spring 2026')
    expect(u.searchParams.has('utm_term')).toBe(false)
  })

  it('overrides existing utm values and keeps fragment', () => {
    const out = buildUTMUrl('https://example.com/a?utm_source=old#top', { source: 'new' })
    const u = new URL(out)
    expect(u.searchParams.get('utm_source')).toBe('new')
    expect(u.hash).toBe('#top')
  })

  it('rejects empty or non-http urls', () => {
    expect(() => buildUTMUrl('', { source: 'x' })).toThrow('请先填写目标 URL')
    expect(() => buildUTMUrl('not a url', { source: 'x' })).toThrow('目标 URL 格式不正确')
    expect(() => buildUTMUrl('ftp://example.com/a', { source: 'x' })).toThrow('仅支持 http / https')
  })
})
