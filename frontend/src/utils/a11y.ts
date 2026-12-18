/**
 * Element Plus 内部控件的无障碍补救（P3-4）。
 *
 * 背景：管理台 / 会员端的表单控件绝大多数都显式带了 `aria-label`（Element Plus 的
 * `ariaLabel` prop 会落到内部 `<input>` 上）。但有一个控件没有这个口径：
 * `el-pagination` 的 `sizes` 段（「20条/页」下拉）内部直接渲染 `ElSelect`，
 * 既不接受外部 `aria-label`，也不生成 `<label>`，于是 axe 的 `label` 规则
 * （critical：表单控件必须有可访问名称）必然报红。
 *
 * 这里用一个作用域极窄的 MutationObserver 补上：只给
 * `.el-pagination__sizes .el-select__input` 里还没写 `aria-label` 的节点补一个。
 * 一旦 Element Plus 上游支持了该属性，本文件可直接删除（回归里的 axe 断言会
 * 照常通过 —— 它断言的是「严重问题为 0」，不是「必须走这段补救」）。
 *
 * 判断逻辑（patchPaginationSelects）抽成不依赖 DOM 类型的纯函数，
 * 好在 node 环境的 vitest 里直接测（见 __tests__/a11y.spec.ts）。
 */

export const PAGINATION_SELECT = '.el-pagination__sizes .el-select__input'
export const PAGINATION_SELECT_LABEL = '每页显示条数'

/** 只需 getAttribute / setAttribute 两个方法：真实 DOM 与测试桩都满足。 */
export interface LabelTarget {
  getAttribute(name: string): string | null
  setAttribute(name: string, value: string): void
}

/** 只给「还没有 aria-label」的节点补，已有值一律不覆盖，重复调用幂等。 */
export function patchPaginationSelects(root: ParentNode): void {
  root.querySelectorAll<HTMLElement & LabelTarget>(PAGINATION_SELECT).forEach((el) => {
    if (!el.getAttribute('aria-label')) el.setAttribute('aria-label', PAGINATION_SELECT_LABEL)
  })
}

export function installElementPlusA11yFallback(): void {
  if (typeof document === 'undefined') return
  patchPaginationSelects(document)
  if (typeof MutationObserver === 'undefined') return
  let scheduled = false
  const observer = new MutationObserver(() => {
    // 分页在翻页/筛选时频繁重渲染，合并到下一个微任务，避免每次变更都全树查询
    if (scheduled) return
    scheduled = true
    void Promise.resolve().then(() => {
      scheduled = false
      patchPaginationSelects(document)
    })
  })
  observer.observe(document.documentElement, { childList: true, subtree: true })
}
