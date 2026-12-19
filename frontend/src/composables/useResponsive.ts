import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

/**
 * 视口宽度断点（与 styles/index.scss 中的 @media 保持一致）。
 * - 管理台侧栏折叠 / 平板布局用 992px；
 * - 列表页在 ≤1200px（小笔记本/平板）切卡片视图，避免宽表挤压与固定操作列遮挡；
 * - 1201–1366px 仍显示表格，但隐藏次要列（v-if，由 Element Plus 重算列宽）；
 * - 卡片密集布局在 ≤640px 使用紧凑间距。
 */
export const BREAKPOINT_TABLET = 992
export const BREAKPOINT_COMPACT = 1200
export const BREAKPOINT_NARROW = 1366
export const BREAKPOINT_MOBILE = 640

function matchMaxWidth(px: number): boolean {
  if (typeof window === 'undefined' || !window.matchMedia) return false
  return window.matchMedia(`(max-width: ${px}px)`).matches
}

/**
 * 响应式断点状态。返回的 ref 会随窗口尺寸变化实时更新，
 * 用于按屏宽切换分页器布局、表格/卡片视图、隐藏次要列等「必须靠 JS 决定」的渲染结构。
 *
 * 注意：隐藏表格列必须用本 composable 的 v-if 让 Element Plus 重新计算列宽；
 * 不要用 CSS display:none 隐藏 td/th（colgroup 仍保留原宽度，会造成列错位与滚动残留）。
 */
export function useResponsive() {
  const isTablet = ref(matchMaxWidth(BREAKPOINT_TABLET))
  const isCompact = ref(matchMaxWidth(BREAKPOINT_COMPACT))
  const isNarrow = ref(matchMaxWidth(BREAKPOINT_NARROW))
  const isMobile = ref(matchMaxWidth(BREAKPOINT_MOBILE))

  const listeners: Array<() => void> = []

  onMounted(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return
    const bind = (px: number, target: Ref<boolean>) => {
      const mq = window.matchMedia(`(max-width: ${px}px)`)
      const onChange = (e: MediaQueryListEvent) => {
        target.value = e.matches
      }
      mq.addEventListener('change', onChange)
      listeners.push(() => mq.removeEventListener('change', onChange))
    }
    bind(BREAKPOINT_TABLET, isTablet)
    bind(BREAKPOINT_COMPACT, isCompact)
    bind(BREAKPOINT_NARROW, isNarrow)
    bind(BREAKPOINT_MOBILE, isMobile)
  })

  onBeforeUnmount(() => listeners.forEach((off) => off()))

  return { isTablet, isCompact, isNarrow, isMobile } as {
    isTablet: Ref<boolean>
    isCompact: Ref<boolean>
    isNarrow: Ref<boolean>
    isMobile: Ref<boolean>
  }
}
