<script setup lang="ts">
// 根组件：路由出口 + Element Plus 语言包（随管理台语言切换）。
import { computed, onBeforeUnmount, onMounted } from 'vue'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import en from 'element-plus/es/locale/lang/en'
import { installDomTranslator, locale, stopDomTranslator } from '@/i18n'

const elementLocale = computed(() => (locale.value === 'en-US' ? en : zhCn))

// v1.19：英文模式下对未逐一包裹 t() 的业务视图做运行时 DOM 翻译（同一份 EN 词典），
// 切换语言会整页刷新，因此挂载时安装一次 MutationObserver 即可覆盖动态渲染内容。
onMounted(() => {
  installDomTranslator()
})
onBeforeUnmount(() => {
  stopDomTranslator()
})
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
