<script setup lang="ts">
withDefaults(
  defineProps<{
    title: string
    description?: string
    compact?: boolean
  }>(),
  { description: '', compact: false }
)
</script>

<template>
  <div class="empty-state" :class="{ 'empty-state--compact': compact }" role="status">
    <div class="empty-state__art" aria-hidden="true">
      <svg viewBox="0 0 64 64" fill="none" xmlns="http://www.w3.org/2000/svg">
        <rect x="9" y="14" width="46" height="34" rx="10" stroke="currentColor" stroke-width="2.4" />
        <path d="M9 24h46" stroke="currentColor" stroke-width="2.4" />
        <circle cx="16" cy="19" r="1.8" fill="currentColor" />
        <circle cx="22" cy="19" r="1.8" fill="currentColor" />
        <path d="M24 34h16" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" />
        <path d="M24 40h10" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" />
      </svg>
    </div>
    <strong class="empty-state__title">{{ title }}</strong>
    <p v-if="description" class="empty-state__desc">{{ description }}</p>
    <div v-if="$slots.actions" class="empty-state__actions">
      <slot name="actions" />
    </div>
  </div>
</template>

<style scoped>
.empty-state {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 6px;
  padding: 34px 20px 30px;
  text-align: center;
}

.empty-state__art {
  width: 60px;
  height: 60px;
  display: grid;
  place-items: center;
  border-radius: 16px;
  color: var(--dwz-petrol);
  background: var(--dwz-brand-soft);
  margin-bottom: 4px;
}

.empty-state__art svg {
  width: 38px;
  height: 38px;
}

.empty-state__title {
  color: var(--dwz-text);
  font-size: 15px;
  font-weight: 700;
}

.empty-state__desc {
  max-width: 420px;
  margin: 2px 0 0;
  color: var(--dwz-text-dim);
  font-size: 12.5px;
  line-height: 1.65;
}

.empty-state__actions {
  display: flex;
  flex-wrap: wrap;
  justify-content: center;
  gap: 8px;
  margin-top: 10px;
}

.empty-state--compact {
  padding: 20px 12px;
}

.empty-state--compact .empty-state__art {
  width: 46px;
  height: 46px;
  border-radius: 13px;
}

.empty-state--compact .empty-state__art svg {
  width: 30px;
  height: 30px;
}
</style>
