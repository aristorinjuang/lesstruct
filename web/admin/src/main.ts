import './assets/main.css'
// Assistant styles ship with the assistant chunks (the dock and the
// /assistant views import them), not with the entry bundle.

import { createApp } from 'vue'
import { createPinia } from 'pinia'

import App from './App.vue'
import router from './router'
import { useConfig } from '@/composables/useConfig'

async function bootstrap() {
  const app = createApp(App)

  app.use(createPinia())
  app.use(router)

  // Load feature flags (languages, commentsEnabled, headless, plus the
  // /api/health generator flags) before the first render so the sidebar and
  // comment surfaces start in the correct state.
  await useConfig().fetchConfig()

  app.mount('#app')
}

bootstrap()
