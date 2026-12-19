<script setup lang="ts">
// 根组件：路由出口 + Element Plus 语言包（随管理台语言切换）。
import { computed } from 'vue'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import en from 'element-plus/es/locale/lang/en'
import { locale } from '@/i18n'

const elementLocale = computed(() => (locale.value === 'en-US' ? en : zhCn))
</script>

<template>
  <el-config-provider :locale="elementLocale">
    <router-view />
  </el-config-provider>
</template>

<style scoped>
:global(#app) {
  height: 100%;
}
</style>
