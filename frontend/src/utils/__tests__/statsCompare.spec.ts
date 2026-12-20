import { describe, expect, it } from 'vitest'
import { alignPreviousSeries, changePercent, previousRange, sumClicks } from '../statsCompare'

describe('statsCompare', () => {
  it('computes the previous period of equal length', () => {
    expect(previousRange('2026-12-07', '2026-12-20')).toEqual({ from: '2026-11-23', to: '2026-12-06' })
    expect(previousRange('2026-12-20', '2026-12-20')).toEqual({ from: '2026-12-19', to: '2026-12-19' })
    expect(previousRange('', '2026-12-20')).toBeNull()
    expect(previousRange('2026-12-21', '2026-12-20')).toBeNull()
  })
  it('aligns previous series by index and pads zeros', () => {
    const cur = [
      { label: 'd1', clicks: 5 },
      { label: 'd2', clicks: 6 },
      { label: 'd3', clicks: 7 }
    ]
    expect(
      alignPreviousSeries(cur, [
        { label: 'p1', clicks: 2 },
        { label: 'p2', clicks: 4 }
      ])
    ).toEqual([2, 4, 0])
    expect(alignPreviousSeries([], [{ label: 'p1', clicks: 1 }])).toEqual([])
  })
  it('sums clicks and computes change percent', () => {
    expect(
      sumClicks([
        { label: 'a', clicks: 3 },
        { label: 'b', clicks: 7 }
      ])
    ).toBe(10)
    expect(changePercent(150, 100)).toBe(50)
    expect(changePercent(50, 100)).toBe(-50)
    expect(changePercent(0, 0)).toBe(0)
    expect(changePercent(5, 0)).toBeNull()
    expect(changePercent(1, 3)).toBe(-66.7)
  })
})
