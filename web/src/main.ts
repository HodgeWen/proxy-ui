// 前端入口：主题初始化（normalize + loadTheme 硬规则，必须在首次渲染前执行）。
import { createPinia } from 'pinia'
import { createApp } from 'vue'
import '@veltra/styles/normalize'

import App from './App.vue'
import { initI18n } from './i18n'
import { router } from './router'
import { initTheme } from './theme'

// mount 前恢复持久化并 loadTheme，首帧即正确主题（内部遵循 normalize 先于 loadTheme 的硬规则）
initTheme()
initI18n()

const app = createApp(App)
app.use(createPinia())
app.use(router)
app.mount('#app')
