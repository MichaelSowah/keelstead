import '../../dashboard/styles/ui.css'
import { addIcon } from '@iconify/vue'
import { init } from 'virtual:nuxt-ui-icons'
import { createApp } from 'vue'
import { createRouter, createWebHistory } from 'vue-router'
import App from './App.vue'
import Routing from '../../dashboard/Routing.vue'
import { createModel, Icon, Mark } from '../../dashboard/model.js'
import source from './source.js'

// The installed console. Routes match the page paths the API serves (cmd/keelstead-api/pages.go). Site
// tabs and server pages without their own path use the URL fragment.
init(addIcon)
const page = { render: () => null }
const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', redirect: '/environments' },
    { path: '/login', name: 'login', component: page },
    { path: '/environments', name: 'sites', component: page },
    { path: '/environments/:id', name: 'site', component: page },
    { path: '/server', name: 'server', component: page },
    { path: '/server/activity', name: 'activity', component: page },
    { path: '/jobs/:id', name: 'job', component: page }
  ]
})
const app = createApp(App)
  .use(router)
  .provide('dashboardModel', () => createModel(source))
  .component('Routing', Routing)
  .component('Icon', Icon)
  .component('Mark', Mark)
void router.isReady().then(() => app.mount('#app'))
