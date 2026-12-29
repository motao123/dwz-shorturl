<script setup lang="ts">
import { useRoute } from 'vue-router'

export interface SectionTabItem {
  label: string
  to: string
  /** 显式指定激活态；默认按当前路由 path 匹配 */
  active?: boolean
}

withDefaults(
  defineProps<{
    items: SectionTabItem[]
    ariaLabel?: string
  }>(),
  { ariaLabel: '页面分区' }
)

const route = useRoute()

function isActive(item: SectionTabItem): boolean {
  return item.active ?? route.path === item.to
}
</script>

<template>
  <nav v-if="items.length > 1" class="section-tabs" :aria-label="ariaLabel">
    <router-link
      v-for="item in items"
      :key="item.to"
      :to="item.to"
      class="section-tab"
      :class="{ 'is-active': isActive(item) }"
      :aria-current="isActive(item) ? 'page' : undefined"
    >
      {{ item.label }}
    </router-link>
  </nav>
</template>

<style scoped>
.section-tabs {
  display: flex;
  align-items: center;
  gap: 4px;
  margin: -4px 0 16px;
  padding: 0 0 2px;
  border-bottom: 1px solid var(--dwz-line);
  overflow-x: auto;
  scrollbar-width: none;
}

.section-tabs::-webkit-scrollbar {
  display: none;
}

.section-tab {
  position: relative;
  flex: 0 0 auto;
  padding: 8px 12px 9px;
  border-radius: 8px 8px 0 0;
  color: var(--dwz-text-dim);
  font-size: 13px;
  font-weight: 600;
  text-decoration: none;
  white-space: nowrap;
  transition:
    color 0.16s ease,
    background-color 0.16s ease;
}

.section-tab:hover {
  color: var(--dwz-text);
  background: var(--dwz-surface-2);
}

.section-tab.is-active {
  color: var(--dwz-petrol);
}

.section-tab.is-active::after {
  position: absolute;
  right: 12px;
  bottom: -3px;
  left: 12px;
  height: 2px;
  border-radius: 2px;
  background: var(--dwz-petrol);
  content: '';
}

.section-tab:focus-visible {
  outline: 2px solid var(--dwz-petrol);
  outline-offset: -2px;
}
</style>
