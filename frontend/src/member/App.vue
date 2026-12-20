<script setup lang="ts">
// 会员端根组件：按当前语言注入 Element Plus 语言包（zh-CN / en-US）+ 右下角语言切换。
import { computed } from 'vue'
import zhCn from 'element-plus/es/locale/lang/zh-cn'
import en from 'element-plus/es/locale/lang/en'
import { isEnglish, toggleMemberLocale } from './i18n'

const english = computed(() => isEnglish())
const elLocale = computed(() => (english.value ? en : zhCn))
</script>

<template>
  <el-config-provider :locale="elLocale">
    <router-view />
    <button
      class="member-lang-btn"
      type="button"
      data-no-i18n
      :title="english ? 'Switch to Chinese' : 'Switch to English'"
      data-testid="member-lang-switch"
      @click="toggleMemberLocale"
    >
      {{ english ? '中文' : 'English' }}
    </button>
  </el-config-provider>
</template>

<style>
body {
  margin: 0;
  background: #f6f7f9;
  font-family:
    'MiSans',
    'HarmonyOS Sans SC',
    -apple-system,
    'Segoe UI',
    'PingFang SC',
    'Microsoft YaHei',
    sans-serif;
}

.member-lang-btn {
  position: fixed;
  right: 16px;
  bottom: 16px;
  z-index: 3000;
  padding: 8px 14px;
  border-radius: 999px;
  border: 1px solid rgba(15, 23, 42, 0.18);
  background: #fff;
  color: #0f172a;
  font:
    600 12px/1 -apple-system,
    BlinkMacSystemFont,
    'Segoe UI',
    sans-serif;
  cursor: pointer;
  box-shadow: 0 6px 20px rgba(15, 23, 42, 0.14);
}
</style>
