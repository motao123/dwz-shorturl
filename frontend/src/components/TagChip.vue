<script setup lang="ts">
import { computed } from 'vue'

/** 标签胶囊（v1.40）：颜色以调色板名映射到 CSS class，避免内联 style 触发严格 CSP。 */
const props = withDefaults(defineProps<{ color?: string }>(), { color: '' })

const tone = computed(() => {
  const c = (props.color || '').toLowerCase()
  return ['blue', 'green', 'orange', 'red', 'purple', 'cyan', 'pink', 'gray'].includes(c) ? c : 'default'
})
</script>

<template>
  <span class="tag-chip" :class="`tag-chip--${tone}`"><slot /></span>
</template>

<style scoped>
.tag-chip {
  display: inline-flex;
  align-items: center;
  max-width: 100%;
  padding: 1px 7px;
  border: 1px solid transparent;
  border-radius: 999px;
  font-size: 11px;
  line-height: 18px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  vertical-align: middle;
}
.tag-chip--default {
  color: var(--el-text-color-regular);
  background: var(--el-fill-color-light);
  border-color: var(--el-border-color-lighter);
}
.tag-chip--blue {
  color: #1d4ed8;
  background: #dbeafe;
  border-color: #bfdbfe;
}
.tag-chip--green {
  color: #15803d;
  background: #dcfce7;
  border-color: #bbf7d0;
}
.tag-chip--orange {
  color: #b45309;
  background: #ffedd5;
  border-color: #fed7aa;
}
.tag-chip--red {
  color: #b91c1c;
  background: #fee2e2;
  border-color: #fecaca;
}
.tag-chip--purple {
  color: #6d28d9;
  background: #ede9fe;
  border-color: #ddd6fe;
}
.tag-chip--cyan {
  color: #0e7490;
  background: #cffafe;
  border-color: #a5f3fc;
}
.tag-chip--pink {
  color: #be185d;
  background: #fce7f3;
  border-color: #fbcfe8;
}
.tag-chip--gray {
  color: #374151;
  background: #f3f4f6;
  border-color: #e5e7eb;
}
</style>
