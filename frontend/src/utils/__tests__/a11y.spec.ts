import { describe, it, expect } from 'vitest'
import {
  PAGINATION_SELECT,
  PAGINATION_SELECT_LABEL,
  patchPaginationSelects,
  type LabelTarget
} from '@/utils/a11y'

/**
 * Element Plus 的分页「每页条数」下拉不提供 aria-label，axe 的 label 规则
 * （critical）会报红。a11y.ts 用窄作用域 MutationObserver 补齐 —— 这里锁住
 * 它的判定逻辑（在 node 环境里用桩代替 DOM，vitest 不加载 jsdom）。
 */

function stub(attrs: Record<string, string> = {}) {
  const store = new Map(Object.entries(attrs))
  return {
    store,
    getAttribute: (n: string) => (store.has(n) ? (store.get(n) as string) : null),
    setAttribute: (n: string, v: string) => void store.set(n, v)
  } satisfies LabelTarget & { store: Map<string, string> }
}

function rootOf(targets: LabelTarget[]) {
  return { querySelectorAll: () => targets } as unknown as ParentNode
}

describe('patchPaginationSelects', () => {
  it('选择器只针对分页条数下拉（范围足够窄，不会碰别的 select）', () => {
    expect(PAGINATION_SELECT).toBe('.el-pagination__sizes .el-select__input')
  })

  it('缺 aria-label 的补上，已有值不覆盖', () => {
    const missing = stub()
    const labeled = stub({ 'aria-label': '已有的无障碍名称' })
    patchPaginationSelects(rootOf([missing, labeled]))
    expect(missing.getAttribute('aria-label')).toBe(PAGINATION_SELECT_LABEL)
    expect(labeled.getAttribute('aria-label')).toBe('已有的无障碍名称')
  })

  it('重复调用幂等（不会把值改坏，也不会再加一遍）', () => {
    const input = stub()
    patchPaginationSelects(rootOf([input]))
    patchPaginationSelects(rootOf([input]))
    expect(input.getAttribute('aria-label')).toBe(PAGINATION_SELECT_LABEL)
    expect(input.store.size).toBe(1)
  })

  it('aria-label 为空串也视为缺失（空值等于没有可访问名称）', () => {
    const empty = stub({ 'aria-label': '' })
    patchPaginationSelects(rootOf([empty]))
    expect(empty.getAttribute('aria-label')).toBe(PAGINATION_SELECT_LABEL)
  })
})
