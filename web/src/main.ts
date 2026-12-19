import './style.css'
import { addIcon } from '@iconify/vue'
import { init } from 'virtual:nuxt-ui-icons'
import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'

// The runtime theme installer injects a style element blocked by our CSP.
// Use the Vite component resolver and the generated stylesheet only.
init(addIcon)
const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/environments' },
    { path: '/login', name: 'login', component: App },
    { path: '/environments', name: 'sites', component: App },
    { path: '/environments/:id', name: 'site', component: App },
    // Server sections. Overview and Storage & backups join as they ship.
    { path: '/server', redirect: '/server/activity' },
    { path: '/server/activity', name: 'activity', component: App },
    { path: '/jobs/:id', name: 'job', component: App }
  ]
})
const app = createApp(App).use(router)
void router.isReady().then(() => app.mount('#app'))
