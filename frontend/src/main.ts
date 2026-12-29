import { createApp } from 'vue'
import { createPinia } from 'pinia'

// Element Plus 样式：底座 + 暗色变量（src/styles/element/index.scss），
// 组件 CSS 由 ElementPlusResolver 按需注入；命令式组件/指令样式见 element-services.scss。
import '@/styles/element/index.scss'
import '@/styles/element-services.scss'
import 'nprogress/nprogress.css'
import '@/styles/index.scss'

import { installElementPlusA11yFallback } from '@/utils/a11y'

import App from './App.vue'
import router from './router'
import { initTheme } from '@/stores/theme'
import { ensureAdminEnExtra, locale } from '@/i18n'

initTheme()

async function bootstrap() {
  // 英文模式使用独立的扩展词典 chunk；在应用挂载前加载完成，保证首屏
  // 渲染即拿到完整词典，同时 zh-CN 与首屏预算不承担这部分体积。
  if (locale.value === 'en-US') {
    await ensureAdminEnExtra()
  }

  const app = createApp(App)

  // 按需引入：模板组件与其 CSS 均由 unplugin-vue-components 自动注入；
  // 命令式组件（ElMessage / ElMessageBox / v-loading）样式在
  // src/styles/element-services.scss 中显式补齐（模板扫描不到）。
  // 中文 locale 由 App.vue 的 ElConfigProvider 注入。
  app.use(createPinia())
  app.use(router)

  installElementPlusA11yFallback()

  app.mount('#app')
}

void bootstrap()
